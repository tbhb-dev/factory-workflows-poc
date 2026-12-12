// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"errors"
	"slices"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/machine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
)

var allow = map[string]policy.Decision{"SetReady": {Outcome: policy.Allow}, "StartBuild": {Outcome: policy.Allow}}

const child = "build/o/r/5/1"

func st(stage Stage) State {
	return State{Issue: contracts.Ref{Owner: "o", Repo: "r", N: 5}, Stage: stage}
}

func hasOp(effs []Effect, op, row string) bool {
	return slices.ContainsFunc(effs, func(e Effect) bool { return e.Op == op && (row == "" || e.Row == row) })
}

// TestRows has one case per row written, named by the row's first line ID and its row ID.
func TestRows(t *testing.T) {
	ready := Event{Kind: KGitHubEvent, Readiness: "Ready", Delivery: "d1", Answers: allow, Snapshot: Snapshot{State: "open", Readiness: "Ready"}}
	ready.Gate.Pass = true
	startReady := Event{Kind: KStart, Trigger: &ready, Delivery: "d1", Answers: allow, Snapshot: ready.Snapshot, Gate: ready.Gate}
	denied := func(e Event) Event {
		e.Answers = map[string]policy.Decision{"SetReady": {Outcome: policy.Deny}}
		return e
	}
	cases := map[string]struct {
		s       State
		e       Event
		stage   Stage
		op      string
		checkFn func(*testing.T, State)
	}{
		"T0": {st(Start), Event{Kind: KStart, Snapshot: Snapshot{State: "open"}}, Backlog, OpReadEdges, nil},
		"T1": {st(Start), Event{Kind: KStart, Snapshot: Snapshot{State: "closed"}}, Closed, OpEnd, nil},
		"T2": {st(Start), startReady, Work, OpStartChild, func(t *testing.T, s State) {
			if s.ReadyBy != "d1" || s.Child != child || s.Build != 1 {
				t.Errorf("state = %+v", s)
			}
		}},
		"T3":  {st(Start), denied(startReady), Refinement, OpRecord, nil},
		"T6":  {st(Backlog), ready, Work, OpStartChild, nil},
		"T7":  {st(Refinement), denied(ready), Refinement, OpRecord, nil},
		"T17": {st(Work), Event{Kind: KEnterWork, Answers: allow}, Work, OpAllocateBuild, nil},
		"T18": {State{Issue: st(Work).Issue, Stage: Work, Child: child}, Event{Kind: KChildEnded, ChildID: child}, Closure, OpRunClosureChecks, func(t *testing.T, s State) {
			if s.Child != "" || len(s.Results) != 1 {
				t.Errorf("state = %+v", s)
			}
		}},
		"T35": {State{Issue: st(Work).Issue, Stage: Closure}, Event{Kind: KGitHubEvent, Action: "closed"}, Closed, OpEnd, nil},
		"T45": {st(Work), Event{Kind: KGitHubEvent, Readiness: "Ready"}, Work, OpRecord, nil},
	}
	for _, r := range Table.Rows {
		if r.Guard == "later" {
			continue
		}
		c, ok := cases[r.ID]
		if !ok {
			t.Errorf("row %s has no case", r.ID)
			continue
		}
		t.Run(r.Reqs[0]+"_"+r.ID, func(t *testing.T) {
			s, effs, err := Apply(c.s, c.e)
			if err != nil || s.Stage != c.stage || !hasOp(effs, c.op, "") {
				t.Fatalf("stage %q effects %v err %v", s.Stage, effs, err)
			}
			if c.checkFn != nil {
				c.checkFn(t, s)
			}
		})
	}
}

func TestLaterRowRecordsOnly(t *testing.T) {
	s, effs, err := Apply(st(Work), Event{Kind: KGitHubEvent, Action: "edited"})
	if err != nil || s.Stage != Work || len(effs) != 1 || effs[0].Op != OpRecord {
		t.Fatalf("%v %v %v", s, effs, err)
	}
}

func TestErrNoRow(t *testing.T) {
	if _, _, err := Apply(st(Work), Event{Kind: "bogus"}); !errors.Is(err, machine.ErrNoRow) {
		t.Fatalf("err = %v", err)
	}
}

func TestStaleChildIgnored(t *testing.T) {
	s := State{Issue: st(Work).Issue, Stage: Work, Child: child}
	ns, effs, err := Apply(s, Event{Kind: KChildEnded, ChildID: "build/o/r/5/0"})
	if err != nil || ns.Stage != Work || effs[0].Row != "T45" {
		t.Fatalf("%v %v %v", ns, effs, err)
	}
}
