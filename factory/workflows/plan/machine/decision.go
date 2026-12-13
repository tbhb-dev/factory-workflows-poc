// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"cmp"
	"slices"
)

// PlanDecision is one Plan's saved Decision state. State keeps them in Plan ID order.
type PlanDecision struct {
	Plan  string
	Saved Saved
}

// DecisionRead is one active Plan's Decision facts from a read: its scope digest, members, union, and whether any
// issue in the union is open.
type DecisionRead struct {
	Plan, Scope string
	Members     Members
	Union       []string
	Open        bool
}

// Decision ops: the request to file or withdraw a Decision, by key. Rule 4 puts them in each sync diff; sending
// them is T37's, which is not written yet.
const OpDecisionCreate, OpDecisionWithdraw = "decision_create", "decision_withdraw"

// decisions is rule 4's Decision part, on every read even when otherwise clean: run DecisionStep for each Plan in
// the read, keep the saved sets, and return the changes. A Plan missing from the read keeps its saved state.
func decisions(prev []PlanDecision, reads []DecisionRead) ([]PlanDecision, []Effect) {
	next := slices.Clone(prev)
	var effs []Effect
	for _, r := range reads {
		i := slices.IndexFunc(next, func(d PlanDecision) bool { return d.Plan == r.Plan })
		if i < 0 {
			next = append(next, PlanDecision{Plan: r.Plan})
			i = len(next) - 1
		}
		saved, withdraw, create := DecisionStep(next[i].Saved, r.Plan, r.Scope, r.Members, r.Union, r.Open)
		next[i].Saved = saved
		if withdraw != "" {
			effs = append(effs, Effect{Op: OpDecisionWithdraw, Arg: withdraw, Row: "R4"})
		}
		if create != "" {
			effs = append(effs, Effect{Op: OpDecisionCreate, Arg: create, Row: "R4"})
		}
	}
	slices.SortFunc(next, func(a, b PlanDecision) int { return cmp.Compare(a.Plan, b.Plan) })
	return next, effs
}
