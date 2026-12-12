// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Command tbhbdev-workflows is the worker main. For the skeleton it registers the issue, build and PR
// workflows and every stub activity on each queue's worker.
package main

import (
	"flag"
	"log"
	"os"
	"os/signal"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	bworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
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

func main() {
	addr := flag.String("addr", "localhost:7233", "Temporal frontend")
	ns := flag.String("namespace", "default", "Temporal namespace; one ending in -live is live mode, any other is skeleton")
	flag.Parse()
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
		w := worker.New(c, q, worker.Options{})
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
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
	for _, w := range ws {
		w.Stop()
	}
}

// githubClient builds the read client from the App credentials the loop worker uses, or returns nil when they
// aren't set. The key stays in memory and no error prints it.
func githubClient() *ghclient.Client {
	app, inst, keyFile := os.Getenv("SPIKE_GITHUB_APP_ID"), os.Getenv("SPIKE_GITHUB_INSTALLATION_ID"), os.Getenv("SPIKE_GITHUB_APP_KEY_FILE")
	if app == "" || inst == "" || keyFile == "" {
		log.Print("no GitHub App credentials: ReadIssue and ReadPR stay stubs")
		return nil
	}
	key, err := os.ReadFile(keyFile)
	if err != nil {
		log.Fatal("cannot read the GitHub App key file")
	}
	return ghclient.New(ghclient.Options{AppID: app, InstallationID: inst, KeyPEM: key})
}
