// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/workflow"
)

// review runs an admitted PR through the review path with fake runs and GitHub writes, and returns the order of
// the calls and the verdict posted.
func review(t *testing.T, verdict string, headMoved bool) (order []string, posted string) {
	t.Helper()
	workflow.ForceLive, workflow.ForceReview = true, true
	t.Cleanup(func() { workflow.ForceLive, workflow.ForceReview = false, false })
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	a := activities.New()
	a.Share = 100
	a.Skip = append([]string{runs.LaunchRunName, runs.AwaitRunName, runs.CheckRunOutputName}, activities.RealNames...)
	a.SetPR(prRef, activities.Snap{Author: "ann", Head: "abc123456789", Merged: true, Closed: true})
	workflow.Register(env, a)
	a.RegisterShared(env)
	reg := func(name string, f any) { env.RegisterActivityWithOptions(f, activity.RegisterOptions{Name: name}) }
	reg(runs.LaunchRunName, func(context.Context, runs.Request) (runs.Launched, error) {
		order = append(order, "LaunchRun")
		return runs.Launched{ID: "r"}, nil
	})
	reg(runs.AwaitRunName, func(context.Context, runs.Launched) (runs.Record, error) {
		order = append(order, "AwaitRun")
		return runs.Record{ExitCode: "0", Verdict: verdict}, nil
	})
	reg(runs.CheckRunOutputName, func(context.Context, map[string]any) (runs.Output, error) {
		order = append(order, "CheckRunOutput")
		return runs.Output{State: "met"}, nil
	})
	reg(github.PostReviewName, func(_ context.Context, in github.ReviewInput) error {
		order = append(order, "PostReview")
		posted = in.Verdict
		return nil
	})
	reg(github.EnqueuePRName, func(context.Context, github.EnqueueInput) error {
		order = append(order, "EnqueuePR")
		if headMoved {
			return temporal.NewNonRetryableApplicationError("moved", github.HeadMoved, nil)
		}
		return nil
	})
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "pr/o/r/7"})
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", opened) }, time.Second)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", merged) }, 2*time.Second)
	env.ExecuteWorkflow("PR")
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	return order, posted
}

func TestReviewApprovesAndEnqueuesOnGO(t *testing.T) {
	order, posted := review(t, "GO", false)
	want := []string{"LaunchRun", "AwaitRun", "CheckRunOutput", "PostReview", "EnqueuePR"}
	if !slices.Equal(order, want) || posted != "GO" {
		t.Errorf("order = %v, posted = %q", order, posted)
	}
}

func TestReviewPostsButDoesNotEnqueueOnBLOCK(t *testing.T) {
	order, posted := review(t, "BLOCK", false)
	if slices.Contains(order, "EnqueuePR") || posted != "BLOCK" {
		t.Errorf("order = %v, posted = %q", order, posted)
	}
}

func TestReviewDoesNotRetryAMovedHead(t *testing.T) {
	order, _ := review(t, "GO", true)
	if n := slices.Index(order, "EnqueuePR"); n < 0 || slices.Contains(order[n+1:], "EnqueuePR") {
		t.Errorf("order = %v, want one EnqueuePR", order)
	}
}
