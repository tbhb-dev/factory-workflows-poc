// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
	sdkworkflow "go.temporal.io/sdk/workflow"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/machine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/workflow"
)

// pool is one active Plan with a goal and one open member.
var pool = machine.Read{
	Issues: map[string]machine.Issue{"x": {ID: "x", Type: "Task"}},
	Plans:  []machine.Plan{{ID: "P1", Slug: "p", Priority: 1, Lifecycle: "active", Links: []string{"x"}}},
	Goals:  []machine.Goal{{ID: "G1", Rank: 1, Plans: []string{"P1"}}},
}

type harness struct {
	env   *testsuite.TestWorkflowEnvironment
	ia    *iactivities.Activities
	calls map[string]int
	state machine.State
}

// start runs Plan with fakes for the reads and run calls and the issue stubs for the other shared names. It sends
// the signals a second apart, reads the state at 9 min and cancels at 10.
func start(t *testing.T, live bool, owner string, launchErr bool, sigs ...workflow.Recheck) *harness {
	t.Helper()
	workflow.ForceLive = live
	t.Cleanup(func() { workflow.ForceLive = false })
	var suite testsuite.WorkflowTestSuite
	h := &harness{env: suite.NewTestWorkflowEnvironment(), ia: iactivities.New(), calls: map[string]int{}}
	h.env.RegisterWorkflowWithOptions(workflow.Plan, sdkworkflow.RegisterOptions{Name: "Plan"})
	h.ia.Skip = []string{"ReadOwnership", runs.LaunchRunName, runs.AwaitRunName}
	h.ia.Register(h.env) // the shared names: Decide answers allow
	fake := func(name string, f any) { h.env.RegisterActivityWithOptions(f, activity.RegisterOptions{Name: name}) }
	fake("ReadOwnership", func(context.Context, string) (activities.Owner, error) {
		h.calls["ReadOwnership"]++
		return activities.Owner{Owner: owner, Found: true}, nil
	})
	fake("ReadPlan", func(context.Context, string) (machine.Read, error) {
		h.calls["ReadPlan"]++
		return pool, nil
	})
	fake(runs.LaunchRunName, func(context.Context, runs.Request) (runs.Launched, error) {
		h.calls["LaunchRun"]++
		if launchErr {
			return runs.Launched{}, errors.New("reply lost")
		}
		return runs.Launched{ID: "r1"}, nil
	})
	fake("LookupRun", func(context.Context, activities.Lookup) (activities.Found, error) {
		h.calls["LookupRun"]++
		return activities.Found{State: "live"}, nil
	})
	fake(runs.AwaitRunName, func(context.Context, runs.Launched) (runs.Record, error) {
		h.calls["AwaitRun"]++
		return runs.Record{ID: "r1"}, nil
	})
	h.env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "plan/I_1"})
	for i, s := range sigs {
		h.env.RegisterDelayedCallback(func() { h.env.SignalWorkflow("recheck_plan", s) }, time.Duration(i+1)*time.Second)
	}
	h.env.RegisterDelayedCallback(func() {
		if v, err := h.env.QueryWorkflow("state"); err == nil {
			_ = v.Get(&h.state)
		}
	}, 9*time.Minute)
	h.env.RegisterDelayedCallback(h.env.CancelWorkflow, 10*time.Minute)
	h.env.ExecuteWorkflow("Plan")
	if !h.env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	return h
}

func duplicateStartAndSkeleton(t *testing.T) {
	h := start(t, false, "", false, workflow.Recheck{Tracker: "I_1", ChangeID: "c1"}, workflow.Recheck{Tracker: "I_1", ChangeID: "c1"})
	if h.state.Stage != machine.Planning || !h.state.Confirmed || h.state.Attempt != 1 {
		t.Errorf("skeleton state = %+v", h.state)
	}
	if h.calls["ReadPlan"] != 1 {
		t.Errorf("ReadPlan = %d, want 1: the repeat change ID is dropped", h.calls["ReadPlan"])
	}
	if n := h.calls["LaunchRun"] + h.calls["ReadOwnership"] + h.ia.Sum(iactivities.Ownership); n != 0 {
		t.Errorf("a skeleton launched or touched ownership: %d calls", n)
	}
}

func liveLoopOwnerEnds(t *testing.T) {
	h := start(t, true, "loop", false, workflow.Recheck{Tracker: "I_1", ChangeID: "c1"})
	if err := h.env.GetWorkflowError(); err != nil {
		t.Fatalf("T33 should end cleanly: %v", err)
	}
	if h.calls["ReadPlan"]+h.calls["LaunchRun"] != 0 {
		t.Errorf("not_owned read or launched: %v", h.calls)
	}
}

func capacityThenLostReplyLive(t *testing.T) {
	h := start(t, true, "workflow", true, workflow.Recheck{Tracker: "I_1", ChangeID: "c1"})
	if h.calls["LookupRun"] == 0 || h.calls["AwaitRun"] == 0 {
		t.Errorf("the lost reply was not recovered by key: %v", h.calls)
	}
	if h.state.Attempt != 1 || !h.state.Confirmed || h.state.LookupFlag {
		t.Errorf("state = %+v: one attempt, confirmed by lookup (T12), flag cleared", h.state)
	}
}

// TestRequirements runs the workflow checks under the requirement IDs they cover.
func TestRequirements(t *testing.T) {
	t.Run("PLAN-R1/duplicate_start_and_skeleton", duplicateStartAndSkeleton)
	t.Run("PLAN-R1/duplicate_start_and_skeleton_live_loop_owner", liveLoopOwnerEnds)
	t.Run("PLAN-R7/capacity_then_lost_reply_live", capacityThenLostReplyLive)
}
