// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	bworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/workflow"
)

func TestWorkflow(t *testing.T) {
	t.Run("skeleton_duplicate_delivery_one_child", func(t *testing.T) {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		ia := iactivities.New()
		workflow.Register(env, ia)
		bworkflow.Register(env, bactivities.New())
		env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "issue/o/r/5"})
		bworkflow.Starts.Store(0)

		ready := workflow.Signal{Delivery: "d1", Kind: "issues", Action: "edited", Sender: "ann", Fields: map[string]string{"readiness": "Ready", "todo": "true"}}
		send := func(at time.Duration, sig workflow.Signal) {
			env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", sig) }, at)
		}
		send(time.Second, ready)                                                                              // the delivery that starts the workflow
		send(2*time.Second, ready)                                                                            // the same delivery again
		send(3*time.Second, workflow.Signal{Delivery: "d2", Kind: "issues", Action: "closed", Sender: "ann"}) // the real close
		env.ExecuteWorkflow("Issue")

		if !env.IsWorkflowCompleted() {
			t.Fatal("workflow did not complete")
		}
		if err := env.GetWorkflowError(); err != nil {
			t.Fatal(err)
		}
		if n := bworkflow.Starts.Load(); n != 1 {
			t.Errorf("build starts = %d, want 1", n)
		}
		if n := ia.Events("issue_child_ended"); n != 1 {
			t.Errorf("issue_child_ended = %d, want 1", n)
		}
		if n := ia.Sum(iactivities.GitHubWrites, iactivities.APIWrites); n != 0 {
			t.Errorf("GitHub and API writes = %d, want 0", n)
		}
		if n := ia.Sum(iactivities.Launches); n != 0 {
			t.Errorf("agent launches = %d, want 0", n)
		}
		if n := ia.Sum(iactivities.Ownership); n != 0 {
			t.Errorf("ownership changes = %d, want 0", n)
		}
	})
}

// TestDecideErrorIsAFault: a Decide activity that keeps failing must not read as a denial. The issue takes
// hold incident and records issue_fault; it starts no build.
func TestDecideErrorIsAFault(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	ia := iactivities.New()
	workflow.Register(env, ia)
	bworkflow.Register(env, bactivities.New())
	env.OnActivity("Decide", mock.Anything, mock.Anything).Return(nil, errors.New("engine down"))
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "issue/o/r/5"})
	bworkflow.Starts.Store(0)
	ready := workflow.Signal{Delivery: "d1", Kind: "issues", Action: "edited", Sender: "ann", Fields: map[string]string{"readiness": "Ready", "todo": "true"}}
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", ready) }, time.Second)
	env.ExecuteWorkflow("Issue")
	if n := ia.Events("issue_fault"); n != 1 {
		t.Errorf("issue_fault = %d, want 1", n)
	}
	if n := bworkflow.Starts.Load(); n != 0 {
		t.Errorf("build starts = %d, want 0", n)
	}
}

// TestStateQuery: the "state" query (read by factory/ui) answers before the first signal and after it.
func TestStateQuery(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	workflow.Register(env, iactivities.New())
	bworkflow.Register(env, bactivities.New())
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "issue/o/r/5"})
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
	ready := workflow.Signal{Delivery: "d1", Kind: "issues", Action: "edited", Sender: "ann", Fields: map[string]string{"readiness": "Ready"}}
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", ready) }, 2*time.Second)
	env.RegisterDelayedCallback(func() { after = stage() }, 3*time.Second)
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("github_event", workflow.Signal{Delivery: "d2", Kind: "issues", Action: "closed", Sender: "ann"})
	}, 4*time.Second)
	env.ExecuteWorkflow("Issue")
	if before == "" {
		t.Errorf("no stage before the first signal")
	}
	if after == "" || after == before {
		t.Errorf("stage after the first signal = %q, before = %q; want a different, nonempty stage", after, before)
	}
}

// TestRedeliveredEventAppliesOnce is S2: GitHub sends one delivery twice. The second send must not take a row
// (it used to take T45 and record a github_event).
func TestRedeliveredEventAppliesOnce(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	ia := iactivities.New()
	workflow.Register(env, ia)
	bworkflow.Register(env, bactivities.New())
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "issue/o/r/9002"})
	opened := workflow.Signal{Delivery: "S2-D1", Kind: "issues", Action: "opened", Sender: "ann"}
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", opened) }, time.Second)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", opened) }, 2*time.Second)
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("github_event", workflow.Signal{Delivery: "S2-D2", Kind: "issues", Action: "closed", Sender: "ann"})
	}, 3*time.Second)
	env.ExecuteWorkflow("Issue")
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if n := ia.Events("github_event"); n != 0 {
		t.Errorf("github_event (T45, the repeat) = %d, want 0", n)
	}
}

// run sends the signals one second apart, ending with a close, and returns the build starts and the activities.
func run(t *testing.T, sigs ...workflow.Signal) (builds int64, ia *iactivities.Activities) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	ia = iactivities.New()
	workflow.Register(env, ia)
	bworkflow.Register(env, bactivities.New())
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "issue/o/r/5"})
	bworkflow.Starts.Store(0)
	sigs = append(sigs, workflow.Signal{Delivery: "dz", Kind: "issues", Action: "closed", Sender: "ann"})
	for i, sig := range sigs {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", sig) }, time.Duration(i+1)*time.Second)
	}
	env.ExecuteWorkflow("Issue")
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	return bworkflow.Starts.Load(), ia
}

