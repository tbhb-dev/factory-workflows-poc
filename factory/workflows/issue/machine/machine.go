// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"slices"
	"strings"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ids"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/machine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
)

type (
	Stage  string
	Kind   string
	Hold   string
	Effect struct{ Op, Arg, Row string }
)

const (
	Start      Stage = "start" // before the start row applies
	Backlog    Stage = "backlog"
	Refinement Stage = "refinement"
	Work       Stage = "work"
	Closure    Stage = "closure"
	Closed     Stage = "closed" // end
)

const (
	NeedsInfo Hold = "needs_info"
	Blocked   Hold = "blocked"
	Incident  Hold = "incident"
	SignOff   Hold = "sign_off"
)

const (
	KStart       Kind = "start"
	KGitHubEvent Kind = "github_event"
	KChildEnded  Kind = "child_ended"
	KEnterWork   Kind = "enter_work" // T17 and T46 have no event: the table's "entering work"
)

// Effect ops. Writes and launches are the ones skeleton mode makes no-ops (rule 2).
const (
	OpRecord, OpReadEdges, OpCheckBody, OpEnd, OpCancelChild = "record", "read_edges", "check_body", "end", "cancel_child"
	OpSetStatus, OpAllocateBuild, OpRecordBuildResult        = "set_status", "allocate_build", "record_build_result"
	OpStartChild, OpRunClosureChecks                         = "start_child", "run_closure_checks"
)

type Snapshot struct {
	State     string // open or closed
	Readiness string
	Todo      bool   // the current Status ID matches Todo (rule 19)
	UpdatedAt string // RFC 3339, compared as text
}

type Event struct {
	Kind      Kind
	Action    string // for github_event: closed, edited, status_changed, and so on
	Readiness string // for github_event: "Ready" when the event set Readiness to Ready, "removed" when it cleared it
	Delivery  string
	Sender    string
	Snapshot  Snapshot
	Trigger   *Event // for start: the first signal, rule 11
	Gate      struct{ Pass bool }
	BodyFail  bool // CheckBody failed; the zero value is a pass, like the stub
	ChildID   string
	Fault     string
	Result    contracts.BuildResult
	Answers   map[string]policy.Decision // from Decide, keyed by gate
}

type State struct {
	Issue   contracts.Ref
	Stage   Stage
	Holds   []Hold
	ReadyBy string
	Build   int
	Child   string
	Results []contracts.BuildResult
	Updated string
	Fault   string
	Resume  Stage
}

func (e Event) setsReady() bool { return e.Kind == KGitHubEvent && e.Readiness == "Ready" }

// markedTodo is issue_marked_todo. The dispatcher drops every other Status change, so a status_changed that
// reaches the workflow is a move to Todo.
func (e Event) markedTodo() bool { return e.Kind == KGitHubEvent && e.Action == "status_changed" }

// todoIgnored is the T45 pair for issue_marked_todo: outside backlog, or under hold incident.
func todoIgnored(s State, e Event) bool {
	return e.markedTodo() && (s.Stage != Backlog || slices.Contains(s.Holds, Incident))
}

// readFoundReady is a new Todo request on an issue that already reads Ready (rule 19), not an issue_marked_ready.
func readFoundReady(s State, e Event) bool {
	return e.markedTodo() && !todoIgnored(s, e) && e.Snapshot.Todo && e.Snapshot.Readiness == "Ready"
}

// refuses is T7 and T56's trigger: the gate fails or SetReady denies a Ready event, or the read found Ready on a
// new Todo request. Backlog needs Todo.
func refuses(s State, e Event) bool {
	return !parkedBacklog(s, e) && (e.setsReady() && !readyAllowed(e) || readFoundReady(s, e))
}

// parkedBacklog is rule 19: in backlog, T6, T7 and T56 need Todo.
func parkedBacklog(s State, e Event) bool { return s.Stage == Backlog && !e.Snapshot.Todo }

// faulted is T19's trigger: the build child ended with an error, or its result carries a terminal fault.
func (e Event) faulted() bool { return e.Fault != "" || e.Result.Fault != "" }

func endsBuild(s State, e Event) bool { return e.ChildID == s.Child && s.Child != "" }

func (e Event) allows(gate string) bool { return e.Answers[gate].Outcome == policy.Allow }

type guard func(State, Event) bool

func openTodoReady(e Event) bool { return openReady(e) && e.Snapshot.Todo }

func openReady(e Event) bool { return e.Snapshot.State == "open" && e.Snapshot.Readiness == "Ready" }

// readyAllowed is the T2 and T6 guard: the Readiness event itself, a passing gate, and SetReady allowing.
func readyAllowed(e Event) bool { return e.Gate.Pass && e.allows("SetReady") }

