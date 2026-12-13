// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"context"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	bworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ownership"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/machine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/workflow"
)

// receive starts the issue workflow with request_plan_change on a target in the given state, with a factory API
// store that holds what the store map holds. It returns the replies, the stored results and the stubs.
func receive(t *testing.T, state string, owner ownership.Owner, store map[string]machine.PlanReceipt) ([]machine.PlanReceipt, *iactivities.Activities) {
	t.Helper()
	workflow.ForceLive = true
	t.Cleanup(func() { workflow.ForceLive = false })
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	ia := iactivities.New()
	ia.Skip = []string{github.ReadIssueName, "ReadOwnership", "SignalWithStart", "StorePlanResult"}
	workflow.Register(env, ia)
	bworkflow.Register(env, bactivities.New())
	fake := func(name string, f any) { env.RegisterActivityWithOptions(f, activity.RegisterOptions{Name: name}) }
	fake(github.ReadIssueName, func(context.Context, github.ReadInput) (github.IssueSnapshot, error) {
		return github.IssueSnapshot{State: state}, nil
	})
	fake("ReadOwnership", func(context.Context, string) (ownership.Record, error) { return ownership.Record{Owner: owner}, nil })
	fake("ReadPlanRecord", func(_ context.Context, key string) (machine.PlanRecord, error) {
		r, ok := store[key]
		return machine.PlanRecord{Found: ok, Receipt: r}, nil
	})
	fake("StorePlanResult", func(_ context.Context, r machine.PlanReceipt) error { store[r.Key] = r; return nil })
	var replies []machine.PlanReceipt
	fake("SignalWithStart", func(_ context.Context, tg signals.Target) error {
		if tg.Signal == "plan_receipt" && tg.WorkflowID == "plan/I_1" {
			var r machine.PlanReceipt
			m := tg.Payload.(map[string]any)
			r.Key, r.Result, r.Reason, r.Revision = m["Key"].(string), m["Result"].(string), m["Reason"].(string), m["Revision"].(string)
			replies = append(replies, r)
		}
		return nil
	})
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "issue/o/r/5"})
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("request_plan_change", machine.PlanRequest{Key: "k1", Sender: "plan/I_1", Operation: "milestone"})
	}, time.Second)
	env.ExecuteWorkflow("Issue")
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("the receiver did not reply and exit: %v", env.GetWorkflowError())
	}
	return replies, ia
}

// TestReceiptBeforeRefusalAtStart: a write succeeded and its reply was lost, then the target closed (or went back
// to the loop) before the duplicate arrived. The duplicate starts the workflow on the changed target and gets the
// original receipt, with no second write and no refusal stored over it.
func TestReceiptBeforeRefusalAtStart(t *testing.T) {
	orig := machine.PlanReceipt{Key: "k1", Result: "applied", Revision: "r1"}
	for name, c := range map[string]struct {
		state string
		owner ownership.Owner
	}{"closed": {"closed", ownership.Workflow}, "handed_back": {"open", ownership.Loop}} {
		t.Run("receipt_before_refusal_at_start/"+name, func(t *testing.T) {
			store := map[string]machine.PlanReceipt{"k1": orig}
			replies, ia := receive(t, c.state, c.owner, store)
			if len(replies) != 1 || replies[0] != orig || store["k1"] != orig {
				t.Errorf("replies %v store %v, want the original receipt", replies, store)
			}
			if n := ia.Sum(iactivities.GitHubWrites, iactivities.APIWrites); n != 0 {
				t.Errorf("issue or API writes = %d, want 0", n)
			}
		})
	}
}

// TestRefusalStoredByKey: with no stored result a closed target stores closed and a loop-owned one not_owned,
// by key, and replies before exit.
func TestRefusalStoredByKey(t *testing.T) {
	for reason, c := range map[string]struct {
		state string
		owner ownership.Owner
	}{"closed": {"closed", ownership.Workflow}, "not_owned": {"open", ownership.Loop}} {
		t.Run(reason, func(t *testing.T) {
			store := map[string]machine.PlanReceipt{}
			replies, _ := receive(t, c.state, c.owner, store)
			want := machine.PlanReceipt{Key: "k1", Result: "refused", Reason: reason}
			if len(replies) != 1 || replies[0] != want || store["k1"] != want {
				t.Errorf("replies %v store %v, want %v", replies, store, want)
			}
		})
	}
}
