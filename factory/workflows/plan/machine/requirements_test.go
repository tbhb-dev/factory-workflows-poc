// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"slices"
	"strings"
	"testing"
)

// checks names each machine check by the requirement it covers and the check name in requirements.md. A name
// with a suffix covers part of that check.
type check struct {
	name string
	fn   func(*testing.T)
}

var checks = []check{
	{"PLAN-R1/duplicate_start_and_skeleton", duplicateStartAndSkeleton},
	{"PLAN-R5/shared_child_closure", sharedChildClosure},
	{"PLAN-R5/shared_child_closure_through_apply", sharedChildClosureThroughApply},
	{"PLAN-R5/close_reopen_close", closeReopenClose},
	{"PLAN-R6/spacing_blocker_and_empty_queue", spacingBlockerAndEmptyQueue},
	{"PLAN-R7/capacity_then_lost_reply", capacityThenLostReply},
	{"PLAN-R7/await_timeout_lookup", awaitTimeoutLookup},
	{"PLAN-R8/missing_invalid_and_late_89_and_90_min", ageNotice},
	{"PLAN-R12/stall_and_wrong_clear_wrong_clear", wrongClear},
	{"PLAN-R15/total_table_and_missed_edit_unlisted_pair", laterRowAndUnlistedPair},
	{"PLAN-R16/shared_descendant", sharedDescendant},
	{"PLAN-R16/shared_descendant_supply", sharedDescendantSupply},
	{"PLAN-R16/goal_reassigned", goalReassigned},
	{"PLAN-R16/goal_reassigned_mapping_hold", goalMappingHold},
	{"PLAN-R16/goal_reassigned_score", score},
}

// deferred gives the reason a requirement on a written row has no check here yet.
var deferred = map[string]string{
	"PLAN-R17": "T24 and T25 are written, but relation_refused needs T23, T31 and T37",
}

// TestRequirements runs every check under its requirement ID, and fails when a written row carries a
// requirement with neither a check nor a reason.
func TestRequirements(t *testing.T) {
	for _, c := range checks {
		t.Run(c.name, c.fn)
	}
	for _, r := range Table.Rows {
		if r.Guard == "later" {
			continue
		}
		for _, id := range r.Reqs {
			named := slices.ContainsFunc(checks, func(c check) bool { return strings.HasPrefix(c.name, id+"/") })
			if !named && deferred[id] == "" {
				t.Errorf("row %s carries %s with no named check and no reason", r.ID, id)
			}
		}
	}
}
