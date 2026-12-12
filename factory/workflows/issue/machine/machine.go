// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"slices"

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

func (e Event) setsReady() bool         { return e.Kind == KGitHubEvent && e.Readiness == "Ready" }
func (e Event) allows(gate string) bool { return e.Answers[gate].Outcome == policy.Allow }

type guard func(State, Event) bool

func openReady(e Event) bool { return e.Snapshot.State == "open" && e.Snapshot.Readiness == "Ready" }

// readyAllowed is the T2 and T6 guard: the Readiness event itself, a passing gate, and SetReady allowing.
func readyAllowed(e Event) bool { return e.Gate.Pass && e.allows("SetReady") }

var guards = map[string]guard{
	"T0": func(_ State, e Event) bool { return e.Snapshot.State == "open" && e.Snapshot.Readiness != "Ready" },
	"T1": func(_ State, e Event) bool { return e.Snapshot.State == "closed" },
	"T2": func(_ State, e Event) bool {
		return openReady(e) && e.Trigger != nil && e.Trigger.setsReady() && readyAllowed(e)
	},
	"T3":  func(_ State, e Event) bool { return openReady(e) },
	"T6":  func(_ State, e Event) bool { return e.setsReady() && readyAllowed(e) },
	"T7":  func(_ State, e Event) bool { return e.setsReady() },
	"T17": func(State, Event) bool { return true },
	"T18": func(s State, e Event) bool { return e.ChildID == s.Child && s.Child != "" && e.Fault == "" },
	"T35": func(_ State, e Event) bool { return e.Action == "closed" },
}

func rec(row, what string) Effect { return Effect{Op: OpRecord, Arg: what, Row: row} }

// Table lists the rows written here and the later rows, which only record (see later).
var Table = machine.Table[Stage, Kind, Effect]{
	Rows: append([]machine.Row[Stage, Kind, Effect]{
		{ID: "T0", From: []Stage{Start}, Event: KStart, To: Backlog, Reqs: []string{"ISSUE-R1", "ISSUE-R2", "ISSUE-R5", "ISSUE-R34"}},
		{ID: "T1", From: []Stage{Start}, Event: KStart, To: Closed, Reqs: []string{"ISSUE-R1", "ISSUE-R34", "ISSUE-R51"}},
		{ID: "T2", From: []Stage{Start}, Event: KStart, To: Work, Reqs: []string{"ISSUE-R6", "ISSUE-R33", "ISSUE-R34", "ISSUE-R46"}},
		{ID: "T3", From: []Stage{Start}, Event: KStart, To: Refinement, Reqs: []string{"ISSUE-R6", "ISSUE-R33", "ISSUE-R34", "ISSUE-R46", "ISSUE-R48"}},
		{ID: "T6", From: []Stage{Backlog, Refinement}, Event: KGitHubEvent, To: Work, Reqs: []string{"ISSUE-R6", "ISSUE-R33", "ISSUE-R37", "ISSUE-R46"}},
		{ID: "T7", From: []Stage{Backlog, Refinement}, Event: KGitHubEvent, To: Refinement, Reqs: []string{"ISSUE-R6", "ISSUE-R33", "ISSUE-R37", "ISSUE-R46"}},
		{ID: "T17", From: []Stage{Work}, Event: KEnterWork, Reqs: []string{"ISSUE-R12", "ISSUE-R33", "ISSUE-R38", "ISSUE-R18"}},
		{ID: "T18", From: []Stage{Work}, Event: KChildEnded, To: Closure, Reqs: []string{"ISSUE-R13", "ISSUE-R35"}},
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
	{"T4 T5 T23 T39 T57", nil, KGitHubEvent}, {"T8 T9 T10 T11 T12 T13 T14 T15 T29 T30 T31 T32 T48 T58", nil, "run_result"},
	{"T16 T40 T53 T54", nil, "recheck_dependency"}, {"T19 T52 T59 T61", nil, KChildEnded},
	{"T20 T21 T22 T47", nil, "link_pr"}, {"T24", nil, "recheck_child"}, {"T25 T26 T27 T28 T33 T49 T50 T60", nil, "closure_checks"},
	{"T34 T36 T37 T41", nil, KGitHubEvent}, {"T38", nil, "hand_back"}, {"T42 T43", nil, "timer"},
	{"T44", nil, "clear_incident"}, {"T55", nil, "continue_moved_issue"},
}

func laterRows() []machine.Row[Stage, Kind, Effect] {
	var rows []machine.Row[Stage, Kind, Effect]
	for _, l := range later {
		for _, id := range splitIDs(l.ids) {
			rows = append(rows, machine.Row[Stage, Kind, Effect]{ID: id, From: l.from, Event: l.event, Guard: "later"})
		}
	}
	return rows
}

func splitIDs(s string) []string {
	var out []string
	cur := ""
	for _, r := range s + " " {
		if r == ' ' {
			out = append(out, cur)
			cur = ""
		} else {
			cur += string(r)
		}
	}
	return out
}

// incidentRows are the rows rule 4 lets run under hold incident.
var incidentRows = []string{"T35", "T36", "T37", "T38", "T42", "T44", "T45", "T51", "T52", "T55", "T59", "T61"}

// ignored is row T45: the ignore table's pairs that the skeleton can name.
func ignored(s State, e Event) bool {
	switch e.Kind {
	case KGitHubEvent:
		switch e.Action {
		case "status_changed", "assigned", "unassigned", "labeled", "unlabeled", "milestoned", "pinned", "locked",
			"unlocked", "unpinned", "demilestoned":
			return true
		}
		if e.Readiness == "removed" || (e.setsReady() && (s.Stage == Work || s.Stage == Closure)) {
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

func enterWork(s State, e Event) (State, []Effect) {
	if s.Child != "" || !e.allows("StartBuild") {
		return s, []Effect{rec("T17", "build_not_started")}
	}
	s.Build++ // skeleton: AllocateBuild's no-op, Build plus 1 (rule 14)
	s.Child = ids.Build(s.Issue.Owner, s.Issue.Repo, s.Issue.N, s.Build)
	return s, []Effect{{Op: OpSetStatus, Arg: "in_progress", Row: "T17"}, {Op: OpAllocateBuild, Row: "T17"}, {Op: OpStartChild, Arg: s.Child, Row: "T17"}}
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

func take(id string, s State, e Event) (State, []Effect, error) {
	switch id {
	case "T0":
		s.Stage = Backlog
		return s, []Effect{{Op: OpReadEdges, Row: id}, {Op: OpCheckBody, Row: id}}, nil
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
	case "T3", "T7": // the refinement launch and comments are left for later
		s.Stage = Refinement
		return s, []Effect{rec(id, "refinement_entered")}, nil
	case "T17":
		s, effs := enterWork(s, e)
		return s, effs, nil
	case "T18":
		s.Stage, s.Child = Closure, ""
		s.Results = append(s.Results, e.Result)
		return s, []Effect{{Op: OpRecordBuildResult, Row: id}, {Op: OpSetStatus, Arg: "in_review", Row: id},
			{Op: OpRunClosureChecks, Row: id}, rec(id, "issue_child_ended")}, nil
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
