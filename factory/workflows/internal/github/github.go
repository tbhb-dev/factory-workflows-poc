// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package github

import "context"

// Activity names, on the workflows-github queue.
const (
	ReadIssueName      = "ReadIssue"
	ReadPRName         = "ReadPR"
	ReadSubIssuesName  = "ReadSubIssues"
	ReadDepsName       = "ReadDependencies"
	ReadLinkedPRsName  = "ReadLinkedPRs"
	SetIssueStatusName = "SetIssueStatus"
	SetReadinessName   = "SetReadiness"
	CommentOnIssueName = "CommentOnIssue"
	CreateIssueName    = "CreateIssue"
	CreateSubIssueName = "CreateSubIssues"
	CloseIssueName     = "CloseIssue"
	ReopenIssueName    = "ReopenIssue"
	ClosePRName        = "ClosePR"
	RerunChecksName    = "RerunChecks"
)

type Snapshot struct {
	Ref     string
	ETag    string
	Version string
	Body    map[string]any
}

type Reader interface {
	ReadIssue(ctx context.Context, ref string) (Snapshot, error)
	ReadPR(ctx context.Context, ref string) (Snapshot, error)
}
