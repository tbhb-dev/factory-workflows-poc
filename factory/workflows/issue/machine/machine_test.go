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
	ready := Event{Kind: KGitHubEvent, Readiness: "Ready", Delivery: "d1", Answers: allow, Snapshot: Snapshot{State: "open", Readiness: "Ready", Todo: true}}
	ready.Gate.Pass = true
	startReady := Event{Kind: KStart, Trigger: &ready, Delivery: "d1", Answers: allow, Snapshot: ready.Snapshot, Gate: ready.Gate}
	denied := func(e Event) Event {
		e.Answers = map[string]policy.Decision{"SetReady": {Outcome: policy.Deny}}
		return e
	}
	todoMark := Event{Kind: KGitHubEvent, Action: "status_changed", Snapshot: Snapshot{State: "open", Todo: true}}
	bodyFails := func(e Event) Event {
		e.BodyFail = true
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
		"T4": {st(Backlog), Event{Kind: KGitHubEvent, Action: "edited"}, Backlog, OpCheckBody, nil},
		"T5": {st(Backlog), todoMark, Refinement, OpCheckBody, nil},
		"T56": {st(Backlog), bodyFails(denied(ready)), Backlog, OpRecord, func(t *testing.T, s State) {
			if s.Child != "" {
				t.Errorf("state = %+v", s)
			}
		}},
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
		"T19": {State{Issue: st(Work).Issue, Stage: Work, Child: child}, Event{Kind: KChildEnded, ChildID: child, Fault: "boom"}, Work, OpRecordBuildResult, func(t *testing.T, s State) {
			if s.Child != "" || !slices.Contains(s.Holds, Incident) || s.Fault != "boom" || s.Resume != Work || len(s.Results) != 1 {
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

// effectRows lists the row IDs an Apply recorded or acted with.
func effectRows(effs []Effect) []string {
	var ids []string
	for _, e := range effs {
		if !slices.Contains(ids, e.Row) {
			ids = append(ids, e.Row)
		}
	}
	return ids
}

func ready(todo bool) Event {
	e := Event{Kind: KGitHubEvent, Action: "edited", Readiness: "Ready", Delivery: "d1", Answers: allow,
		Snapshot: Snapshot{State: "open", Readiness: "Ready", Todo: todo}}
	e.Gate.Pass = true
	return e
}

// TestParkedReady (parked_ready): Ready without Todo stays parked, at start and in backlog.
func TestParkedReady(t *testing.T) {
	e := ready(false)
	start := Event{Kind: KStart, Trigger: &e, Delivery: "d1", Answers: allow, Snapshot: e.Snapshot, Gate: e.Gate}
	s, effs, err := Apply(st(Start), start) // T0, then T4
	if err != nil || s.Stage != Backlog || s.Child != "" || hasOp(effs, OpStartChild, "") || !slices.Equal(effectRows(effs), []string{"T0", "T4"}) {
		t.Fatalf("start: %+v %v %v", s, effs, err)
	}
	s, effs, err = Apply(st(Backlog), e) // T45: Ready in backlog without Todo
	if err != nil || s.Stage != Backlog || len(effs) != 1 || effs[0].Row != "T45" {
		t.Fatalf("backlog: %+v %v %v", s, effs, err)
	}
}

// TestTodoAtStart (todo_at_start): a start with Todo takes T0 and then T5, T2 or T3, by what the issue reads.
func TestTodoAtStart(t *testing.T) {
	open := func(readiness string) Snapshot { return Snapshot{State: "open", Readiness: readiness, Todo: true} }
	s, effs, err := Apply(st(Start), Event{Kind: KStart, Snapshot: open("")}) // Todo, not Ready: T0 then T5
	if err != nil || s.Stage != Refinement || !slices.Equal(effectRows(effs), []string{"T0", "T5"}) {
		t.Fatalf("T0 then T5: %+v %v %v", s, effs, err)
	}
	s, effs, err = Apply(st(Start), Event{Kind: KStart, Snapshot: open(""), BodyFail: true}) // T0 then T4
	if err != nil || s.Stage != Backlog || !slices.Equal(effectRows(effs), []string{"T0", "T4"}) {
		t.Fatalf("T0 then T4: %+v %v %v", s, effs, err)
	}
	e := ready(true)
	e.Kind, e.Trigger = KStart, nil // a start by something other than the Ready event: T3
	s, effs, err = Apply(st(Start), e)
	if err != nil || s.Stage != Refinement || hasOp(effs, OpStartChild, "") || effectRows(effs)[0] != "T3" {
		t.Fatalf("T3: %+v %v %v", s, effs, err)
	}
	e = bodyFail(ready(true)) // T3 with a failing body is T56
	e.Kind = KStart
	s, effs, err = Apply(st(Start), e)
	if err != nil || s.Stage != Backlog || effs[0].Row != "T3" {
		t.Fatalf("T3 as T56: %+v %v %v", s, effs, err)
	}
	if s.Child != "" {
		t.Errorf("a start without Todo's Ready event must not start a build: %+v", s)
	}
}

func deny(e Event) Event {
	e.Answers = map[string]policy.Decision{"SetReady": {Outcome: policy.Deny}}
	return e
}

func bodyFail(e Event) Event { e.BodyFail = true; return e }

// TestTodoAfterEdit (todo_after_edit): in backlog, Todo plus a passing body goes to refinement on an edit, a
// comment, a type change or the Todo mark itself. No Todo, a hold, or a failing body stays put (T4).
func TestTodoAfterEdit(t *testing.T) {
	for _, action := range []string{"edited", "typed", "untyped", "created", "status_changed"} {
		for name, c := range map[string]struct {
			todo, fail bool
			holds      []Hold
			stage      Stage
			row        string
		}{
			"todo":         {true, false, nil, Refinement, "T5"},
			"no todo":      {false, false, nil, Backlog, "T4"},
			"hold":         {true, false, []Hold{NeedsInfo}, Backlog, "T4"},
			"body fails":   {true, true, nil, Backlog, "T4"},
			"todo is gone": {false, true, nil, Backlog, "T4"},
		} {
			if action == "status_changed" && !c.todo {
				continue // a Status change that reaches the workflow is a move to Todo
			}
			s0 := st(Backlog)
			s0.Holds = c.holds
			s, effs, err := Apply(s0, Event{Kind: KGitHubEvent, Action: action, BodyFail: c.fail, Snapshot: Snapshot{State: "open", Todo: c.todo}})
			if err != nil || s.Stage != c.stage || effs[len(effs)-1].Row != c.row {
				t.Errorf("%s/%s: %+v %v %v", action, name, s, effs, err)
			}
		}
	}
}

// TestBacklogReadinessBeforeTodoCheck (rule 19): a new Todo request on an issue that already reads Ready takes
// T7 or T56, never T4, T5 or T6, and never starts a build.
func TestBacklogReadinessBeforeTodoCheck(t *testing.T) {
	mark := Event{Kind: KGitHubEvent, Action: "status_changed", Snapshot: Snapshot{State: "open", Readiness: "Ready", Todo: true}, Answers: allow}
	s, effs, err := Apply(st(Backlog), mark)
	if err != nil || s.Stage != Refinement || effs[0].Row != "T7" || hasOp(effs, OpStartChild, "") {
		t.Fatalf("T7: %+v %v %v", s, effs, err)
	}
	s, effs, err = Apply(st(Backlog), bodyFail(mark))
	if err != nil || s.Stage != Backlog || effs[0].Row != "T56" {
		t.Fatalf("T56: %+v %v %v", s, effs, err)
	}
	// A Todo mark whose snapshot doesn't show Todo (a stale read) is T4, not T7, T56 or an unmatched row.
	stale := mark
	stale.Snapshot.Todo = false
	s, effs, err = Apply(st(Backlog), stale)
	if err != nil || s.Stage != Backlog || effs[len(effs)-1].Row != "T4" {
		t.Fatalf("T4: %+v %v %v", s, effs, err)
	}
	s, effs, err = Apply(st(Refinement), bodyFail(deny(ready(false)))) // in refinement T56 needs no Todo
	if err != nil || s.Stage != Backlog || effs[0].Row != "T56" {
		t.Fatalf("T56 from refinement: %+v %v %v", s, effs, err)
	}
}

// TestIgnoreStatusOutputs (ignore_status_outputs): T45 takes issue_marked_todo outside backlog and under hold
// incident, and issue_marked_ready in backlog without Todo.
func TestIgnoreStatusOutputs(t *testing.T) {
	mark := Event{Kind: KGitHubEvent, Action: "status_changed", Snapshot: Snapshot{State: "open", Todo: true}}
	incident := st(Backlog)
	incident.Holds = []Hold{Incident}
	work := State{Issue: st(Work).Issue, Stage: Work, Child: child}
	for name, s0 := range map[string]State{"refinement": st(Refinement), "work": work, "closure": st(Closure), "incident": incident} {
		s, effs, err := Apply(s0, mark)
		if err != nil || s.Stage != s0.Stage || s.Child != s0.Child || len(effs) != 1 || effs[0].Row != "T45" {
			t.Errorf("%s: %+v %v %v", name, s, effs, err)
		}
	}
}

// TestBuildStartWritesInProgress (T17): AllocateBuild comes first, then Status In progress, then the child.
func TestBuildStartWritesInProgress(t *testing.T) {
	_, effs, err := Apply(st(Backlog), ready(true))
	var ops []string
	for _, e := range effs {
		ops = append(ops, e.Op)
	}
	if err != nil || !slices.Equal(ops, []string{OpAllocateBuild, OpSetStatus, OpStartChild}) || effs[1].Arg != "in_progress" {
		t.Fatalf("%v %v", ops, err)
	}
}

// TestBuildFaultNeverReachesClosure: a fault on the build child, from the error or from the result, is T19, not T18.
func TestBuildFaultNeverReachesClosure(t *testing.T) {
	s := State{Issue: st(Work).Issue, Stage: Work, Child: child}
	for name, e := range map[string]Event{
		"error":  {Kind: KChildEnded, ChildID: child, Fault: "boom"},
		"result": {Kind: KChildEnded, ChildID: child, Result: contracts.BuildResult{Fault: "boom"}},
	} {
		ns, effs, err := Apply(s, e)
		if err != nil || ns.Stage == Closure || !slices.Equal(effectRows(effs), []string{"T19"}) || hasOp(effs, OpRunClosureChecks, "") || hasOp(effs, OpSetStatus, "") {
			t.Errorf("%s: stage %q effects %v err %v", name, ns.Stage, effs, err)
		}
	}
}

// TestGatesFollowTheRow: policy is asked only for gates of the row the answers so far lead to.
func TestGatesFollowTheRow(t *testing.T) {
	e := ready(true)
	e.Answers = nil
	if g := Gates(st(Backlog), e); g != "SetReady" {
		t.Fatalf("first gate = %q", g)
	}
	e.Answers = map[string]policy.Decision{"SetReady": {Outcome: policy.Allow}}
	if g := Gates(st(Backlog), e); g != "StartBuild" {
		t.Fatalf("second gate = %q", g)
	}
	e.Answers = map[string]policy.Decision{"SetReady": {Outcome: policy.Deny}} // T7: no build, so no StartBuild
	if g := Gates(st(Backlog), e); g != "" {
		t.Fatalf("after a deny = %q", g)
	}
	e.Answers = nil
	for _, s := range []State{st(Work), st(Closure), {Issue: st(Work).Issue, Stage: Work, Holds: []Hold{Incident}}} { // T45 or held
		if g := Gates(s, e); g != "" {
			t.Errorf("stage %s gate = %q", s.Stage, g)
		}
	}
	if g := Gates(st(Backlog), ready(false)); g != "" { // parked
		t.Errorf("parked gate = %q", g)
	}
}

// TestGatesRepeatable pins Gates as a pure function of its inputs: repeated calls with the same answers agree.
func TestGatesRepeatable(t *testing.T) {
	for name, answers := range map[string]map[string]policy.Decision{
		"none":  nil,
		"ready": {"SetReady": {Outcome: policy.Allow}},
		"deny":  {"SetReady": {Outcome: policy.Deny}},
		"both":  allow,
	} {
		e := ready(true)
		e.Answers = answers
		want := Gates(st(Backlog), e)
		for range 50 {
			if got := Gates(st(Backlog), e); got != want {
				t.Fatalf("%s: Gates = %q, then %q", name, want, got)
			}
		}
	}
}
