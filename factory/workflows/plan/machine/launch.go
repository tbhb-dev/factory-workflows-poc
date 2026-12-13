// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"strconv"
	"time"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/machine"
)

// The launch and lookup rows (core C4 and the launch rules).

// Early reports whether a launch now would break the 15 minute spacing or the retry deadline.
func (s State) Early(now time.Time) bool {
	return (!s.LastLaunch.IsZero() && now.Before(s.LastLaunch.Add(Spacing))) || now.Before(s.RetryAt)
}

// Due is the launch reason, or "": a first read, a changed brief digest, a blocker leaving, or four hours.
func (s State) Due(e Event) string {
	switch {
	case s.LastLaunch.IsZero():
		return "first_read"
	case e.Hash != s.LaunchHash:
		return "scope_or_strategy"
	case e.Blocker:
		return "blocker_left"
	case !e.Now.Before(s.LastLaunch.Add(DueAfter)):
		return "four_hours"
	}
	return ""
}

func launchable(s State, e Event) bool {
	return e.Active && !e.Changes && !s.held() && (s.Due(e) != "" || s.Reason != "")
}

var runGuards = map[string]guard{
	// T10 adds "goal mapping valid" (core C1) and "no lookup flag" (core C4) to the launch guard.
	"T10": func(s State, e Event) bool {
		return launchable(s, e) && len(e.Faults) == 0 && !s.LookupFlag && !s.Early(e.Now)
	},
	"T11": func(s State, e Event) bool { return e.Active && !e.Changes && !s.held() && !s.LookupFlag },
	"T12": func(s State, e Event) bool {
		return s.ours(e) && !s.Confirmed && !s.Draining && (e.Launch == "started" || e.Lookup == "live" || e.Lookup == "ended")
	},
	"T13": func(s State, e Event) bool { return s.ours(e) && e.Launch == "capacity" && !s.Draining },
	"T14": func(s State, e Event) bool { return s.ours(e) && e.Launch == "refused" && !s.Draining },
	"T42": func(s State, e Event) bool {
		return s.ours(e) && s.Confirmed && !s.Draining && (e.Lookup == "live" || e.Lookup == "ended")
	},
	"T43": func(s State, e Event) bool { return s.ours(e) && e.Lookup == "absent" && !s.Draining },
	"T44": func(s State, e Event) bool { return s.ours(e) && e.Lookup == "unknown" },
	"T32": func(s State, e Event) bool {
		return s.Confirmed && !s.Ended && !s.AgeNoticed && e.Now.Sub(s.LaunchedAt) >= AgeNotice
	},
}

var runRows = []machine.Row[Stage, Kind, Effect]{
	row("T10", idle, KWake, Planning, "PLAN-R16", "PLAN-R6", "PLAN-R5", "PLAN-R7", "PLAN-R8", "PLAN-R15"),
	row("T11", idle, KWake, Watching, "PLAN-R6", "PLAN-R5", "PLAN-R15"),
	row("T12", inPlan, KLaunchResult, "", "PLAN-R7"),
	row("T12", inPlan, KLookupResult, "", "PLAN-R7"),
	row("T13", inPlan, KLaunchResult, Watching, "PLAN-R7"),
	row("T14", inPlan, KLaunchResult, Watching, "PLAN-R7"),
	row("T42", inPlan, KLookupResult, "", "PLAN-R7", "PLAN-R8"),
	row("T43", inPlan, KLookupResult, Watching, "PLAN-R7"),
	row("T44", anyOpen, KLookupResult, "", "PLAN-R7", "PLAN-R12"),
	row("T32", inPlan, KAgeTimer, "", "PLAN-R8"),
}

// lostReply is rule 10: on uncertain dispatch or an AwaitRun timeout set the lookup flag and look up by key.
func lostReply(s State, e Event) (State, []Effect, bool) {
	if (e.Kind == KLaunchResult && e.Launch == "uncertain" || e.Kind == KRunResult && e.Timeout) && s.ours(e) {
		s.LookupFlag = true // rule 10: recover by key on reconcile
		return s, []Effect{rec("R10", "lookup_flag"), {Op: OpLookup, Arg: s.RunKey, Row: "R10"}}, true
	}
	return s, nil, false
}

