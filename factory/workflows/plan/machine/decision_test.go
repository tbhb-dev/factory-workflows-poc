// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"strings"
	"testing"
)

// TestPlanR5SharedChildClosureThroughApply runs the shared-child reads through Apply's wakes. The saved sets
// persist in State between reads, so the closed move out of both trees withdraws both requests and the read
// after confirmation files replacements without the child.
func TestPlanR5SharedChildClosureThroughApply(t *testing.T) {
	c := sharedChild()
	reads := func() []DecisionRead {
		var out []DecisionRead
		for _, p := range c.r.Plans {
			m := Expand(c.r, p)
			u, open := Union(c.r, p, m)
			out = append(out, DecisionRead{Plan: p.ID, Scope: "s1", Members: m, Union: u, Open: open})
		}
		return out
	}
	keys := func(effs []Effect, op string) (out []string) {
		for _, f := range effs {
			if f.Op == op {
				out = append(out, f.Arg)
			}
		}
		return out
	}
	s := State{Tracker: "I1", Stage: Paused}
	w := wake(0)
	w.Active, w.Plans = false, reads()
	s, effs := run(t, s, w)
	if len(keys(effs, OpDecisionCreate)) != 2 || len(s.Decisions) != 2 {
		t.Fatalf("first read: %v %+v", effs, s.Decisions)
	}
	c.r.Issues["EA"] = Issue{ID: "EA", Type: "Epic", Closed: true}
	c.r.Issues["EB"] = Issue{ID: "EB", Type: "Epic", Closed: true}
	w.Plans = reads()
	if s, effs = run(t, s, w); len(keys(effs, OpDecisionWithdraw)) != 2 {
		t.Fatalf("closed move: %v", effs)
	}
	for i := range s.Decisions {
		s.Decisions[i].Saved = ConfirmWithdrawal(s.Decisions[i].Saved)
	}
	s, effs = run(t, s, w)
	created := keys(effs, OpDecisionCreate)
	if len(created) != 2 || strings.Contains(strings.Join(created, " "), "c") || len(keys(effs, OpDecisionWithdraw)) != 0 {
		t.Errorf("read after withdrawal: %v", effs)
	}
	if _, effs = run(t, s, w); len(effs) > 0 && (len(keys(effs, OpDecisionCreate)) > 0 || len(keys(effs, OpDecisionWithdraw)) > 0) {
		t.Errorf("a clean read changed a Decision: %v", effs)
	}
}
