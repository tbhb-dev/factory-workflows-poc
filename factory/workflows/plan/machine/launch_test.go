// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"testing"
	"time"
)

func launched(t *testing.T) State {
	t.Helper()
	s, effs := run(t, State{Tracker: "I1", Stage: Watching}, wake(0))
	if s.Stage != Planning || !has(effs, OpLaunch, "T10") || s.RunKey != "I1/1" {
		t.Fatalf("T10: %+v %v", s, effs)
	}
	return s
}

func res(k Kind, key, launch, lookup string, at time.Duration) Event {
	return Event{Kind: k, RunKey: key, Launch: launch, Lookup: lookup, Now: t0.Add(at)}
}

func TestPlanR7CapacityThenLostReply(t *testing.T) {
	s := launched(t)
	s, effs := run(t, s, res(KLaunchResult, "I1/1", "capacity", "", time.Second))
	if s.Stage != Watching || !has(effs, OpArm, "T13") || !s.LastLaunch.IsZero() {
		t.Fatalf("T13: %+v", s)
	}
	if s, effs = run(t, s, wake(time.Minute)); s.Stage != Watching || !has(effs, OpArm, "T11") {
		t.Fatalf("early wake after capacity: %+v %v", s, effs)
	}
	s, _ = run(t, s, wake(6*time.Minute)) // attempt 2
	s, _ = run(t, s, res(KLaunchResult, "I1/2", "refused", "", 6*time.Minute))
	if s.Refusals != 1 || s.Stage != Watching {
		t.Fatalf("T14: %+v", s)
	}
	s, _ = run(t, s, wake(12*time.Minute)) // attempt 3, the reply is lost
	if s, effs = run(t, s, res(KLaunchResult, "I1/3", "uncertain", "", 12*time.Minute)); !s.LookupFlag || !has(effs, OpLookup, "R10") {
		t.Fatalf("rule 10: %+v", s)
	}
	if found, _ := run(t, s, res(KLookupResult, "I1/3", "", "live", 13*time.Minute)); !found.Confirmed || found.LookupFlag || found.LastLaunch != t0.Add(13*time.Minute) {
		t.Errorf("found, T12: %+v", found)
	}
	if gone, _ := run(t, s, res(KLookupResult, "I1/3", "", "absent", 13*time.Minute)); gone.Stage != Watching || gone.LookupFlag || gone.Reason == "" {
		t.Errorf("absent, T43: %+v", gone)
	}
	u := res(KLookupResult, "I1/3", "", "unknown", 13*time.Minute)
	if s, _ = run(t, s, u, u); s.Unknowns != 2 || s.held() {
		t.Fatalf("two unknowns: %+v", s)
	}
	if s, effs = run(t, s, u); !s.held() || !has(effs, OpRaise, "T24") || !s.LookupFlag {
		t.Fatalf("third unknown takes T24: %+v %v", s, effs)
	}
	if s, _ = run(t, s, wake(20*time.Minute)); s.Stage != Planning || s.Attempt != 3 {
		t.Errorf("a new launch under the lookup flag or incident: %+v", s)
	}
}

func TestPlanR7AwaitTimeoutLookup(t *testing.T) {
	s, _ := run(t, launched(t), res(KLaunchResult, "I1/1", "started", "", time.Second))
	s, _ = run(t, s, Event{Kind: KAgeTimer, Now: t0.Add(91 * time.Minute)})
	timeout := Event{Kind: KRunResult, RunKey: "I1/1", Timeout: true, Now: t0.Add(2 * time.Hour)}
	s, _ = run(t, s, timeout)
	if !s.LookupFlag || !s.AgeNoticed {
		t.Fatalf("timeout: %+v", s)
	}
	live, effs := run(t, s, res(KLookupResult, "I1/1", "", "live", 2*time.Hour))
	if !has(effs, OpAwait, "T42") || live.LaunchedAt != t0.Add(time.Second) || !live.AgeNoticed || live.LookupFlag {
		t.Errorf("found live, T42: %+v %v", live, effs)
	}
	ended, effs := run(t, s, res(KLookupResult, "I1/1", "", "ended", 2*time.Hour))
	if !has(effs, OpRunEnd, "T42") {
		t.Errorf("found ended, T42: %v", effs)
	}
	if _, effs = run(t, ended, timeout, res(KLookupResult, "I1/1", "", "ended", 3*time.Hour)); has(effs, OpRunEnd, "") {
		t.Errorf("the end was taken twice")
	}
}

func TestPlanR6SpacingBlockerAndEmptyQueue(t *testing.T) {
	s, _ := run(t, launched(t), res(KLaunchResult, "I1/1", "started", "", 0))
	s.Stage, s.RunKey = Watching, "" // the run ended (T15 and T19 are later rows)
	if _, effs := run(t, s, wake(10*time.Minute)); effs[0].Arg != Deadline || effs[0].At != t0.Add(DueAfter) {
		t.Errorf("clean wake before spacing arms the four-hour deadline: %v", effs)
	}
	b := wake(10 * time.Minute)
	b.Blocker = true
	if n, effs := run(t, s, b); n.Stage != Watching || effs[0].Arg != Retry || effs[0].At != t0.Add(Spacing) {
		t.Errorf("blocker before spacing waits for the spacing: %+v %v", n, effs)
	}
	if n, _ := run(t, s, b); n.Reason != "blocker_left" {
		t.Errorf("reason not kept: %+v", n)
	}
	b.Now = t0.Add(16 * time.Minute)
	if n, _ := run(t, s, b); n.Stage != Planning {
		t.Errorf("blocker after spacing: %+v", n)
	}
	if n, _ := run(t, s, wake(time.Hour)); n.Stage != Watching {
		t.Errorf("no reason, no launch (an empty queue alone never starts a run): %+v", n)
	}
}

func TestPlanR8AgeNotice(t *testing.T) {
	s, _ := run(t, launched(t), res(KLaunchResult, "I1/1", "started", "", 0))
	if _, effs := run(t, s, Event{Kind: KAgeTimer, Now: t0.Add(89 * time.Minute)}); has(effs, OpMetric, "") {
		t.Errorf("notice at 89 min")
	}
	age := Event{Kind: KAgeTimer, Now: t0.Add(90 * time.Minute)}
	if _, effs := run(t, s, age, age); has(effs, OpMetric, "") {
		t.Errorf("a repeat timer gave a second notice")
	}
}