var guards = map[string]guard{
	"T0": func(_ State, e Event) bool { return e.Snapshot.State == "open" && !openTodoReady(e) },
	"T1": func(_ State, e Event) bool { return e.Snapshot.State == "closed" },
	"T2": func(_ State, e Event) bool {
		return openTodoReady(e) && e.Trigger != nil && e.Trigger.setsReady() && readyAllowed(e)
	},
	"T3": func(_ State, e Event) bool { return openTodoReady(e) },
	"T4": func(s State, e Event) bool {
		return backlogCheck(s, e) && (!e.Snapshot.Todo || len(s.Holds) > 0 || e.BodyFail)
	},
	"T5": func(s State, e Event) bool {
		return backlogCheck(s, e) && e.Snapshot.Todo && len(s.Holds) == 0 && !e.BodyFail
	},
	"T6": func(s State, e Event) bool { return e.setsReady() && !parkedBacklog(s, e) && readyAllowed(e) },
	"T7": func(s State, e Event) bool {
		return refuses(s, e) && !e.BodyFail
	},
	"T56": func(s State, e Event) bool {
		return refuses(s, e) && e.BodyFail
	},
	"T17": func(State, Event) bool { return true },
	"T18": func(s State, e Event) bool { return endsBuild(s, e) && !e.faulted() },
	"T19": func(s State, e Event) bool { return endsBuild(s, e) && e.faulted() },
	"T35": func(_ State, e Event) bool { return e.Action == "closed" },
}

// backlogCheck is T4 and T5's trigger: an edit, a type change, a comment, or a Todo mark, as long as nothing
// about Readiness takes the event first (T6, T7 and T56 run before them, and a Ready event is never theirs).
func backlogCheck(s State, e Event) bool {
	if e.Kind != KGitHubEvent || e.setsReady() || todoIgnored(s, e) || readFoundReady(s, e) {
		return false
	}
	switch e.Action {
	case "status_changed", "edited", "typed", "untyped", "created":
		return true
	}
	return false
}

func rec(row, what string) Effect { return Effect{Op: OpRecord, Arg: what, Row: row} }

// Table lists the rows written here and the later rows, which only record (see later).
var Table = machine.Table[Stage, Kind, Effect]{
	Rows: append([]machine.Row[Stage, Kind, Effect]{
		{ID: "T0", From: []Stage{Start}, Event: KStart, To: Backlog, Reqs: []string{"ISSUE-R1", "ISSUE-R2", "ISSUE-R5", "ISSUE-R34"}},
		{ID: "T1", From: []Stage{Start}, Event: KStart, To: Closed, Reqs: []string{"ISSUE-R1", "ISSUE-R34", "ISSUE-R51"}},
		{ID: "T2", From: []Stage{Start}, Event: KStart, To: Work, Reqs: []string{"ISSUE-R6", "ISSUE-R33", "ISSUE-R34", "ISSUE-R46"}},
		{ID: "T3", From: []Stage{Start}, Event: KStart, To: Refinement, Reqs: []string{"ISSUE-R6", "ISSUE-R33", "ISSUE-R34", "ISSUE-R46", "ISSUE-R48"}},
		{ID: "T4", From: []Stage{Backlog}, Event: KGitHubEvent, Reqs: []string{"ISSUE-R5"}},
		{ID: "T5", From: []Stage{Backlog}, Event: KGitHubEvent, To: Refinement, Reqs: []string{"ISSUE-R5", "ISSUE-R27"}},
		{ID: "T6", From: []Stage{Backlog, Refinement}, Event: KGitHubEvent, To: Work, Reqs: []string{"ISSUE-R6", "ISSUE-R33", "ISSUE-R37", "ISSUE-R46"}},
		{ID: "T7", From: []Stage{Backlog, Refinement}, Event: KGitHubEvent, To: Refinement, Reqs: []string{"ISSUE-R6", "ISSUE-R33", "ISSUE-R37", "ISSUE-R46"}},
		{ID: "T56", From: []Stage{Backlog, Refinement}, Event: KGitHubEvent, To: Backlog, Reqs: []string{"ISSUE-R6", "ISSUE-R37", "ISSUE-R33"}},
		{ID: "T17", From: []Stage{Work}, Event: KEnterWork, Reqs: []string{"ISSUE-R12", "ISSUE-R33", "ISSUE-R38", "ISSUE-R18"}},
		{ID: "T18", From: []Stage{Work}, Event: KChildEnded, To: Closure, Reqs: []string{"ISSUE-R13", "ISSUE-R35"}},
		{ID: "T19", From: []Stage{Work}, Event: KChildEnded, Reqs: []string{"ISSUE-R25", "ISSUE-R35", "ISSUE-R41"}},
		{ID: "T35", Event: KGitHubEvent, To: Closed, Reqs: []string{"ISSUE-R21", "ISSUE-R17", "ISSUE-R36"}},
		{ID: "T45", Reqs: []string{"ISSUE-R27", "ISSUE-R42"}}, // the ignore table, in ignored
	}, laterRows()...),
}

