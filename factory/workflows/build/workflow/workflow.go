// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ids"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/mode"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/queues"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
)

// Starts counts the stub's executions, for the skeleton's acceptance test.
var Starts atomic.Int64

// ForceLive makes a test run in live mode: the test environment's namespace can't be set.
var ForceLive bool

// attachSignal has the shape of the PR workflow's github_event payload. A PR that the build opened starts its
// workflow with it, as the dispatcher would for the webhook of an opened PR.
type attachSignal struct {
	Delivery, Kind, Action, Sender string
	Fields                         map[string]string
}

// Build in skeleton mode is a stub: no-op stages, a fixed result with an empty delivery. In live mode it is a
// straight line with no machine rows yet: read the issue, run the author, check the run, open the PR, and hand
// the PR to its workflow. It ends once the PR is attached; the PR workflow carries it to merge.
func Build(ctx workflow.Context, in contracts.BuildInput) (contracts.BuildResult, error) {
	Starts.Add(1)
	info := workflow.GetInfo(ctx)
	if !ForceLive && mode.FromNamespace(info.Namespace) == mode.Skeleton {
		return contracts.BuildResult{Version: 1, Delivered: map[string]string{}}, nil
	}
	repo := in.Issue.Owner + "/" + in.Issue.Repo
	issueRef := fmt.Sprintf("%s#%d", repo, in.Issue.N)
	fault := func(f string, a ...any) (contracts.BuildResult, error) {
		return contracts.BuildResult{Version: 1, Delivered: map[string]string{}, Fault: fmt.Sprintf(f, a...)}, nil
	}

	var issue github.IssueSnapshot
	if err := call(ctx, queues.WorkflowsGitHub, github.ReadIssueName, time.Minute, github.ReadInput{Ref: issueRef}, &issue); err != nil {
		return fault("read issue: %v", err)
	}
	k := 1
	branch := ids.BuildBranch(in.Issue.N, k, "")
	name := strings.NewReplacer("/", "-").Replace(strings.TrimPrefix(info.WorkflowExecution.ID, "build/")) + "-author"
	var l runs.Launched
	if err := call(ctx, queues.WorkflowsRuns, runs.LaunchRunName, 5*time.Minute, runs.Request{
		Name: name, Profile: runs.ProfileBuild, Branch: branch, Prompt: brief(repo, issue, branch)}, &l); err != nil {
		return fault("launch: %v", err)
	}
	var rec runs.Record
	if err := callWith(ctx, queues.WorkflowsRuns, runs.AwaitRunName, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Hour, HeartbeatTimeout: 3 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 5}}, l, &rec); err != nil {
		return fault("await run: %v", err)
	}
	var out runs.Output
	if err := call(ctx, queues.WorkflowsChecks, runs.CheckRunOutputName, time.Minute,
		activities.CheckInput{Record: rec, Profile: runs.Profile{Name: runs.ProfileBuild}}, &out); err != nil {
		return fault("check run: %v", err)
	}
	if out.State != "met" {
		return fault("author run %s: %s", out.State, out.Evidence)
	}
	var pr github.PRRef
	if err := call(ctx, queues.WorkflowsGitHub, github.OpenPRName, time.Minute, github.OpenPRInput{
		Repo: repo, Branch: branch, Title: issue.Title, Body: fmt.Sprintf("Closes #%d\n\nOpened by %s.", in.Issue.N, info.WorkflowExecution.ID)}, &pr); err != nil {
		return fault("open PR: %v", err)
	}
	prID := ids.PR(in.Issue.Owner, in.Issue.Repo, pr.Number)
	if err := call(ctx, queues.WorkflowsStart, "SignalWithStart", 30*time.Second, signals.Target{
		WorkflowID: prID, WorkflowType: "PR", Signal: "github_event", SenderID: info.WorkflowExecution.ID, SenderSeq: 1,
		Payload: attachSignal{Delivery: "build-" + info.WorkflowExecution.ID, Kind: "pull_request", Action: "opened", Sender: "build",
			Fields: map[string]string{"number": fmt.Sprint(pr.Number), "build": info.WorkflowExecution.ID}}}, nil); err != nil {
		return fault("attach %s: %v", prID, err)
	}
	return contracts.BuildResult{Version: 1, Delivered: map[string]string{},
		Undelivered: []contracts.Undelivered{{Ref: pr.Ref, State: "attached", Reason: prID}}}, nil
}

func brief(repo string, issue github.IssueSnapshot, branch string) string {
	return fmt.Sprintf(`You work in the public repository %s, a throwaway design spike. Read docs/standards/README.md first if it exists.
Rules: add an SPDX header to every new source file; do not edit .github/, tools/, MODULE.bazel, .bazelrc, .bazelversion or mise.toml; keep the change small; never commit MODULE.bazel.lock or other build output; make every commit subject a Conventional Commit header of at most 64 characters, for example "feat(slug): add MakeN". Do not push, open or merge a pull request, and do not call any GitHub tool: commit on the branch you are on (%s); the service publishes it.

Do the work of this issue.

Title: %s

%s
`, repo, branch, issue.Title, issue.Body)
}

func callWith(ctx workflow.Context, queue, name string, o workflow.ActivityOptions, in, out any) error {
	o.TaskQueue = queue
	ctx = workflow.WithActivityOptions(ctx, o)
	return workflow.ExecuteActivity(ctx, name, in).Get(ctx, out)
}

func call(ctx workflow.Context, queue, name string, timeout time.Duration, in, out any) error {
	return callWith(ctx, queue, name, workflow.ActivityOptions{StartToCloseTimeout: timeout,
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3}}, in, out)
}

func Register(w worker.Registry, a *activities.Activities) {
	w.RegisterWorkflowWithOptions(Build, workflow.RegisterOptions{Name: "Build"})
	a.Register(w)
}
