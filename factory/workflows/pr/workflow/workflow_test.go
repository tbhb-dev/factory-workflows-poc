// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	bworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	iworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/workflow"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/workflow"
)

const prRef = "o/r#7"

// run sends the signals to a PR workflow on the stubs and returns the stubs.
func run(t *testing.T, live bool, botShare int, snap activities.Snap, sigs ...workflow.Signal) *activities.Activities {
	t.Helper()
	workflow.ForceLive = live
	t.Cleanup(func() { workflow.ForceLive = false })
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	a := activities.New()
	a.BotShare = botShare
	a.SetPR(prRef, snap)
	workflow.Register(env, a)
	a.RegisterShared(env)
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "pr/o/r/7"})
	for i, s := range sigs {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", s) }, time.Duration(i+1)*time.Second)
	}
	env.ExecuteWorkflow("PR")
	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	return a
}

var (
	opened = workflow.Signal{Delivery: "d1", Kind: "pull_request", Action: "opened", Sender: "x"}
	merged = workflow.Signal{Delivery: "d2", Kind: "pull_request", Action: "closed", Sender: "x"}
)

// The canary cases run on the real engine, in cmd/tbhbdev-workflows.
func TestWorkflow(t *testing.T) {
	renovate := activities.Snap{Author: activities.RenovateBot, Merged: true, Closed: true}
	person := activities.Snap{Author: "ann", Merged: true, Closed: true}

	t.Run("skeleton_any_author_takes_T1_and_ends_merged", func(t *testing.T) {
		for _, snap := range []activities.Snap{person, renovate, {Author: "ann", Labels: []string{"skip_workflow"}, Merged: true}} {
			a := run(t, false, 0, snap, opened, merged)
			if n := a.Sum(activities.GitHubWrites, activities.Launches, activities.Ownership, activities.Signals); n != 0 {
				t.Errorf("writes, launches, ownership and signals = %d, want 0", n)
			}
			if n := a.Calls("ReadOwnership"); n != 0 {
				t.Errorf("ReadOwnership = %d, want 0 in skeleton mode", n)
			}
		}
	})
}

// TestWorkerRegistration registers every entity as the worker main does; a duplicate activity name panics.
func TestWorkerRegistration(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	iworkflow.Register(env, iactivities.New())
	bworkflow.Register(env, bactivities.New())
	workflow.Register(env, activities.New())
}

// TestDecideErrorIsAFault: a Decide activity that keeps failing must not read as a denial. A denial of AdmitPR
// takes T2 and records the loop as owner; a fault records pr_fault and records no owner at all.
func TestDecideErrorIsAFault(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	a := activities.New()
	a.SetPR(prRef, activities.Snap{Author: "ann"})
	workflow.ForceLive = true
	t.Cleanup(func() { workflow.ForceLive = false })
	workflow.Register(env, a)
	a.RegisterShared(env)
	env.OnActivity("Decide", mock.Anything, mock.Anything).Return(nil, errors.New("engine down"))
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "pr/o/r/7"})
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", opened) }, time.Second)
	env.ExecuteWorkflow("PR")
	if got := a.Owners(); len(got) != 0 {
		t.Errorf("RecordOwnership owners = %v, want none: a Decide error must not read as a deny", got)
	}
	if n := a.Calls("RecordEvent"); n == 0 {
		t.Error("RecordEvent = 0, want the pr_fault event")
	}
}

// TestStateQuery: the "state" query (read by factory/ui) answers before the first signal and after it.
func TestStateQuery(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	a := activities.New()
	a.SetPR(prRef, activities.Snap{Author: "ann", Merged: true, Closed: true})
	workflow.Register(env, a)
	a.RegisterShared(env)
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "pr/o/r/7"})
	stage := func() string {
		v, err := env.QueryWorkflow("state")
		if err != nil {
			t.Fatal(err)
		}
		var s struct{ Stage string }
		if err := v.Get(&s); err != nil {
			t.Fatal(err)
		}
		return s.Stage
	}
	var before, after string
	env.RegisterDelayedCallback(func() { before = stage() }, time.Second)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", opened) }, 2*time.Second)
	env.RegisterDelayedCallback(func() { after = stage() }, 3*time.Second)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", merged) }, 4*time.Second)
	env.ExecuteWorkflow("PR")
	if before == "" {
		t.Errorf("no stage before the first signal")
	}
	if after == "" || after == before {
		t.Errorf("stage after the first signal = %q, before = %q; want a different, nonempty stage", after, before)
	}
}