// later names the designed rows this slice leaves for later: each one records its event and does nothing else.
var later = []struct {
	ids   string
	from  []Stage
	event Kind
}{
	{"T23 T39 T57", nil, KGitHubEvent}, {"T8 T9 T10 T11 T12 T13 T14 T15 T29 T30 T31 T32 T48 T58", nil, "run_result"},
	{"T16 T40 T53 T54", nil, "recheck_dependency"}, {"T52 T59 T61", nil, KChildEnded},
	{"T20 T21 T22 T47", nil, "link_pr"}, {"T24", nil, "recheck_child"}, {"T25 T26 T27 T28 T33 T49 T50 T60", nil, "closure_checks"},
	{"T34 T36 T37 T41", nil, KGitHubEvent}, {"T38", nil, "hand_back"}, {"T42 T43", nil, "timer"},
	{"T44", nil, "clear_incident"}, {"T55", nil, "continue_moved_issue"},
}

func laterRows() []machine.Row[Stage, Kind, Effect] {
	var rows []machine.Row[Stage, Kind, Effect]
	for _, l := range later {
		for _, id := range strings.Fields(l.ids) {
			rows = append(rows, machine.Row[Stage, Kind, Effect]{ID: id, From: l.from, Event: l.event, Guard: "later"})
		}
	}
	return rows
}

// incidentRows are the rows rule 4 lets run under hold incident.
var incidentRows = []string{"T35", "T36", "T37", "T38", "T42", "T44", "T45", "T51", "T52", "T55", "T59", "T61"}

// ignored is row T45: the ignore table's pairs that the skeleton can name.
func ignored(s State, e Event) bool {
	switch e.Kind {
	case KGitHubEvent:
		switch e.Action {
		case "assigned", "unassigned", "labeled", "unlabeled", "milestoned", "pinned", "locked",
			"unlocked", "unpinned", "demilestoned":
			return true
		}
		if todoIgnored(s, e) || parkedReady(s, e) || e.Readiness == "removed" || (e.setsReady() && (s.Stage == Work || s.Stage == Closure)) {
			return true
		}
		return e.Action == "opened" || e.Action == "reopened" // after the start consumed its trigger, rule 11
	case "timer":
		return s.Stage != Backlog
	case "clear_incident":
		return !slices.Contains(s.Holds, Incident)
	case KChildEnded, "run_result":
		return e.ChildID != s.Child // a child or run the workflow moved past, matched by its ID
	}
	return false
}

// parkedReady is the T45 pair issue_marked_ready in backlog without Todo.
func parkedReady(s State, e Event) bool { return e.setsReady() && parkedBacklog(s, e) }

func enterWork(s State, e Event) (State, []Effect) {
	if s.Child != "" || !e.allows("StartBuild") {
		return s, []Effect{rec("T17", "build_not_started")}
	}
	s.Build++ // skeleton: AllocateBuild's no-op, Build plus 1 (rule 14)
	s.Child = ids.Build(s.Issue.Owner, s.Issue.Repo, s.Issue.N, s.Build)
	return s, []Effect{{Op: OpAllocateBuild, Row: "T17"}, {Op: OpSetStatus, Arg: "in_progress", Row: "T17"}, {Op: OpStartChild, Arg: s.Child, Row: "T17"}}
}

// rowGates are the decision points each row names in policies.
var rowGates = map[string][]string{
	"T2": {"SetReady", "StartBuild"}, "T6": {"SetReady", "StartBuild"},
	"T3": {"SetReady"}, "T7": {"SetReady"}, "T56": {"SetReady"}, "T17": {"StartBuild"},
}

// Gates is the next gate the driver should ask Decide about, or "" when none is left (rule 8). It picks the row
// the answers so far lead to, taking an unanswered gate as allowed, and returns that row's first unanswered gate.
// A deny changes the row, so the driver asks again after each answer and never asks a gate of a row not taken.
func Gates(s State, e Event) string {
	if slices.Contains(s.Holds, Incident) {
		return "" // rule 4: only the incident rows run, and none names a gate
	}
	probe := e
	probe.Answers = map[string]policy.Decision{}
	for _, g := range []string{"SetReady", "StartBuild"} { // a fixed slice: ranging a map is non-deterministic
		probe.Answers[g] = policy.Decision{Outcome: policy.Allow}
		if d, ok := e.Answers[g]; ok {
			probe.Answers[g] = d
		}
	}
	for _, r := range Table.Candidates(s.Stage, e.Kind) {
		if g, ok := guards[r.ID]; ok && r.Guard != "later" && g(s, probe) {
			for _, name := range rowGates[r.ID] {
				if _, asked := e.Answers[name]; !asked {
					return name
				}
			}
			return ""
		}
	}
	return ""
}

