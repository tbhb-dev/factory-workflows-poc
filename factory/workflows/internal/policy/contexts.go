// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package policy

// One context struct per action in the schema. Decide sets approvals, so a workflow leaves it out, and sets
// PRFacts.PathClasses from Request.Changed.

type Canary struct {
	Bucket   int64 `json:"bucket"`
	Share    int64 `json:"share"`
	BotShare int64 `json:"bot_share"`
}

type PRFacts struct {
	Head        string   `json:"head"`
	CI          string   `json:"ci"`
	Draft       bool     `json:"draft"`
	HasOwner    bool     `json:"has_owner"`
	Labels      []string `json:"labels"`
	PathClasses []string `json:"path_classes"`
}

type AdmitIssueContext struct {
	Canary       Canary `json:"canary"`
	WorkDesigned bool   `json:"work_designed"`
}
type AdmitPRContext struct {
	Canary Canary  `json:"canary"`
	PR     PRFacts `json:"pr"`
}
type SetReadyContext struct {
	ReadyGateOK         bool `json:"ready_gate_ok"`
	IndependentReviewOK bool `json:"independent_review_ok"`
}
type CreateIssuesContext struct {
	FiledAs string `json:"filed_as"`
	Count   int64  `json:"count"`
}
type StartBuildContext struct {
	BuildReason  string  `json:"build_reason"`
	ReadyGateOK  bool    `json:"ready_gate_ok"`
	PRAuthorKind *string `json:"pr_author_kind,omitempty"`
	PROptedOut   *bool   `json:"pr_opted_out,omitempty"`
}
type CloseIssueContext struct {
	CloseReason       string `json:"close_reason"`
	ClosureResult     string `json:"closure_result"`
	AssessmentCurrent bool   `json:"assessment_current"`
}
type ApplyOutcomeContext struct {
	Outcome string `json:"outcome"`
}
type SplitPRContext struct {
	Parts int64 `json:"parts"`
}
type OverrideSizeLimitContext struct {
	Head string `json:"head"`
}
type ReviewPRContext struct {
	PR PRFacts `json:"pr"`
}
type FixPRContext struct {
	PR        PRFacts `json:"pr"`
	FixReason string  `json:"fix_reason"`
}
type CarryApprovalContext struct {
	PR             PRFacts `json:"pr"`
	JudgedHead     string  `json:"judged_head"`
	PatchUnchanged bool    `json:"patch_unchanged"`
	BaseMergeClean bool    `json:"base_merge_clean"`
}
type MergePRContext struct {
	PR             PRFacts `json:"pr"`
	Verdict        string  `json:"verdict"`
	JudgedHead     string  `json:"judged_head"`
	ApprovedAtHead bool    `json:"approved_at_head"`
	ReviewTierUsed int64   `json:"review_tier_used"`
	PolicyChange   string  `json:"policy_change"`
}
type StartPreviewContext struct {
	Component       string `json:"component"`
	PreviewDeclared bool   `json:"preview_declared"`
	SlotsUsed       int64  `json:"slots_used"`
	SlotCap         int64  `json:"slot_cap"`
}
type ReleaseHoldContext struct {
	Hold string `json:"hold"`
}
type HandBackContext struct {
	Trigger string `json:"trigger"`
}
type HandleFaultContext struct {
	FaultClass string `json:"fault_class"`
	HasOwner   bool   `json:"has_owner"`
}
type ApplyChangeContext struct {
	Class      string   `json:"class"`
	Hosts      []string `json:"hosts"`
	Method     string   `json:"method"`
	Merged     bool     `json:"merged"`
	PlanDigest string   `json:"plan_digest"`
}

type AdmitPlanContext struct {
	Canary Canary `json:"canary"`
}
type LaunchPlanContext struct {
	Brief   string `json:"brief"`
	Profile string `json:"profile"`
}

// EmptyContext is the context of ClosePR and HoldWork, which carry only approvals.
type EmptyContext struct{}

// Action names in the vocabulary.
const (
	AdmitIssue        Action = "AdmitIssue"
	AdmitPR           Action = "AdmitPR"
	SetReady          Action = "SetReady"
	CreateIssues      Action = "CreateIssues"
	StartBuild        Action = "StartBuild"
	CloseIssue        Action = "CloseIssue"
	ApplyOutcome      Action = "ApplyOutcome"
	SplitPR           Action = "SplitPR"
	OverrideSizeLimit Action = "OverrideSizeLimit"
	ReviewPR          Action = "ReviewPR"
	FixPR             Action = "FixPR"
	CarryApproval     Action = "CarryApproval"
	MergePR           Action = "MergePR"
	ClosePR           Action = "ClosePR"
	StartPreview      Action = "StartPreview"
	HoldWork          Action = "HoldWork"
	ReleaseHold       Action = "ReleaseHold"
	HandBack          Action = "HandBack"
	HandleFault       Action = "HandleFault"
	ApplyChange       Action = "ApplyChange"
	AdmitPlan         Action = "AdmitPlan"
	LaunchPlan        Action = "LaunchPlan"
)