func takeRun(id string, s State, e Event) (State, []Effect, error) {
	switch id {
	case "T10":
		if !e.allows("LaunchPlan") { // rule 6. An ask takes T22, which is not written yet.
			s.Stage = Watching
			s, effs := fault(s, "F7/LaunchPlan")
			return s, effs, nil
		}
		if s.Reason == "" {
			s.Reason = s.Due(e)
		}
		s.Attempt++
		s.RunKey, s.Confirmed, s.Ended, s.AgeNoticed = s.Tracker+"/"+strconv.Itoa(s.Attempt), false, false, false
		s.Brief = e.Hash // only T12's first confirmation advances the comparison snapshot
		return s, []Effect{rec(id, "plan_decided"), {Op: OpLaunch, Arg: s.RunKey, Row: id}}, nil
	case "T11":
		if s.Reason == "" {
			s.Reason = s.Due(e)
		}
		if s.Reason != "" && s.Early(e.Now) {
			return s, []Effect{arm(id, Retry, laterOf(s.LastLaunch.Add(Spacing), s.RetryAt))}, nil
		}
		return s, []Effect{arm(id, Deadline, s.LastLaunch.Add(DueAfter))}, nil // four hours since launch
	case "T12":
		s.Confirmed, s.LookupFlag, s.Unknowns = true, false, 0
		s.LaunchedAt, s.RetryAt, s.Refusals, s.Reason, s.LaunchHash = e.Now, time.Time{}, 0, "", s.Brief
		if e.Now.After(s.LastLaunch) {
			s.LastLaunch = e.Now // never roll back
		}
		return s, []Effect{rec(id, "plan_run_confirmed"), arm(id, Age, e.Now.Add(AgeNotice)), {Op: OpAwait, Arg: s.RunKey, Row: id}}, nil
	case "T13":
		s.Refusals, s.RetryAt, s.RunKey = 0, e.Now.Add(RetryAfter), ""
		return s, []Effect{rec(id, "capacity_wait"), arm(id, Retry, s.RetryAt)}, nil
	case "T14":
		s.Refusals++
		s.RunKey = ""
		if s.Refusals >= 3 {
			s, effs := fault(s, "F5/refused")
			return s, effs, nil
		}
		s.RetryAt = e.Now.Add(RetryAfter)
		return s, []Effect{rec(id, "launch_refused"), arm(id, Retry, s.RetryAt)}, nil
	case "T42":
		s.LookupFlag, s.Unknowns = false, 0
		if e.Lookup == "ended" {
			if s.Ended {
				return s, []Effect{rec(id, "end_already_taken")}, nil
			}
			s.Ended = true
			return s, []Effect{{Op: OpRunEnd, Arg: s.RunKey, Row: id}}, nil // the driver feeds it on as a run result
		}
		return s, []Effect{{Op: OpAwait, Arg: s.RunKey, Row: id}}, nil // LaunchedAt and AgeNoticed are kept
	case "T43":
		s.LookupFlag, s.Unknowns, s.RunKey, s.Confirmed = false, 0, "", false
		return s, []Effect{rec(id, "not_launched")}, nil // Reason and RetryAt are kept
	case "T44":
		s.Unknowns++
		if s.Unknowns >= 3 {
			s, effs := fault(s, "F5/lookup/"+s.RunKey)
			return s, effs, nil
		}
		return s, []Effect{rec(id, "lookup_unknown")}, nil
	case "T32":
		s.AgeNoticed = true
		return s, []Effect{{Op: OpMetric, Arg: "tbhb_plan_run_age_notices_total", Row: id}}, nil
	}
	return s, nil, machine.ErrNoRow
}

func laterOf(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