// Apply is pure. It picks the first written row whose guard holds, then the ignore table, then a later row.
func Apply(s State, e Event) (State, []Effect, error) {
	if e.Snapshot.UpdatedAt != "" { // rule 3
		if s.Updated != "" && e.Snapshot.UpdatedAt < s.Updated {
			return s, []Effect{rec("R3", string(e.Kind))}, nil
		}
		s.Updated = e.Snapshot.UpdatedAt
	}
	var laterRow string
	for _, r := range Table.Candidates(s.Stage, e.Kind) {
		if r.Guard == "later" {
			if laterRow == "" {
				laterRow = r.ID
			}
			continue
		}
		if g, ok := guards[r.ID]; ok && g(s, e) {
			if slices.Contains(s.Holds, Incident) && !slices.Contains(incidentRows, r.ID) { // rule 4
				return s, []Effect{rec(r.ID, string(e.Kind))}, nil
			}
			return take(r.ID, s, e)
		}
	}
	if ignored(s, e) {
		return s, []Effect{rec("T45", string(e.Kind))}, nil
	}
	if laterRow != "" {
		return s, []Effect{rec(laterRow, string(e.Kind))}, nil
	}
	return s, nil, machine.ErrNoRow // rule 7
}

// backlogStep is T0's second half: T5 when the issue has Todo, no hold and a passing body, else T4.
func backlogStep(s State, e Event) (State, []Effect) {
	id := "T4"
	if e.Snapshot.Todo && len(s.Holds) == 0 && !e.BodyFail {
		id = "T5"
	}
	s, effs, _ := take(id, s, e)
	return s, effs
}

func take(id string, s State, e Event) (State, []Effect, error) {
	switch id {
	case "T0":
		s.Stage = Backlog
		effs := []Effect{{Op: OpReadEdges, Row: id}} // CheckBody runs inside T4 or T5
		s, more := backlogStep(s, e)                 // "then apply T4 or T5 to the same snapshot"
		return s, append(effs, more...), nil
	case "T1":
		s.Stage = Closed
		return s, []Effect{rec(id, "issue_ended"), {Op: OpEnd, Row: id}}, nil
	case "T2", "T6":
		s.Stage = Work
		s.ReadyBy = e.Delivery
		if id == "T2" {
			s.ReadyBy = e.Trigger.Delivery
		}
		s, effs := enterWork(s, e)
		return s, effs, nil
	case "T4":
		return s, []Effect{{Op: OpCheckBody, Row: id}, rec(id, "findings")}, nil
	case "T5": // the refinement launch is left for later
		s.Stage = Refinement
		return s, []Effect{{Op: OpCheckBody, Row: id}, rec(id, "refinement_entered")}, nil
	case "T7": // the refinement launch and comments are left for later
		s.Stage = Refinement
		return s, []Effect{rec(id, "refinement_entered")}, nil
	case "T3": // as T7, or as T56 when CheckBody fails
		s.Stage = Refinement
		if e.BodyFail {
			s.Stage = Backlog
		}
		return s, []Effect{rec(id, map[bool]string{false: "refinement_entered", true: "findings"}[e.BodyFail])}, nil
	case "T56": // clearing Readiness and the comment are left for later
		s.Stage = Backlog
		return s, []Effect{rec(id, "findings")}, nil
	case "T17":
		s, effs := enterWork(s, e)
		return s, effs, nil
	case "T18":
		s.Stage, s.Child = Closure, ""
		s.Results = append(s.Results, e.Result)
		return s, []Effect{{Op: OpRecordBuildResult, Row: id}, {Op: OpSetStatus, Arg: "in_review", Row: id},
			{Op: OpRunClosureChecks, Row: id}, rec(id, "issue_child_ended")}, nil
	case "T19": // the issue stays in work under hold incident, never Closure. The designed row enters Closure and
		// runs the checks first; that is left for later (T44).
		s.Child = ""
		s.Results = append(s.Results, e.Result)
		s.Fault = e.Fault
		if s.Fault == "" {
			s.Fault = e.Result.Fault
		}
		s.Holds = append(s.Holds, Incident)
		s.Resume = s.Stage
		return s, []Effect{{Op: OpRecordBuildResult, Row: id}, rec(id, "issue_fault")}, nil
	case "T35": // the graph effects of rule 6 are left for later
		effs := []Effect{}
		if s.Child != "" {
			effs = append(effs, Effect{Op: OpCancelChild, Arg: s.Child, Row: id})
		}
		s.Stage, s.Child = Closed, ""
		return s, append(effs, rec(id, "issue_ended"), Effect{Op: OpEnd, Row: id}), nil
	}
	return s, nil, machine.ErrNoRow
}
