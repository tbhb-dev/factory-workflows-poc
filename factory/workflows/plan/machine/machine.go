// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"slices"
	"strings"
	"time"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/machine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
)

type (
	Stage  string
	Kind   string
	Effect struct {
		Op, Arg, Row string
		At           time.Time // for arm
	}
)

const (
	Start       Stage = "start"
	Paused      Stage = "paused"
	Watching    Stage = "watching"
	Syncing     Stage = "syncing"
	Planning    Stage = "planning"
	Applying    Stage = "applying"
	HandingBack Stage = "handing_back"
	NotOwned    Stage = "not_owned" // ends
	HandedBack  Stage = "handed_back"
	Done        Stage = "done"
)

const (
	KStart, KWake, KLaunchResult, KRunResult, KLookupResult        Kind = "start", "wake", "launch_result", "run_result", "lookup_result"
	KClearIncident, KTerminalFault, KAgeTimer                      Kind = "clear_incident", "terminal_fault", "age_timer"
	KBatchEnd, KNextItem, KReportEnd, KOperator, KModeD2, KApprove Kind = "batch_end", "next_item", "report_end", "operator", "mode_d2", "approve"
	KHandBack, KDrainComplete, KTransferResult, KUnresolvedTimer   Kind = "hand_back", "drain_complete", "transfer_result", "unresolved_timer"
	KStallTimer, KBatchTimer, KNextChange, KMilestoneResult        Kind = "stall_timer", "batch_timer", "next_change", "milestone_result"
	KReceipt, KRequestCheck                                        Kind = "receipt", "request_check"
)

// Effect ops. Launch, await and lookup are run calls; raise is the incident signal-with-start.
const (
	OpRecord, OpArm, OpLaunch, OpAwait, OpLookup = "record", "arm", "launch", "await", "lookup"
	OpRaise, OpEnd, OpRunEnd, OpMetric, OpWake   = "raise_incident", "end", "run_end", "metric", "wake"
)

// Timer names and the durations the design gives them.
const (
	Reconcile, Retry, Deadline, Age = "reconcile", "retry", "deadline", "age"
	ReconcileEvery                  = 30 * time.Minute
	Spacing, RetryAfter, DueAfter   = 15 * time.Minute, 5 * time.Minute, 4 * time.Hour
	AgeNotice                       = 90 * time.Minute
)

// State is what the execution keeps (machine.md "Go form"). The fields for rows not yet written are left out.
type State struct {
	Tracker    string
	Stage      Stage
	Incidents  []string // active fault keys; any one is the incident hold
	Attempt    int      // strictly increasing pool attempt
	RunKey     string
	Confirmed  bool // the run key has had its first confirmation (T12)
	LookupFlag bool
	Unknowns   int // unknown lookups in a row
	Ended      bool
	LaunchedAt time.Time
	AgeNoticed bool
	LastLaunch time.Time // never rolled back
	LaunchHash string    // brief input digest at the last confirmed launch (the comparison snapshot)
	Brief      string    // brief input digest of the launch in flight
	RetryAt    time.Time
	Reason     string
	Refusals   int
	Draining   bool
	Decisions  []PlanDecision // per Plan, in Plan ID order
}

// Event carries the driver's facts. For wake the driver has read GitHub (rule 2) and gives the hash and mapping.
type Event struct {
	Kind     Kind
	Now      time.Time
	Skeleton bool
	Owner    string // start: workflow or loop, from ReadOwnership or the admission record (rule 1)
	Active   bool   // wake: some Plan is active
	Changes  bool   // wake: a sync diff is due
	Hash     string // wake: brief input digest
	Faults   []string
	Blocker  bool   // wake: a recorded blocker left the open set
	Launch   string // launch_result: started, capacity, refused or uncertain
	RunKey   string
	Lookup   string // lookup_result: live, ended, absent or unknown
	Timeout  bool   // run_result: AwaitRun timed out
	Key      string // terminal_fault and clear_incident: the fault key
	Detector bool   // clear_incident: the detector passes
	Answers  map[string]policy.Decision
	Plans    []DecisionRead // wake: each active Plan's Decision facts
}

func (s State) held() bool { return len(s.Incidents) > 0 }

func (e Event) allows(gate string) bool { return e.Answers[gate].Outcome == policy.Allow }

func (s State) ours(e Event) bool { return e.RunKey != "" && e.RunKey == s.RunKey }

type guard func(State, Event) bool

func guardOf(id string) (guard, bool) {
	if g, ok := guards[id]; ok {
		return g, ok
	}
	g, ok := runGuards[id]
	return g, ok
}

var guards = map[string]guard{
	"T0":  func(_ State, e Event) bool { return e.Skeleton },
	"T33": func(_ State, e Event) bool { return !e.Skeleton && e.Owner == "loop" },
	"T1":  func(_ State, e Event) bool { return !e.Skeleton && e.Owner == "workflow" },
	"T24": func(s State, e Event) bool { return !slices.Contains(s.Incidents, e.Key) },
	"T25": func(s State, e Event) bool {
		return slices.Contains(s.Incidents, e.Key) && e.Detector && e.allows("ReleaseHold")
	},
}

