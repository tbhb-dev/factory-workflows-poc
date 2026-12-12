// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"slices"
	"testing"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	bworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ownership"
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

// inShare finds a PR number's bucket under or over the share, by checking the share against the test PR's bucket.
func TestWorkflow(t *testing.T) {
	bucket := ownership.Bucket(prRef)
	in, out := bucket+1, bucket // bot_share in percent: the bucket is under in, not under out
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
	t.Run("canary_renovate_in_share_takes_T1", func(t *testing.T) {
		a := run(t, true, in, renovate, opened, merged)
		if got := a.Owners(); !slices.Equal(got, []string{"workflow"}) {
			t.Errorf("RecordOwnership owners = %v, want [workflow]", got)
		}
		if n := a.Calls("SignalWithStart"); n != 1 {
			t.Errorf("main signal-with-start = %d, want 1 (T21)", n)
		}
	})
	t.Run("canary_T2_cases_record_loop", func(t *testing.T) {
		cases := map[string]struct {
			share int
			snap  activities.Snap
		}{
			"renovate_outside_share": {out, renovate},
			"other_author":           {in, activities.Snap{Author: "ann"}},
			"other_bot":              {in, activities.Snap{Author: "dependabot[bot]"}},
			"skip_workflow":          {in, activities.Snap{Author: activities.RenovateBot, Labels: []string{"skip_workflow"}}},
		}
		for name, c := range cases {
			t.Run(name, func(t *testing.T) {
				a := run(t, true, c.share, c.snap, opened)
				if got := a.Owners(); !slices.Equal(got, []string{"loop"}) {
					t.Errorf("RecordOwnership owners = %v, want [loop]", got)
				}
				if n := a.Sum(activities.GitHubWrites, activities.Launches); n != 0 {
					t.Errorf("writes and launches = %d, want 0", n)
				}
			})
		}
	})
	t.Run("duplicate_pr_opened_one_execution", func(t *testing.T) {
		a := run(t, true, in, renovate, opened, opened, merged)
		if got := a.Owners(); !slices.Equal(got, []string{"workflow"}) {
			t.Errorf("RecordOwnership owners = %v, want one record", got)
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
