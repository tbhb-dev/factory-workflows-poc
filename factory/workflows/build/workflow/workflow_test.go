// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	sdkworkflow "go.temporal.io/sdk/workflow"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
)

// live runs Build in live mode with fake activities, and returns the result and the order the activities ran in.
func live(t *testing.T, state string) (contracts.BuildResult, []string, []any) {
	t.Helper()
	workflow.ForceLive = true
	t.Cleanup(func() { workflow.ForceLive = false })
	var order []string
	var inputs []any
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(workflow.Build, sdkworkflow.RegisterOptions{Name: "Build"})
	reg := func(name string, f any) { env.RegisterActivityWithOptions(f, activity.RegisterOptions{Name: name}) }
	reg(github.ReadIssueName, func(context.Context, github.ReadInput) (github.IssueSnapshot, error) {
		order = append(order, "ReadIssue")
		return github.IssueSnapshot{Title: "T", Body: "B"}, nil
	})
	reg(runs.LaunchRunName, func(_ context.Context, r runs.Request) (runs.Launched, error) {
		order = append(order, "LaunchRun")
		inputs = append(inputs, r)
		return runs.Launched{ID: "r1"}, nil
	})
	reg(runs.AwaitRunName, func(context.Context, runs.Launched) (runs.Record, error) {
		order = append(order, "AwaitRun")
		return runs.Record{ID: "r1", ExitCode: "0", Pushed: true}, nil
	})
	reg(runs.CheckRunOutputName, func(context.Context, map[string]any) (runs.Output, error) {
		order = append(order, "CheckRunOutput")
		return runs.Output{State: state, Evidence: "why"}, nil
	})
	reg(github.OpenPRName, func(_ context.Context, in github.OpenPRInput) (github.PRRef, error) {
		order = append(order, "OpenPR")
		inputs = append(inputs, in)
		return github.PRRef{Ref: "o/r#9", Number: 9}, nil
	})
	reg("SignalWithStart", func(_ context.Context, in signals.Target) error {
		order = append(order, "SignalWithStart")
		inputs = append(inputs, in)
		return nil
	})
	env.ExecuteWorkflow("Build", contracts.BuildInput{Issue: contracts.Ref{Owner: "o", Repo: "r", N: 5}})
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var res contracts.BuildResult
	if err := env.GetWorkflowResult(&res); err != nil {
		t.Fatal(err)
	}
	return res, order, inputs
}

func TestLiveBuildOpensThePRAndHandsItToItsWorkflow(t *testing.T) {
	res, order, inputs := live(t, "met")
	want := []string{"ReadIssue", "LaunchRun", "AwaitRun", "CheckRunOutput", "OpenPR", "SignalWithStart"}
	if !slices.Equal(order, want) || res.Fault != "" {
		t.Fatalf("order = %v, fault = %q", order, res.Fault)
	}
	if len(res.Undelivered) != 1 || res.Undelivered[0].Reason != "pr/o/r/9" {
		t.Errorf("undelivered = %+v", res.Undelivered)
	}
	if r := inputs[0].(runs.Request); r.Profile != runs.ProfileBuild || !strings.Contains(r.Prompt, "Title: T") {
		t.Errorf("launch = %+v", r)
	}
	if s := inputs[2].(signals.Target); s.WorkflowID != "pr/o/r/9" || s.WorkflowType != "PR" || s.Signal != "github_event" {
		t.Errorf("signal = %+v", s)
	}
}

func TestLiveBuildStopsWithAFaultWhenTheRunIsNotMet(t *testing.T) {
	res, order, _ := live(t, "unmet")
	if !strings.Contains(res.Fault, "unmet") || slices.Contains(order, "OpenPR") {
		t.Errorf("fault = %q, order = %v", res.Fault, order)
	}
}
