// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"errors"
	"slices"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/machine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
)

func decide(g string, o policy.Outcome) map[string]policy.Decision {
	return map[string]policy.Decision{g: {Outcome: o}}
}

func has(effs []Effect, op, arg string) bool {
	return slices.ContainsFunc(effs, func(e Effect) bool { return e.Op == op && (arg == "" || e.Arg == arg) })
}

// TestRows has one case per row written, named by the row's first line ID and its row ID.
func TestRows(t *testing.T) {
	skip := Snapshot{Labels: []string{SkipLabel}}
	cases := []struct {
		name  string
		s     State
		e     Event
		stage Stage
		ops   [][2]string // op, arg that must appear
		none  []string    // ops that must not appear
	}{
		{"PR-R100/T1", State{Stage: Start}, Event{Kind: KStart, Answers: decide("AdmitPR", policy.Allow)}, Ready,
			[][2]string{{OpRecordOwnership, "workflow"}}, nil},
		{"PR-R100/T1_record_workflow", State{Stage: Start}, Event{Kind: KStart, Record: "workflow"}, Ready, nil, []string{OpRecordOwnership}},
		{"PR-R100/T1_skeleton", State{Stage: Start}, Event{Kind: KStart, Skeleton: true, Snapshot: skip}, Ready, nil, []string{OpRecordOwnership}},
		{"PR-R102/T2_deny", State{Stage: Start}, Event{Kind: KStart, Answers: decide("AdmitPR", policy.Deny)}, NotOwned,
			[][2]string{{OpRecordOwnership, "loop"}, {OpEnd, ""}}, nil},
		{"PR-R102/T2_label", State{Stage: Start}, Event{Kind: KStart, Record: "workflow", Snapshot: skip}, NotOwned,
			[][2]string{{OpTransferOwnership, "loop"}}, nil},
		{"PR-R102/T2_record_loop", State{Stage: Start}, Event{Kind: KStart, Record: "loop"}, NotOwned, nil, []string{OpRecordOwnership, OpTransferOwnership}},
		{"PR-R114/T21", State{Stage: Merge}, Event{Kind: KGitHubEvent, Action: "closed", Snapshot: Snapshot{Merged: true, Closed: true}}, Merged,
			[][2]string{{OpSignalMain, ""}, {OpEnd, ""}}, []string{OpReportEnd}},
		{"PR-R114/T21_owner", State{Stage: Ready, Owner: "build/o/r/1/1"}, Event{Kind: KGitHubEvent, Action: "dequeued", Snapshot: Snapshot{Merged: true}}, Merged,
			[][2]string{{OpReportEnd, "merged"}}, nil},
		{"PR-R114/T32", State{Stage: Ready}, Event{Kind: KGitHubEvent, Action: "closed", Snapshot: Snapshot{Closed: true}}, Closed,
			[][2]string{{OpEnd, ""}}, []string{OpSignalMain}},
		{"PR-R131/T54", State{Stage: Ready}, Event{Kind: KGitHubEvent, Action: "labeled", Label: SkipLabel, Answers: decide("HandBack", policy.Allow)}, HandedBack,
			[][2]string{{OpTransferOwnership, "loop"}, {OpEnd, ""}}, nil},
		{"PR-R142/T57", State{Stage: Ready, Owner: "build/o/r/1/1"}, Event{Kind: KGitHubEvent, Action: "labeled", Label: SkipLabel}, Ready,
			[][2]string{{OpComment, ""}}, []string{OpEnd, OpTransferOwnership}},
		{"PR-R126/T45", State{Stage: Ready}, Event{Kind: KGitHubEvent, Action: "submitted"}, Ready, [][2]string{{OpRecord, "github_event"}}, nil},
		{"PR-R126/T45_label_denied", State{Stage: Ready}, Event{Kind: KGitHubEvent, Action: "labeled", Label: SkipLabel, Answers: decide("HandBack", policy.Deny)}, Ready,
			[][2]string{{OpRecord, "github_event"}}, []string{OpTransferOwnership}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, effs, err := Apply(c.s, c.e)
			if err != nil {
				t.Fatal(err)
			}
			if s.Stage != c.stage {
				t.Errorf("stage = %s, want %s", s.Stage, c.stage)
			}
			for _, o := range c.ops {
				if !has(effs, o[0], o[1]) {
					t.Errorf("missing effect %v in %v", o, effs)
				}
			}
			for _, o := range c.none {
				if has(effs, o, "") {
					t.Errorf("unexpected effect %s", o)
				}
			}
		})
	}
}

func TestNoRowAndStale(t *testing.T) {
	if _, _, err := Apply(State{Stage: Ready}, Event{Kind: KGitHubEvent, Action: "synchronize"}); !errors.Is(err, machine.ErrNoRow) {
		t.Errorf("synchronize: err = %v, want ErrNoRow", err)
	}
	if _, _, err := Apply(State{Stage: Start}, Event{Kind: "attach"}); !errors.Is(err, machine.ErrNoRow) {
		t.Errorf("attach: err = %v, want ErrNoRow", err)
	}
	s := State{Stage: Ready, Updated: "2026-01-02"}
	ns, effs, err := Apply(s, Event{Kind: KGitHubEvent, Action: "closed", Snapshot: Snapshot{Merged: true, UpdatedAt: "2026-01-01"}})
	if err != nil || ns.Stage != Ready || has(effs, OpEnd, "") {
		t.Errorf("stale snapshot should only record: %v %v %v", ns.Stage, effs, err)
	}
}