func sig(d, action string, fields map[string]string) workflow.Signal {
	return workflow.Signal{Delivery: d, Kind: "issues", Action: action, Sender: "ann", Fields: fields}
}

// TestTodoGatesTheBuild covers parked_ready, todo_at_start, todo_after_edit and ignore_status_outputs end to end.
func TestTodoGatesTheBuild(t *testing.T) {
	ready := map[string]string{"readiness": "Ready"}
	todoReady := map[string]string{"readiness": "Ready", "todo": "true"}
	for name, c := range map[string]struct {
		sigs   []workflow.Signal
		builds int64
	}{
		"parked_ready":                {[]workflow.Signal{sig("d1", "edited", ready)}, 0},
		"parked_ready_stays_parked":   {[]workflow.Signal{sig("d1", "edited", ready), sig("d2", "edited", ready)}, 0},
		"todo_at_start":               {[]workflow.Signal{sig("d1", "status_changed", nil)}, 0},
		"ready_with_todo_at_start":    {[]workflow.Signal{sig("d1", "edited", todoReady)}, 1},
		"todo_then_ready":             {[]workflow.Signal{sig("d1", "status_changed", nil), sig("d2", "edited", ready)}, 1},
		"ready_then_todo_refines":     {[]workflow.Signal{sig("d1", "edited", ready), sig("d2", "status_changed", nil)}, 0}, // T7, not T6
		"ignore_status_outputs":       {[]workflow.Signal{sig("d1", "edited", todoReady), sig("d2", "status_changed", nil), sig("d3", "status_changed", nil)}, 1},
		"todo_after_edit":             {[]workflow.Signal{sig("d1", "status_changed", nil), sig("d2", "edited", nil)}, 0},
		"ready_after_todo_after_edit": {[]workflow.Signal{sig("d1", "edited", nil), sig("d2", "status_changed", nil), sig("d3", "edited", ready)}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			if builds, _ := run(t, c.sigs...); builds != c.builds {
				t.Errorf("build starts = %d, want %d", builds, c.builds)
			}
		})
	}
}

// TestDeniedReadyAsksNoStartBuild: the row is chosen first. A denied SetReady takes T7, which starts no build,
// so the audit must not show an allowed StartBuild.
func TestDeniedReadyAsksNoStartBuild(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	workflow.Register(env, iactivities.New())
	bworkflow.Register(env, bactivities.New())
	var asked []string
	env.OnActivity("Decide", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		asked = append(asked, args.Get(1).(map[string]any)["Action"].(string))
	}).Return(policy.Decision{Outcome: policy.Deny}, nil)
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "issue/o/r/5"})
	ready := workflow.Signal{Delivery: "d1", Kind: "issues", Action: "edited", Sender: "ann", Fields: map[string]string{"readiness": "Ready", "todo": "true"}}
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", ready) }, time.Second)
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("github_event", workflow.Signal{Delivery: "d2", Kind: "issues", Action: "closed", Sender: "ann"})
	}, 2*time.Second)
	env.ExecuteWorkflow("Issue")
	if !slices.Equal(asked, []string{"SetReady"}) {
		t.Errorf("policy asked %v, want [SetReady]", asked)
	}
}

// TestLiveStatusWritesCarryTheIssue: in live mode SetIssueStatus gets the issue and the Status the row names,
// not the bare workflow ID that the stub ignored. Skeleton mode still writes nothing.
func TestLiveStatusWritesCarryTheIssue(t *testing.T) {
	for _, live := range []bool{true, false} {
		workflow.ForceLive = live
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		ia := iactivities.New()
		workflow.Register(env, ia)
		bworkflow.Register(env, bactivities.New())
		var got []github.StatusInput
		env.OnActivity("SetIssueStatus", mock.Anything, mock.Anything).Return(
			func(_ context.Context, in any) (any, error) { // the stub's signature; the input arrives as a decoded map
				var si github.StatusInput
				b, _ := json.Marshal(in)
				_ = json.Unmarshal(b, &si)
				got = append(got, si)
				return nil, nil
			})
		env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "issue/o/r/5"})
		todoReady := map[string]string{"readiness": "Ready", "todo": "true"}
		env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", sig("d1", "edited", todoReady)) }, time.Second)
		env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", sig("d2", "closed", nil)) }, 2*time.Second)
		env.ExecuteWorkflow("Issue")
		if err := env.GetWorkflowError(); err != nil {
			t.Fatal(err)
		}
		want := []github.StatusInput{{Ref: "o/r#5", Status: "in_progress"}, {Ref: "o/r#5", Status: "in_review"}}
		if !live {
			want = nil
		}
		if len(got) != len(want) || (live && (got[0] != want[0] || got[1] != want[1])) {
			t.Errorf("live=%v: SetIssueStatus inputs = %+v, want %+v", live, got, want)
		}
	}
	workflow.ForceLive = false
}
