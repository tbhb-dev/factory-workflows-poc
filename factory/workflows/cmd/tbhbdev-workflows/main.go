// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Command tbhbdev-workflows is the worker main. For the skeleton it registers the issue, build, PR and plan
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

	enumspb "go.temporal.io/api/enums/v1"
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
	runclient "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs/client"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	iworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/workflow"
	plactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/activities"
	plworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/workflow"
	pactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/activities"
	pworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/workflow"
)

// register adds every workflow and activity to a worker. The engine's Decide replaces the issue stub's.
func register(w worker.Registry, ia *iactivities.Activities, ba *bactivities.Activities, pa *pactivities.Activities, eng *engine.Engine) {
	iworkflow.Register(w, ia)
	bworkflow.Register(w, ba)
	pworkflow.Register(w, pa)
	plworkflow.Register(w, plactivities.New()) // planner-only names; the shared ones come from the stubs above
	w.RegisterActivityWithOptions(eng.Decide, activity.RegisterOptions{Name: policy.DecideName})
}

// stepAside has the stubs leave the names that the real activities register: a real worker panics on a duplicate.
// The PR's Share and BotShare are 100 because the ownership stub is all a live run has of the canary's decision;
// the PRs the build opens are authored by the spike App's bot.
func registerReal(w worker.Registry, real *bactivities.Real, preal *pactivities.Real, pa *pactivities.Activities) {
	real.Register(w)
	preal.Register(w)
	pa.RegisterOnly(w, "ReadOwnership")
	w.RegisterActivityWithOptions(signals.SignalWithStart, activity.RegisterOptions{Name: "SignalWithStart"})
}

