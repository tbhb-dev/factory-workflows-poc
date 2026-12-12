// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"slices"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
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
	Ready      Stage = "ready"
	Review     Stage = "review"
	Fix        Stage = "fix"
	Merge      Stage = "merge"
	Merged     Stage = "merged"
	Closed     Stage = "closed"
	Failed     Stage = "failed"
	HandedBack Stage = "handed_back"
	NotOwned   Stage = "not_owned"
)

const (
	NeedsSplit Hold = "needs_split"
	Incident   Hold = "incident"
	Operator   Hold = "operator"
	Approval   Hold = "approval"
)

const (
	KStart       Kind = "start"
	KGitHubEvent Kind = "github_event"
)

const SkipLabel = "skip_workflow"

const (
	OpRecord, OpEnd, OpComment, OpReportEnd, OpSignalMain = "record", "end", "comment", "report_end", "signal_main"
	OpRecordOwnership, OpTransferOwnership                = "record_ownership", "transfer_ownership"
)

// Writes are the ops that skeleton mode turns into no-ops (rule 1).
var Writes = map[string]bool{OpComment: true, OpSignalMain: true, OpRecordOwnership: true, OpTransferOwnership: true}

// State is a subset of machine.md's Go form: the fields the written rows read or set.
type State struct {
	PR      contracts.Ref
	Owner   string // the owning build's workflow ID, empty for a standalone PR
	Stage   Stage
	Holds   []Hold
	Head    string
	Updated string
}

type Snapshot struct {
	Author    string
	Labels    []string
	Head      string
	Merged    bool
	Closed    bool
	UpdatedAt string
	LabelBy   string // the login that added skip_workflow
}

type Event struct {
	Kind     Kind
	Action   string
	Label    string // for action labeled
	Delivery string
	Sender   string
	Snapshot Snapshot
	Record   string // the ownership record's owner: "", "workflow" or "loop"
	Skeleton bool   // rule 1
	Trigger  *Event // for start: the first signal
	Answers  map[string]policy.Decision
}

func (e Event) allows(g string) bool { return e.Answers[g].Outcome == policy.Allow }
func (e Event) skip() bool           { return slices.Contains(e.Snapshot.Labels, SkipLabel) }

var open = []Stage{Ready, Review, Fix, Merge}

func rec(row, what string) Effect { return Effect{Op: OpRecord, Arg: what, Row: row} }

// admitted is the T1 guard; its negation is T2's.
func admitted(e Event) bool {
	if e.Skeleton { // rule 1: every PR is its own
		return true
	}
	switch e.Record {
	case "workflow":
		return !e.skip()
	case "":
		return e.allows("AdmitPR")
	}
	return false
}

type guard func(State, Event) bool

var guards = map[string]guard{
	"T1": func(_ State, e Event) bool { return admitted(e) },
	"T2": func(_ State, e Event) bool { return !admitted(e) },
	"T21": func(_ State, e Event) bool {
		return e.Snapshot.Merged && (e.Action == "closed" || e.Action == "dequeued")
	},
	"T32": func(_ State, e Event) bool { return e.Action == "closed" && e.Snapshot.Closed && !e.Snapshot.Merged },
	"T54": func(s State, e Event) bool { return skipLabeled(e) && s.Owner == "" && e.allows("HandBack") },
	"T57": func(s State, e Event) bool { return skipLabeled(e) && s.Owner != "" },
}

func skipLabeled(e Event) bool { return e.Action == "labeled" && e.Label == SkipLabel }

var Table = machine.Table[Stage, Kind, Effect]{
	Rows: []machine.Row[Stage, Kind, Effect]{
		{ID: "T1", From: []Stage{Start}, Event: KStart, To: Ready, Reqs: []string{"PR-R100", "PR-R102", "PR-R131", "PR-R134", "PR-R146"}},
		{ID: "T2", From: []Stage{Start}, Event: KStart, To: NotOwned, Reqs: []string{"PR-R102", "PR-R131", "PR-R134"}},
		{ID: "T21", From: open, Event: KGitHubEvent, To: Merged, Reqs: []string{"PR-R114", "PR-R118", "PR-R132"}},
		{ID: "T32", From: open, Event: KGitHubEvent, To: Closed, Reqs: []string{"PR-R114", "PR-R132"}},
		{ID: "T54", From: open, Event: KGitHubEvent, To: HandedBack, Reqs: []string{"PR-R131", "PR-R134"}},
		{ID: "T57", From: open, Event: KGitHubEvent, Reqs: []string{"PR-R142"}},
		{ID: "T45", Reqs: []string{"PR-R126"}}, // the ignore table, in ignored
	},
}

