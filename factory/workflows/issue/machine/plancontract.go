// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

// The planner's issue contract (plan/events.md), the rows frozen in the plan design's core part C3.
//
// TODO(part-issue-contract-gaps.md): astra F4, number these rows in the issue machine with ISSUE-R lines.
// TODO(part-issue-contract-gaps.md): neon B5.1, closing the pool Initiative as completed after the planner ends.
// TODO(part-issue-contract-gaps.md): neon B5.2, the Plan and pool Initiative Backlog guard also skips T7 and T56,
// and T39 on a type change into Plan. The guard row itself (test plan_guard_skips_refinement_and_t69) waits here.
// TODO(part-issue-contract-gaps.md): neon B5.3, request_plan_change under issue holds, and the acceptance row.
// TODO(part-issue-contract-gaps.md): neon F11.1, T4 (CheckBody) skips a Plan and the pool Initiative.
// TODO(part-issue-contract-gaps.md): astra F3, the "Who starts what" row for the planner.
// TODO(part-issue-contract-gaps.md): astra F5, the T62 rollup and "Status unchanged" for the pool Initiative.

// PlanRequest is request_plan_change's payload. Sender is the planner's stable workflow ID.
type PlanRequest struct {
	Key, Sender, Operation string
}

// PlanReceipt is plan_receipt's payload: the request key and its result, a revision or a refusal reason.
type PlanReceipt struct {
	Key, Result, Reason, Revision string // Result is applied or refused
}

// PlanRecord is the stored result for a key in the factory API, as ReadPlanRecord returns it.
type PlanRecord struct {
	Found   bool
	Receipt PlanReceipt
}

// PlanTarget is the receiver's fresh read of its own issue.
type PlanTarget struct{ Closed, LoopOwned bool }

// ReceivePlanChange decides a request_plan_change before any issue write. A stored result for the key comes
// first and returns the original receipt with no write, even on a closed or loop-owned target. Otherwise a closed
// or loop-owned target stores a refusal (closed or not_owned) by key. The workflow replies before it exits either
// way. execute is true only for an open, workflow-owned target with nothing stored.
func ReceivePlanChange(r PlanRequest, t PlanTarget, stored PlanRecord) (reply PlanReceipt, store, execute bool) {
	switch {
	case stored.Found:
		return stored.Receipt, false, false
	case t.Closed:
		return PlanReceipt{Key: r.Key, Result: "refused", Reason: "closed"}, true, false
	case t.LoopOwned:
		return PlanReceipt{Key: r.Key, Result: "refused", Reason: "not_owned"}, true, false
	}
	return PlanReceipt{}, false, true
}
