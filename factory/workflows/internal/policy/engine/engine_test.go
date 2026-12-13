// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package engine_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy/engine"
	policydata "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/policy"
)

func load(t *testing.T) *engine.Engine {
	t.Helper()
	e, err := engine.New() // strict-checks all 35 policies
	if err != nil {
		t.Fatal(err)
	}
	return e
}

var (
	wf    = func(n string) policy.Ref { return policy.Ref{Type: "Workflow", ID: n} }
	pr    = policy.Ref{Type: "PR", ID: "o/r#1"}
	botPR = map[policy.Ref]map[string]any{pr: {"author": "tbhb-dev-renovate[bot]", "author_kind": "bot", "maker_family": "unknown"}}
)

func prFacts() policy.PRFacts {
	return policy.PRFacts{Head: "abc", CI: "green", Labels: []string{}, PathClasses: []string{}}
}

// caseFile is one row of policy/cases.json.
type caseFile struct {
	Name      string         `json:"name"`
	Principal policy.Ref     `json:"principal"`
	Action    policy.Action  `json:"action"`
	Resource  policy.Ref     `json:"resource"`
	Attrs     []attrRow      `json:"attrs"`
	Approvers []string       `json:"approvers"`
	Changed   []string       `json:"changed"`
	Context   map[string]any `json:"context"`
	Want      policy.Outcome `json:"want"`
	Tier      *int           `json:"tier"`
	Reason    string         `json:"reason"`
}
type attrRow struct {
	Ref   policy.Ref     `json:"ref"`
	Attrs map[string]any `json:"attrs"`
}

func TestCaseTable(t *testing.T) {
	e := load(t)
	b, err := policydata.FS.ReadFile("cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []caseFile
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			attrs := map[policy.Ref]map[string]any{}
			for _, a := range c.Attrs {
				attrs[a.Ref] = a.Attrs
			}
			d, err := e.Decide(context.Background(), policy.Request{Principal: c.Principal, Action: c.Action, Resource: c.Resource,
				Attrs: attrs, Approvers: c.Approvers, Changed: c.Changed, Context: c.Context})
			if err != nil {
				t.Fatal(err)
			}
			if d.Outcome != c.Want {
				t.Fatalf("outcome = %s, want %s (%+v)", d.Outcome, c.Want, d)
			}
			if c.Tier != nil && d.ReviewTier != *c.Tier {
				t.Errorf("tier = %d, want %d", d.ReviewTier, *c.Tier)
			}
			if c.Reason != "" && !slices.ContainsFunc(d.Reasons, func(r policy.Reason) bool { return r.ID == c.Reason }) {
				t.Errorf("reasons = %+v, want %s", d.Reasons, c.Reason)
			}
		})
	}
}

// TestContexts checks a sample of each context struct against the schema, as a request.
func TestContexts(t *testing.T) {
	e := load(t)
	person := policy.Ref{Type: "Person", ID: "ann"}
	run := policy.Ref{Type: "Run", ID: "r1"}
	issue := policy.Ref{Type: "Issue", ID: "o/r#2"}
	pool := policy.Ref{Type: "PlanPool", ID: "I_kwDOpool"}
	runAttrs := map[policy.Ref]map[string]any{run: {"purpose": "refinement", "family": "x"}, issue: {"type": "Feature"}, pr: {"author": "a", "author_kind": "agent", "maker_family": "x"}}
	str := "agent"
	no := false
	for _, c := range []struct {
		action  policy.Action
		p, r    policy.Ref
		context any
	}{
		{policy.AdmitIssue, wf("issue"), issue, policy.AdmitIssueContext{}},
		{policy.AdmitPR, wf("pr"), pr, policy.AdmitPRContext{PR: prFacts()}},
		{policy.SetReady, person, issue, policy.SetReadyContext{}},
		{policy.CreateIssues, run, issue, policy.CreateIssuesContext{FiledAs: "defect"}},
		{policy.StartBuild, wf("issue"), issue, policy.StartBuildContext{BuildReason: "first"}},
		{policy.StartBuild, wf("issue"), issue, policy.StartBuildContext{BuildReason: "attach", PRAuthorKind: &str, PROptedOut: &no}},
		{policy.CloseIssue, wf("issue"), issue, policy.CloseIssueContext{}},
		{policy.ApplyOutcome, run, issue, policy.ApplyOutcomeContext{}},
		{policy.SplitPR, run, pr, policy.SplitPRContext{}},
		{policy.OverrideSizeLimit, run, pr, policy.OverrideSizeLimitContext{}},
		{policy.ReviewPR, wf("pr"), pr, policy.ReviewPRContext{PR: prFacts()}},
		{policy.FixPR, wf("pr"), pr, policy.FixPRContext{PR: prFacts()}},
		{policy.CarryApproval, wf("pr"), pr, policy.CarryApprovalContext{PR: prFacts()}},
		{policy.MergePR, wf("pr"), pr, policy.MergePRContext{PR: prFacts()}},
		{policy.ClosePR, person, pr, policy.EmptyContext{}},
		{policy.StartPreview, wf("pr"), pr, policy.StartPreviewContext{}},
		{policy.HoldWork, person, pr, policy.EmptyContext{}},
		{policy.ReleaseHold, person, issue, policy.ReleaseHoldContext{}},
		{policy.HandBack, person, pr, policy.HandBackContext{}},
		{policy.HandleFault, wf("pr"), pr, policy.HandleFaultContext{}},
		{policy.ApplyChange, wf("issue"), issue, policy.ApplyChangeContext{Hosts: []string{}}},
		{policy.AdmitPlan, wf("plan"), pool, policy.AdmitPlanContext{}},
		{policy.LaunchPlan, wf("plan"), pool, policy.LaunchPlanContext{}},
		{policy.ReleaseHold, wf("incident"), pool, policy.ReleaseHoldContext{}},
	} {
		if err := e.Validate(policy.Request{Principal: c.p, Action: c.action, Resource: c.r, Attrs: runAttrs, Context: c.context}); err != nil {
			t.Errorf("%s %T: %v", c.action, c.context, err)
		}
	}
}

// TestMisspelledPolicyFailsStart: a policy with a misspelled context attribute stops the worker.
func TestMisspelledPolicyFailsStart(t *testing.T) {
	fsys := policydataWith(t, `@id("bad") permit (principal, action == Factory::Action::"HoldWork", resource) when { context.apprvals.contains("x") };`)
	if _, err := engine.NewFromFS(fsys); err == nil {
		t.Fatal("want an error")
	}
}