func row(id string, from []Stage, k Kind, to Stage, reqs ...string) machine.Row[Stage, Kind, Effect] {
	return machine.Row[Stage, Kind, Effect]{ID: id, From: from, Event: k, To: to, Reqs: reqs}
}

var (
	idle    = []Stage{Paused, Watching}
	inPlan  = []Stage{Planning}
	anyOpen []Stage // empty From is any open stage
)

// Table lists the written rows, then the later rows, which only record.
var Table = machine.Table[Stage, Kind, Effect]{Rows: append([]machine.Row[Stage, Kind, Effect]{
	row("T0", []Stage{Start}, KStart, Paused, "PLAN-R1"),
	row("T33", []Stage{Start}, KStart, NotOwned, "PLAN-R1"),
	row("T1", []Stage{Start}, KStart, Paused, "PLAN-R1"),
	row("T24", anyOpen, KTerminalFault, "", "PLAN-R12", "PLAN-R17"),
	row("T25", anyOpen, KClearIncident, "", "PLAN-R12", "PLAN-R17"),
	row("T29", anyOpen, "", "", "PLAN-R15", "PLAN-R12"), // the ignore table, in ignored
}, append(runRows, laterRows()...)...)}

// later names the designed rows this slice leaves for later. Each records its event and does nothing else.
//
// Open parts. Each finding below changes a later row or a rule, and stays unimplemented until its part is reviewed:
//
// TODO(part-drain-lifecycle.md): neon B1.1, in-flight milestone result during drain (T35, T39).
// TODO(part-drain-lifecycle.md): neon B1.2, T36 starts cleanup under a hold.
// TODO(part-drain-lifecycle.md): neon B1.3, T2 re-drains an active cleanup; an empty cleanup never ends (T8).
// TODO(part-drain-lifecycle.md): neon B3.1, drain complete with a pending incident delivery (T34).
// TODO(part-drain-lifecycle.md): neon B3.2, approvals in handing_back (T23, T40, T41).
// TODO(part-drain-lifecycle.md): astra F8, approvals in handing_back.
// TODO(part-drain-lifecycle.md): neon F10.1, transfer retry after T25 in handing_back.
// TODO(part-milestone-release.md): astra F1, a late release clears the new winner's milestone (T37).
// TODO(part-milestone-release.md): neon F2, EnsureMilestone inputs.
// TODO(part-request-acceptance.md): astra B2, unbounded wait for first acceptance (T48).
// TODO(part-request-acceptance.md): neon B2.1, T48 resends under holds, drain and hand-back.
// TODO(part-request-acceptance.md): neon B2.2, absent or unknown targets match no request check row.
// TODO(part-request-acceptance.md): neon B2.3, T47 settles without advancing; rule 4 lists T48.
// TODO(part-scope-edit-approval.md): neon B4.1, EditPlanScope digest differs across workflows.
// TODO(part-scope-edit-approval.md): neon B4.2, rule 14 asks RequestApproval on allow; no deny branch at T31.
// TODO(part-scope-edit-approval.md): neon F9, two approved edits at one scope revision.
// TODO(part-scope-edit-approval.md): neon F11.2, T23 adds an approved edit without a wake.
// TODO(part-scope-edit-approval.md): neon F5, relates_to target format and API facts.
// TODO(part-scope-edit-approval.md): astra F12, relates_to paths and limits unsourced.
// TODO(part-launch-and-recovery.md): neon F4, CheckBrief passes before T10 enters planning.
// TODO(part-launch-and-recovery.md): neon F3, uncertain recovery leaves paused at the next reconcile (T1).
// TODO(part-launch-and-recovery.md): neon F7, duplicate slugs and malformed Plan fields as F3 causes.
// TODO(part-launch-and-recovery.md): neon F10.2, CheckRunOutput on an ended run that T42 takes from LookupRun.
// TODO(part-launch-and-recovery.md): astra F9, floor, cap and aim feed no row.
var later = []struct {
	ids  string
	from []Stage
	kind Kind
}{
	{"T2 T3 T4", nil, KWake}, {"T5 T6 T7 T8 T9", []Stage{Syncing}, KBatchEnd}, {"T15 T16", inPlan, KRunResult},
	{"T17 T18", []Stage{Applying}, KNextItem}, {"T19", []Stage{Applying}, KReportEnd}, {"T20 T21", nil, KOperator},
	{"T20 T21", nil, KModeD2}, {"T22", nil, KWake}, {"T22", nil, KBatchTimer}, {"T22", nil, KNextChange}, {"T22", nil, KNextItem},
	{"T23 T40 T41", nil, KApprove}, {"T26", nil, KHandBack}, {"T34 T36", nil, KDrainComplete},
	{"T51 T49 T50", []Stage{HandingBack}, KTransferResult}, {"T27", nil, KUnresolvedTimer}, {"T28", nil, KStallTimer},
	{"T30", []Stage{Syncing}, KBatchTimer}, {"T37 T38", []Stage{Syncing}, KNextChange}, {"T39", []Stage{Syncing}, KMilestoneResult},
	{"T31", nil, KReceipt}, {"T45 T46 T47 T48", nil, KRequestCheck},
	{"T35", nil, KLaunchResult}, {"T35", nil, KRunResult}, {"T35", nil, KLookupResult},
}

