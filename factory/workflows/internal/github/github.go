// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package github

import (
	"context"
	"errors"
)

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
	OpenPRName         = "OpenPR"
	PostReviewName     = "PostReview"
	EnqueuePRName      = "EnqueuePR"
)

// OpenPRInput is the input of OpenPR: the repository "owner/repo", the pushed branch, and the text.
type OpenPRInput struct{ Repo, Branch, Title, Body string }

// PRRef is what OpenPR returns.
type PRRef struct {
	Ref    string // "owner/repo#n"
	Number int
	Head   string
}

// StatusInput is the input of SetIssueStatus: the issue "owner/repo#n" and the Status to give it, in_progress or
// in_review. An empty Status clears it.
type StatusInput struct{ Ref, Status string }

// ReadinessInput is the input of SetReadiness: the issue and the value, "Ready" or "" to clear it. The PoC keeps
// Readiness as the `ready` label, which is what the dispatcher reads (see factory/dispatcher/fields.go).
type ReadinessInput struct{ Ref, Value string }

// CommentInput is the input of CommentOnIssue. Key is the idempotency key (issue, row ID, sequence): a retry
// with the same key posts nothing a second time.
type CommentInput struct{ Ref, Text, Key string }

// ReviewInput is the input of PostReview: the verdict (GO or BLOCK) at the head the reviewer judged.
type ReviewInput struct{ Ref, Head, Verdict, Note string }

// EnqueueInput is the input of EnqueuePR. A moved head is a refusal that no retry fixes.
type EnqueueInput struct{ Ref, Head string }

// ErrHeadMoved is the refusal when the PR's head differs from the judged one. No retry fixes it, so the activity
// that wraps the client turns it into a non-retryable application error of type HeadMoved.
var ErrHeadMoved = errors.New("github: the head moved")

const HeadMoved = "head_moved"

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
	Title, Body  string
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
	HeadRef    string // the head branch
	Base       string
	Draft      bool
	Merged     bool
	Closed     bool
	LabelBy    string // the login that added skip_workflow
	UpdatedAt  string
	Changed    []string // changed files, for the path classifier
	Reviews    []Review
}

// Review is one review on a PR: who, its state (APPROVED, CHANGES_REQUESTED, COMMENTED, ...) and the head it judged.
type Review struct{ Author, State, Head string }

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
