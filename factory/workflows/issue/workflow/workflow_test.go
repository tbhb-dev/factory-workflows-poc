// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"testing"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	bworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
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

		ready := workflow.Signal{Delivery: "d1", Kind: "issues", Action: "edited", Sender: "ann", Fields: map[string]string{"readiness": "Ready"}}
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