func laterRows() []machine.Row[Stage, Kind, Effect] {
	var rows []machine.Row[Stage, Kind, Effect]
	for _, l := range later {
		for _, id := range strings.Fields(l.ids) {
			rows = append(rows, machine.Row[Stage, Kind, Effect]{ID: id, From: l.from, Event: l.kind, Guard: "later"})
		}
	}
	return rows
}

// ignored is T29's pairs that this slice can name.
func ignored(s State, e Event) bool {
	switch e.Kind {
	case KStart:
		return s.Stage != Start // repeat start
	case KWake:
		return s.held() || s.Stage == Planning // a wake under a hold or with a live operation
	case KLaunchResult, KLookupResult, KRunResult:
		return !s.ours(e) // a late result for a past key
	case KAgeTimer:
		return true // stale timer
	case KClearIncident, KTerminalFault:
		return true // unrelated clear, failing detector, or an active fault key
	}
	return false
}

func rec(row, what string) Effect { return Effect{Op: OpRecord, Arg: what, Row: row} }

func arm(row, name string, at time.Time) Effect {
	return Effect{Op: OpArm, Arg: name, Row: row, At: at}
}

// Apply is pure. Rule 10 comes first, then the first written row whose guard holds, the ignore table, a later row.
func Apply(s State, e Event) (State, []Effect, error) {
	if ns, effs, ok := lostReply(s, e); ok {
		return ns, effs, nil
	}
	if e.Kind == KWake && len(e.Faults) > 0 && !s.held() { // rule 12: a bad goal mapping raises F3 and holds
		s, effs := fault(s, "F3/goal_mapping/"+strings.Join(e.Faults, ","))
		return s, effs, nil
	}
	var pre []Effect
	if e.Kind == KWake && !s.held() { // rule 4: Decision creation and withdrawal on every read
		s.Decisions, pre = decisions(s.Decisions, e.Plans)
	}
	ns, effs, err := pick(s, e)
	return ns, append(pre, effs...), err
}

// pick is the first written row whose guard holds, then the ignore table, then a later row.
func pick(s State, e Event) (State, []Effect, error) {
	var laterRow string
	for _, r := range Table.Candidates(s.Stage, e.Kind) {
		if r.Guard == "later" {
			if laterRow == "" {
				laterRow = r.ID
			}
			continue
		}
		if g, ok := guardOf(r.ID); ok && g(s, e) {
			return take(r, s, e)
		}
	}
	if ignored(s, e) {
		return s, []Effect{rec("T29", string(e.Kind))}, nil
	}
	if laterRow != "" {
		return s, []Effect{rec(laterRow, string(e.Kind))}, nil
	}
	return s, nil, machine.ErrNoRow // rule 7: F8
}

// fault is T24's effect: record, set the incident hold, raise once per key.
func fault(s State, key string) (State, []Effect) {
	if slices.Contains(s.Incidents, key) {
		return s, []Effect{rec("T29", "active_fault_key")}
	}
	s.Incidents = append(s.Incidents, key)
	return s, []Effect{rec("T24", "plan_fault"), {Op: OpRaise, Arg: key, Row: "T24"}}
}

func take(r machine.Row[Stage, Kind, Effect], s State, e Event) (State, []Effect, error) {
	id := r.ID
	if r.To != "" {
		s.Stage = r.To
	}
	switch id {
	case "T0", "T1": // T1's checkpoint restore or rebuild is the driver's, before the start event
		return s, []Effect{arm(id, Reconcile, e.Now.Add(ReconcileEvery)), {Op: OpWake, Row: id}}, nil
	case "T33":
		return s, []Effect{rec(id, "plan_ended"), {Op: OpEnd, Row: id}}, nil
	case "T24":
		s, effs := fault(s, e.Key)
		return s, effs, nil
	case "T25":
		s.Incidents = slices.DeleteFunc(slices.Clone(s.Incidents), func(k string) bool { return k == e.Key })
		switch {
		case strings.HasPrefix(e.Key, "F5/lookup/"):
			s.Unknowns = 0
		case e.Key == "F5/refused":
			s.Refusals = 0
		}
		effs := []Effect{rec(id, "incident_cleared")}
		if !s.held() {
			effs = append(effs, Effect{Op: OpWake, Row: id}) // rule 7: read again and resume
		}
		return s, effs, nil
	}
	return takeRun(id, s, e)
}
