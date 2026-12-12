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

// ReadInput is the input of ReadIssue and ReadPR: the reference "owner/repo#n".
type ReadInput struct{ Ref string }

// IssueSnapshot is what ReadIssue returns. Readiness is a project field that REST doesn't carry, so the PoC
// leaves it empty.
type IssueSnapshot struct {
	Ref          string
	ETag         string
	State        string // open or closed
	StateReason  string
	Type         string
	Readiness    string
	BodyRevision string // the first 12 hex digits of the body's SHA-256
	UpdatedAt    string
}

// PRSnapshot is what ReadPR returns. The first fields keep the names and meaning of the PR workflow's stub
// snapshot. CI, review decision and the size result are left for later: the PoC reads only what the gates need.
type PRSnapshot struct {
	Ref        string
	ETag       string
	Author     string
	AuthorKind string // agent, person or bot
	Labels     []string
	Head       string
	Base       string
	Draft      bool
	Merged     bool
	Closed     bool
	LabelBy    string // the login that added skip_workflow
	UpdatedAt  string
	Changed    []string // changed files, for the path classifier
}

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