// holdRows are the written rows that accept an event under a hold (rule 3).
var holdRows = []string{"T21", "T32", "T45", "T54", "T57"}

// ignored is row T45: the ignore table's pairs that the skeleton can name.
func ignored(e Event) bool {
	switch e.Kind {
	case KGitHubEvent:
		switch e.Action {
		case "opened", "reopened", "submitted", "created", "edited", "ready_for_review", "review_requested", "labeled", "unlabeled":
			return true // the trigger is consumed at start; reviews, comments and ready_for_review are wakes with no row here
		}
	case "merge_group", "ci_result", "preview_result":
		return true // placeholder for the later kinds, only reachable by tests
	}
	return false
}

// Apply is pure. It picks the first written row whose guard holds, then the ignore table, else ErrNoRow.
func Apply(s State, e Event) (State, []Effect, error) {
	if e.Snapshot.UpdatedAt != "" { // rule 2
		if s.Updated != "" && e.Snapshot.UpdatedAt < s.Updated {
			return s, []Effect{rec("R2", string(e.Kind))}, nil
		}
		s.Updated = e.Snapshot.UpdatedAt
	}
	for _, r := range Table.Candidates(s.Stage, e.Kind) {
		if g, ok := guards[r.ID]; ok && g(s, e) {
			if len(s.Holds) > 0 && !slices.Contains(holdRows, r.ID) { // rule 3
				return s, []Effect{rec(r.ID, string(e.Kind))}, nil
			}
			return take(r.ID, s, e)
		}
	}
	if ignored(e) {
		return s, []Effect{rec("T45", string(e.Kind))}, nil
	}
	return s, nil, machine.ErrNoRow // rule 8
}

func end(row string, what string) []Effect {
	return []Effect{rec(row, what), {Op: OpEnd, Row: row}}
}

func take(id string, s State, e Event) (State, []Effect, error) {
	switch id {
	case "T1":
		s.Stage, s.Head = Ready, e.Snapshot.Head
		if e.Record == "" && !e.Skeleton {
			return s, []Effect{{Op: OpRecordOwnership, Arg: "workflow", Row: id}, rec(id, "pr_decided")}, nil
		}
		return s, []Effect{rec(id, "pr_decided")}, nil
	case "T2":
		s.Stage = NotOwned
		var effs []Effect
		switch {
		case e.Record == "":
			effs = append(effs, Effect{Op: OpRecordOwnership, Arg: "loop", Row: id})
		case e.Record == "workflow" && e.skip():
			effs = append(effs, Effect{Op: OpTransferOwnership, Arg: "loop", Row: id})
		}
		return s, append(effs, end(id, "pr_ended")...), nil
	case "T21":
		s.Stage = Merged
		effs := []Effect{{Op: OpSignalMain, Row: id}}
		if s.Owner != "" {
			effs = append(effs, Effect{Op: OpReportEnd, Arg: "merged", Row: id})
		}
		return s, append(effs, end(id, "pr_ended")...), nil
	case "T32":
		s.Stage = Closed
		var effs []Effect
		if s.Owner != "" {
			effs = append(effs, Effect{Op: OpReportEnd, Arg: "closed", Row: id})
		}
		return s, append(effs, end(id, "pr_ended")...), nil
	case "T54":
		s.Stage = HandedBack
		effs := []Effect{{Op: OpTransferOwnership, Arg: "loop", Row: id}}
		return s, append(effs, end(id, "pr_ended")...), nil
	case "T57":
		return s, []Effect{{Op: OpComment, Arg: "opt_out_ignored", Row: id}, rec(id, "pr_decided")}, nil
	}
	return s, nil, machine.ErrNoRow
}
