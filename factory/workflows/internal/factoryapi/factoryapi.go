// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package factoryapi

import (
	"context"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ownership"
)

type (
	Edges    struct{ Parents, Children, Blocks, BlockedBy []string }
	IssueRef struct {
		Owner, Repo string
		N           int
	}
	IssueRecord     struct{ Ref IssueRef }
	ApprovalRequest struct{ Kind, Digest string }
)

type API interface {
	ReadEdges(ctx context.Context, issue IssueRef) (Edges, error)
	WriteEdges(ctx context.Context, issue IssueRef, e Edges, changeID string) error
	ReadDependents(ctx context.Context, issue IssueRef) ([]IssueRef, error)
	ReadIssueRecord(ctx context.Context, issue IssueRef) (IssueRecord, bool, error)
	AllocateBuild(ctx context.Context, issue IssueRef, reason, trigger string) (int, error)
	RecordBuildResult(ctx context.Context, issue IssueRef, k int, r contracts.BuildResult) error
	ReadOwnership(ctx context.Context, key string) (ownership.Record, bool, error)
	RecordOwnership(ctx context.Context, r ownership.Record) (ownership.Record, error)
	TransferOwnership(ctx context.Context, key string, from ownership.Owner, version int, to ownership.Owner) (ownership.Record, error)
	RequestApproval(ctx context.Context, r ApprovalRequest) (string, error)
}
