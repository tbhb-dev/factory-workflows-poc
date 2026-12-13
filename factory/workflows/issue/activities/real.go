// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package activities

import (
	"context"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	ghclient "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github/client"
)

// RealNames are the issue's GitHub writes that Real always registers. SetIssueStatus is separate, because it
// needs the Work project's field IDs: StatusName is real only when Real.Status is set.
var RealNames = []string{github.SetReadinessName, github.CommentOnIssueName}

// Real is the issue's real GitHub writes, for the PoC repository the client is limited to. The worker main skips
// the stubs of the same names. CreateIssue, CreateSubIssues, CloseIssue and ReopenIssue are still stubs.
type Real struct {
	GH *ghclient.Client
	// Status is true when GH has the Work project's Status field IDs. Without them SetIssueStatus stays a stub.
	Status bool
}

// Names lists the activities Real registers.
func (r *Real) Names() []string {
	if r.Status {
		return append([]string{github.SetIssueStatusName}, RealNames...)
	}
	return RealNames
}

func (r *Real) SetIssueStatus(ctx context.Context, in github.StatusInput) error {
	return r.GH.SetIssueStatus(ctx, in)
}

func (r *Real) SetReadiness(ctx context.Context, in github.ReadinessInput) error {
	return r.GH.SetReadiness(ctx, in)
}

// CommentOnIssue returns the comment ID. Vale and gitleaks (textwrite) are not wired yet.
func (r *Real) CommentOnIssue(ctx context.Context, in github.CommentInput) (int64, error) {
	return r.GH.CommentOnIssue(ctx, in)
}

func (r *Real) Register(w worker.Registry) {
	if r.Status {
		w.RegisterActivityWithOptions(r.SetIssueStatus, activity.RegisterOptions{Name: github.SetIssueStatusName})
	}
	w.RegisterActivityWithOptions(r.SetReadiness, activity.RegisterOptions{Name: github.SetReadinessName})
	w.RegisterActivityWithOptions(r.CommentOnIssue, activity.RegisterOptions{Name: github.CommentOnIssueName})
}