func stepAside(ia *iactivities.Activities, ba *bactivities.Activities, pa *pactivities.Activities) {
	ia.Skip = append(ia.Skip, bactivities.RealNames...)
	ia.Skip = append(ia.Skip, "SignalWithStart", "ReadOwnership") // ReadOwnership: the PR's stub answers with the share
	ba.Skip = append(ba.Skip, bactivities.RealNames...)
	pa.Skip = append(pa.Skip, pactivities.RealNames...)
	pa.Share, pa.BotShare = 100, 100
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
	var preal *pactivities.Real
	ia.RealDecide = true
	gh := githubClient()
	var ireal *iactivities.Real
	if gh != nil { // the reads and the issue's writes are real; without credentials they stay stubs
		ireal = &iactivities.Real{GH: gh, Status: statusConfigured()}
		ia.Skip, ba.Skip = append([]string{"ReadIssue"}, ireal.Names()...), []string{"ReadPR"}
	}
	rl := runLauncher(gh)
	var real *bactivities.Real
	if rl != nil { // real runs, PR opening and merging; the stubs of these names step aside
		real = &bactivities.Real{Runs: rl, GH: gh}
		rev := reviewsClient()
		if rev == nil {
			log.Fatal("SPIKE_LOCAL_RUNS=1 needs SPIKE_REVIEWS_APP_OP_REF: a review needs an App that isn't the PR's author")
		}
		preal = &pactivities.Real{GH: gh, Reviews: rev}
		stepAside(ia, ba, pa)
		signals.Default = temporalSignals{c}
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
		if real != nil {
			registerReal(w, real, preal, pa)
		}
		if gh != nil {
			w.RegisterActivityWithOptions(gh.ReadIssue, activity.RegisterOptions{Name: github.ReadIssueName})
			w.RegisterActivityWithOptions(gh.ReadPR, activity.RegisterOptions{Name: github.ReadPRName})
			ireal.Register(w)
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

// githubClient builds the spike App's client from the App credentials, or returns nil when they
// aren't set. The key comes from 1Password Connect (SPIKE_APP_OP_REF, "vault/item" with app_id and private_key)
// or, in tests, SPIKE_GITHUB_APP_KEY_FILE, and stays in memory; no error prints it. A reference that cannot be
// read stops the worker: stubbed reads would leave PR workflows unable to finish. SPIKE_REPO names the one
// repository the client may touch (default: ghclient.Repo, the PoC repository).
func githubClient() *ghclient.Client {
	app, inst, keyFile, ref := os.Getenv("SPIKE_GITHUB_APP_ID"), os.Getenv("SPIKE_GITHUB_INSTALLATION_ID"), os.Getenv("SPIKE_GITHUB_APP_KEY_FILE"), os.Getenv("SPIKE_APP_OP_REF")
	var key []byte
	switch {
	case ref != "":
		app, key = connectApp(ref)
	case keyFile != "":
		b, err := os.ReadFile(keyFile)
		if err != nil {
			log.Fatal("cannot read the GitHub App key file")
		}
		key = b
	}
	if app == "" || (inst == "" && ref == "") || len(key) == 0 {
		log.Print("no GitHub App credentials: ReadIssue and ReadPR stay stubs")
		return nil
	}
	return ghclient.New(ghclient.Options{AppID: app, InstallationID: inst, KeyPEM: key, Repo: env("SPIKE_REPO", ghclient.Repo),
		StatusProjectID: os.Getenv("SPIKE_STATUS_PROJECT_ID"), StatusFieldID: os.Getenv("SPIKE_STATUS_FIELD_ID"),
		StatusOptions: map[string]string{"in_progress": os.Getenv("SPIKE_STATUS_IN_PROGRESS_ID"), "in_review": os.Getenv("SPIKE_STATUS_IN_REVIEW_ID")}})
}

// statusConfigured reports whether the Work project's Status IDs are all set (SPIKE_STATUS_PROJECT_ID,
// SPIKE_STATUS_FIELD_ID, SPIKE_STATUS_IN_PROGRESS_ID, SPIKE_STATUS_IN_REVIEW_ID). If not, SetIssueStatus stays a
// stub and the worker says so; the label and comment writes are real either way.
func statusConfigured() bool {
	for _, v := range []string{"SPIKE_STATUS_PROJECT_ID", "SPIKE_STATUS_FIELD_ID", "SPIKE_STATUS_IN_PROGRESS_ID", "SPIKE_STATUS_IN_REVIEW_ID"} {
		if os.Getenv(v) == "" {
			log.Printf("%s is not set: SetIssueStatus stays a stub", v)
			return false
		}
	}
	return true
}

// reviewsClient builds the reviews App's client from SPIKE_REVIEWS_APP_OP_REF, or returns nil. Its installation
// on the repository is looked up with the App's own JWT.
func reviewsClient() *ghclient.Client {
	ref := os.Getenv("SPIKE_REVIEWS_APP_OP_REF")
	if ref == "" {
		return nil
	}
	app, key := connectApp(ref)
	return ghclient.New(ghclient.Options{AppID: app, KeyPEM: key, Repo: env("SPIKE_REPO", ghclient.Repo)})
}

func connectApp(ref string) (app string, key []byte) {
	vault, item, ok := strings.Cut(ref, "/")
	if !ok {
		log.Fatal("an App reference must be vault/item")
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
	return strings.TrimSpace(f["app_id"]), []byte(connect.RebuildPEM(f["private_key"]))
}

// runLauncher builds the local run launcher from SPIKE_LOCAL_RUNS=1 and the run settings
// (SPIKE_STATE_DIR, SPIKE_CLAUDE_BIN, SPIKE_RUN_PATH, SPIKE_GITLEAKS), plus SPIKE_CLAUDE_TOKEN_FILE and
// SPIKE_RUN_MODEL. It returns nil when runs aren't switched on.
func runLauncher(gh *ghclient.Client) *runclient.Local {
	if os.Getenv("SPIKE_LOCAL_RUNS") != "1" || gh == nil {
		return nil
	}
	state, tok := os.Getenv("SPIKE_STATE_DIR"), os.Getenv("SPIKE_CLAUDE_TOKEN_FILE")
	if state == "" || tok == "" {
		log.Fatal("SPIKE_LOCAL_RUNS=1 needs SPIKE_STATE_DIR and SPIKE_CLAUDE_TOKEN_FILE")
	}
	return &runclient.Local{State: state, Repo: env("SPIKE_REPO", ghclient.Repo), TokenFile: tok, ClaudeBin: os.Getenv("SPIKE_CLAUDE_BIN"),
		RunPath: env("SPIKE_RUN_PATH", "/usr/bin:/bin:/usr/sbin:/sbin"), Model: env("SPIKE_RUN_MODEL", "claude-sonnet-5-5"),
		Gitleaks: env("SPIKE_GITLEAKS", "gitleaks"), GitToken: gh.Token}
}

// temporalSignals sends a signal-with-start through the worker's own Temporal client.
type temporalSignals struct{ c client.Client }

func (t temporalSignals) Send(ctx context.Context, r signals.Request) error {
	_, err := t.c.SignalWithStartWorkflow(ctx, r.WorkflowID, r.Signal, r.Payload, client.StartWorkflowOptions{
		ID: r.WorkflowID, TaskQueue: r.TaskQueue, WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE}, r.WorkflowType)
	return err
}
