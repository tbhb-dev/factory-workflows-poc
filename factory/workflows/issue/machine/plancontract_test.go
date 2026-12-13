// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import "testing"

func TestPlanContractReceivePlanChange(t *testing.T) {
	r := PlanRequest{Key: "k1", Sender: "plan/I_1"}
	orig := PlanReceipt{Key: "k1", Result: "applied", Revision: "r1"}
	for _, c := range []struct {
		name           string
		target         PlanTarget
		stored         PlanRecord
		reply          PlanReceipt
		store, execute bool
	}{
		{"stored_result_on_closed_target", PlanTarget{Closed: true}, PlanRecord{Found: true, Receipt: orig}, orig, false, false},
		{"stored_result_on_loop_target", PlanTarget{LoopOwned: true}, PlanRecord{Found: true, Receipt: orig}, orig, false, false},
		{"closed_refusal", PlanTarget{Closed: true}, PlanRecord{}, PlanReceipt{Key: "k1", Result: "refused", Reason: "closed"}, true, false},
		{"not_owned_refusal", PlanTarget{LoopOwned: true}, PlanRecord{}, PlanReceipt{Key: "k1", Result: "refused", Reason: "not_owned"}, true, false},
		{"open_target_executes", PlanTarget{}, PlanRecord{}, PlanReceipt{}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			reply, store, execute := ReceivePlanChange(r, c.target, c.stored)
			if reply != c.reply || store != c.store || execute != c.execute {
				t.Errorf("got %+v %v %v", reply, store, execute)
			}
		})
	}
}
