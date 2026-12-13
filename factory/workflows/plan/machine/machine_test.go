// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/machine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
)

var (
	t0    = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	allow = map[string]policy.Decision{"LaunchPlan": {Outcome: policy.Allow}, "ReleaseHold": {Outcome: policy.Allow}}
)

func wake(at time.Duration) Event {
	return Event{Kind: KWake, Now: t0.Add(at), Active: true, Hash: "h1", Answers: allow}
}

// run applies events in order and fails on an error. It returns the state and the last effects.
func run(t *testing.T, s State, es ...Event) (State, []Effect) {
	t.Helper()
	var effs []Effect
	for _, e := range es {
		var err error
		if s, effs, err = Apply(s, e); err != nil {
			t.Fatalf("%s in %s: %v", e.Kind, s.Stage, err)
		}
	}
	return s, effs
}

func has(effs []Effect, op, row string) bool {
	return slices.ContainsFunc(effs, func(e Effect) bool { return e.Op == op && (row == "" || e.Row == row) })
}

func TestPlanR1DuplicateStartAndSkeleton(t *testing.T) {
	for _, c := range []struct {
		e     Event
		stage Stage
		row   string
	}{
		{Event{Kind: KStart, Skeleton: true}, Paused, "T0"},
		{Event{Kind: KStart, Owner: "loop"}, NotOwned, "T33"},
		{Event{Kind: KStart, Owner: "workflow"}, Paused, "T1"},
	} {
		s, effs := run(t, State{Stage: Start}, c.e)
		if s.Stage != c.stage || len(effs) == 0 || effs[0].Row != c.row {
			t.Errorf("%s: %s %v", c.row, s.Stage, effs)
		}
	}
	if _, effs := run(t, State{Stage: Paused}, Event{Kind: KStart, Owner: "workflow"}); effs[0].Row != "T29" {
		t.Errorf("repeat start: %v", effs)
	}
}

func TestPlanR16GoalReassignedStopsLaunch(t *testing.T) {
	w := wake(0)
	w.Faults = []string{"missing:A"}
	s, effs := run(t, State{Tracker: "I1", Stage: Watching}, w)
	if !s.held() || !has(effs, OpRaise, "T24") {
		t.Fatalf("F3: %+v %v", s, effs)
	}
	if s, _ = run(t, s, wake(time.Minute)); s.Stage != Watching {
		t.Fatalf("launch under the F3 hold: %+v", s)
	}
	clr := Event{Kind: KClearIncident, Key: s.Incidents[0], Detector: true, Answers: allow}
	if s, effs = run(t, s, clr); s.held() || !has(effs, OpWake, "T25") {
		t.Errorf("T25: %+v %v", s, effs)
	}
}

func TestPlanR12WrongClear(t *testing.T) {
	s, _ := run(t, State{Stage: Watching}, Event{Kind: KTerminalFault, Key: "F8/x"})
	if _, effs := run(t, s, Event{Kind: KTerminalFault, Key: "F8/x"}); effs[0].Row != "T29" {
		t.Errorf("duplicate fault: %v", effs)
	}
	for _, e := range []Event{
		{Kind: KClearIncident, Key: "F8/y", Detector: true, Answers: allow},
		{Kind: KClearIncident, Key: "F8/x", Answers: allow},
		{Kind: KClearIncident, Key: "F8/x", Detector: true},
	} {
		if n, effs := run(t, s, e); !n.held() || effs[0].Row != "T29" {
			t.Errorf("%+v cleared: %v", e, effs)
		}
	}
}

func TestLaterRowRecordsAndUnlistedPairFaults(t *testing.T) {
	if _, effs, err := Apply(State{Stage: Syncing}, Event{Kind: KBatchEnd}); err != nil || effs[0].Row != "T5" {
		t.Errorf("later row: %v %v", effs, err)
	}
	if _, _, err := Apply(State{Stage: Paused}, Event{Kind: KBatchEnd}); !errors.Is(err, machine.ErrNoRow) {
		t.Errorf("unlisted pair: %v", err)
	}
}
