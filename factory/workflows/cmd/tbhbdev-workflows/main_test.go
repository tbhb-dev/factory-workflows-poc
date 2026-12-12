// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"slices"
	"testing"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ownership"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy/engine"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	pactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/activities"
	pworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/workflow"
)

const prRef = "o/r#7"

// runPR runs the PR workflow on the real engine, registered as the worker main does.
func runPR(t *testing.T, botShare int, snap pactivities.Snap, sigs ...pworkflow.Signal) *pactivities.Activities {
	t.Helper()
	pworkflow.ForceLive = true
	t.Cleanup(func() { pworkflow.ForceLive = false })
	eng, err := engine.New()
	if err != nil {
		t.Fatal(err)
	}
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	ia, pa := iactivities.New(), pactivities.New()
	ia.RealDecide = true
	pa.BotShare, pa.RealDecide = botShare, true
	pa.SetPR(prRef, snap)
	register(env, ia, bactivities.New(), pa, eng)
	pa.RegisterShared(env) // the PR test's stubs of ReadPR, ReadOwnership and the rest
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
	return pa
}

var (
	opened = pworkflow.Signal{Delivery: "d1", Kind: "pull_request", Action: "opened", Sender: "x"}
	merged = pworkflow.Signal{Delivery: "d2", Kind: "pull_request", Action: "closed", Sender: "x"}
)

// TestAdmissionOnRealEngine is slice d's canary cases, answered by the Cedar policies.
func TestAdmissionOnRealEngine(t *testing.T) {
	bucket := ownership.Bucket(prRef)
	in, out := bucket+1, bucket // bot_share: the bucket is under in, not under out
	renovate := pactivities.Snap{Author: pactivities.RenovateBot, Merged: true, Closed: true}

	t.Run("renovate_in_share_takes_T1", func(t *testing.T) {
		a := runPR(t, in, renovate, opened, merged)
		if got := a.Owners(); !slices.Equal(got, []string{"workflow"}) {
			t.Errorf("RecordOwnership owners = %v, want [workflow]", got)
		}
	})
	for name, c := range map[string]struct {
		share int
		snap  pactivities.Snap
	}{
		"renovate_outside_share": {out, renovate},
		"other_author":           {in, pactivities.Snap{Author: "ann"}},
		"other_bot":              {in, pactivities.Snap{Author: "dependabot[bot]"}},
		"skip_workflow":          {in, pactivities.Snap{Author: pactivities.RenovateBot, Labels: []string{"skip_workflow"}}},
	} {
		t.Run("T2_"+name+"_records_loop", func(t *testing.T) {
			a := runPR(t, c.share, c.snap, opened)
			if got := a.Owners(); !slices.Equal(got, []string{"loop"}) {
				t.Errorf("RecordOwnership owners = %v, want [loop]", got)
			}
			if n := a.Sum(pactivities.GitHubWrites, pactivities.Launches); n != 0 {
				t.Errorf("writes and launches = %d, want 0", n)
			}
		})
	}
	t.Run("duplicate_pr_opened_one_record", func(t *testing.T) {
		a := runPR(t, in, renovate, opened, opened, merged)
		if got := a.Owners(); !slices.Equal(got, []string{"workflow"}) {
			t.Errorf("RecordOwnership owners = %v, want one record", got)
		}
	})
}
