// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Command tbhbdev-workflows is the worker main. For the skeleton it registers the issue, build and PR
// workflows and every stub activity on each queue's worker.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	bworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/connect"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	ghclient "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github/client"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy/engine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/queues"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	iworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/workflow"
	pactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/activities"
	pworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/workflow"
)

// register adds every workflow and activity to a worker. The engine's Decide replaces the issue stub's.
func register(w worker.Registry, ia *iactivities.Activities, ba *bactivities.Activities, pa *pactivities.Activities, eng *engine.Engine) {
	iworkflow.Register(w, ia)
	bworkflow.Register(w, ba)
	pworkflow.Register(w, pa)
	w.RegisterActivityWithOptions(eng.Decide, activity.RegisterOptions{Name: policy.DecideName})
}

// workerOptions turns on worker deployment versioning when there is a build id (SPIKE_BUILD_ID, b-<sha12>): a
// workflow stays pinned to the build it started on, and new ones start on the deployment's current version.
// Without a build id the worker is unversioned, as before.
func workerOptions(deployment, build string) worker.Options {
	if build == "" {
		return worker.Options{}
	}
	return worker.Options{DeploymentOptions: worker.DeploymentOptions{
		UseVersioning:             true,
		Version:                   worker.WorkerDeploymentVersion{DeploymentName: deployment, BuildID: build},
		DefaultVersioningBehavior: workflow.VersioningBehaviorPinned,
	}}
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func main() {
	addr := flag.String("addr", env("TEMPORAL_ADDRESS", "localhost:7233"), "Temporal frontend (default $TEMPORAL_ADDRESS)")
	ns := flag.String("namespace", "default", "Temporal namespace; one ending in -live is live mode, any other is skeleton")
	deployment := flag.String("deployment", env("SPIKE_DEPLOYMENT", "tbhbdev-workflows"), "worker deployment name, used with $SPIKE_BUILD_ID")
	flag.Parse()
	build := os.Getenv("SPIKE_BUILD_ID")
	c, err := client.Dial(client.Options{HostPort: *addr, Namespace: *ns})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	ia, ba, pa := iactivities.New(), bactivities.New(), pactivities.New()
	ia.RealDecide = true
	gh := githubClient()
	if gh != nil { // the reads are real; without credentials they stay stubs
		ia.Skip, ba.Skip = []string{"ReadIssue"}, []string{"ReadPR"}
	}
	eng, err := engine.New() // checks every policy against the schema; any error stops the worker
	if err != nil {
		log.Fatal(err)
	}
	var ws []worker.Worker
	for _, q := range []string{queues.Workflows, queues.WorkflowsAPI, queues.WorkflowsGitHub, queues.WorkflowsRuns,
		queues.WorkflowsChecks, queues.WorkflowsPolicy, queues.WorkflowsStart, queues.WorkflowsEvents} {
		w := worker.New(c, q, workerOptions(*deployment, build))
		register(w, ia, ba, pa, eng)
		if gh != nil {
			w.RegisterActivityWithOptions(gh.ReadIssue, activity.RegisterOptions{Name: github.ReadIssueName})
			w.RegisterActivityWithOptions(gh.ReadPR, activity.RegisterOptions{Name: github.ReadPRName})
		}
		if err := w.Start(); err != nil {
			log.Fatal(err)
		}
		ws = append(ws, w)
	}
	log.Printf("workers started on %d queues; deployment %q, build %q (empty: unversioned)", len(ws), *deployment, build)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM) // the deploy scripts stop a worker with TERM
	<-stop
	for _, w := range ws {
		w.Stop()
	}
}

// githubClient builds the read client from the App credentials the loop worker uses, or returns nil when they
// aren't set. The key comes from 1Password Connect (SPIKE_APP_OP_REF, "vault/item" with app_id and private_key)
// or, in tests, SPIKE_GITHUB_APP_KEY_FILE, and stays in memory; no error prints it. A reference that cannot be
// read stops the worker: stubbed reads would leave PR workflows unable to finish.
func githubClient() *ghclient.Client {
	app, inst, keyFile, ref := os.Getenv("SPIKE_GITHUB_APP_ID"), os.Getenv("SPIKE_GITHUB_INSTALLATION_ID"), os.Getenv("SPIKE_GITHUB_APP_KEY_FILE"), os.Getenv("SPIKE_APP_OP_REF")
	var key []byte
	switch {
	case ref != "":
		vault, item, ok := strings.Cut(ref, "/")
		if !ok {
			log.Fatal("SPIKE_APP_OP_REF must be vault/item")
		}
		cc, err := connect.FromHost()
		if err != nil {
			log.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		f, err := cc.Fields(ctx, vault, item, "app_id", "private_key")
		if err != nil {
			log.Fatal(err)
		}
		app, key = strings.TrimSpace(f["app_id"]), []byte(connect.RebuildPEM(f["private_key"]))
	case keyFile != "":
		b, err := os.ReadFile(keyFile)
		if err != nil {
			log.Fatal("cannot read the GitHub App key file")
		}
		key = b
	}
	if app == "" || inst == "" || len(key) == 0 {
		log.Print("no GitHub App credentials: ReadIssue and ReadPR stay stubs")
		return nil
	}
	return ghclient.New(ghclient.Options{AppID: app, InstallationID: inst, KeyPEM: key})
}
