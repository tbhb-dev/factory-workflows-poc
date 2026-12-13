// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/events"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/mode"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ownership"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/queues"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/machine"
)

// ForceLive makes a test run in live mode: the test environment's namespace can't be set.
var ForceLive bool

// Recheck is recheck_plan's payload from the tracking issue workflow.
type Recheck struct{ Tracker, ChangeID string }

// Clear is clear_incident's payload: the incident workflow as actor, the fault key, and the detector's result.
type Clear struct {
	Actor, Key string
	Pass       bool
}

type timer struct {
	name   string
	f      workflow.Future
	cancel workflow.CancelFunc
}

type driver struct {
	skeleton              bool
	id                    string
	s                     machine.State
	timers                []timer
	pending               []machine.Event // driver events from simulated effects and a lookup's run end
	launch, await, lookup workflow.Future
	runID                 string // the run service's ID from LaunchRun or LookupRun, for AwaitRun
	wake, stop            bool
}

// queueOf follows plan/activities.md and the shared activity pages.
var queueOf = map[string]string{
	"ReadPlan": queues.WorkflowsGitHub, "LookupRun": queues.WorkflowsRuns, runs.LaunchRunName: queues.WorkflowsRuns,
	runs.AwaitRunName: queues.WorkflowsRuns, policy.DecideName: queues.WorkflowsPolicy, "RecordEvent": queues.WorkflowsEvents,
	"SignalWithStart": queues.WorkflowsStart,
}

func (d *driver) opts(ctx workflow.Context, name string) workflow.Context {
	q := queueOf[name]
	if q == "" {
		q = queues.WorkflowsAPI
	}
	o := workflow.ActivityOptions{TaskQueue: q, StartToCloseTimeout: time.Minute, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3}}
	if name == runs.AwaitRunName { // F5: the wait only, 4 h and 5 h, heartbeat 3 min
		o.StartToCloseTimeout, o.ScheduleToCloseTimeout, o.HeartbeatTimeout = 4*time.Hour, 5*time.Hour, 3*time.Minute
	}
	return workflow.WithActivityOptions(ctx, o)
}

func (d *driver) start(ctx workflow.Context, name string, in any) workflow.Future {
	return workflow.ExecuteActivity(d.opts(ctx, name), name, in)
}

func (d *driver) call(ctx workflow.Context, name string, in, out any) error {
	return d.start(ctx, name, in).Get(ctx, out)
}

var planner = policy.Ref{Type: "Workflow", ID: "plan"}

func (d *driver) decide(ctx workflow.Context, principal policy.Ref, action policy.Action, c any) policy.Decision {
	r := policy.Request{Principal: principal, Action: action,
		Resource: policy.Ref{Type: "PlanPool", ID: d.s.Tracker}, Context: c}
	var dec policy.Decision
	if err := d.call(ctx, policy.DecideName, r, &dec); err != nil {
		dec.Outcome = policy.Deny // the decision service failed (F7); never a pass
	}
	return dec
}

// owner is rule 1 for a live start: read ownership; on absence ask AdmitPlan and record workflow on allow, loop
// otherwise. The canary share for pools is 0 until the operator sets one, so a live pool stays with the loop.
func (d *driver) owner(ctx workflow.Context) string {
	key := "plan/" + d.s.Tracker
	var o activities.Owner
	if err := d.call(ctx, "ReadOwnership", key, &o); err != nil {
		return "loop" // a failed read records nothing; T33 ends and the next recheck_plan starts again
	} else if o.Found {
		return o.Owner
	}
	o.Owner = "loop"
	if d.decide(ctx, planner, policy.AdmitPlan, policy.AdmitPlanContext{Canary: policy.Canary{Bucket: int64(ownership.Bucket(key))}}).Outcome == policy.Allow {
		o.Owner = "workflow"
	}
	_ = d.call(ctx, "RecordOwnership", map[string]any{"key": key, "owner": o.Owner}, nil)
	return o.Owner
}

// read is rule 2's GitHub read before a wake, turned into the machine's facts. A failed read keeps the input and
// makes no move (F1).
func (d *driver) read(ctx workflow.Context) (machine.Event, bool) {
	var r machine.Read
	if err := d.call(ctx, "ReadPlan", d.s.Tracker, &r); err != nil {
		return machine.Event{}, false
	}
	members := map[string]machine.Members{}
	e := machine.Event{Kind: machine.KWake, Now: workflow.Now(ctx)}
	for _, p := range r.Plans {
		members[p.ID] = machine.Expand(r, p)
		if p.Lifecycle == "active" {
			e.Active = true
			u, open := machine.Union(r, p, members[p.ID])
			scope := strings.Join(slices.Sorted(slices.Values(p.Links)), ",")
			e.Plans = append(e.Plans, machine.DecisionRead{Plan: p.ID, Scope: scope, Members: members[p.ID], Union: u, Open: open})
		}
	}
	_, e.Faults = machine.Mapping(r.Goals, r.Plans)
	e.Hash = machine.Hash(r, members)
	// Changes and Blocker stay false: the sync rows (T4 to T9, T30, T37 to T39) are not written yet.
	return e, true
}

func (d *driver) onWake(ctx workflow.Context) {
	e, ok := d.read(ctx)
	if !ok {
		return
	}
	probe := e
	probe.Answers = map[string]policy.Decision{"LaunchPlan": {Outcome: policy.Allow}}
	if _, effs, _ := machine.Apply(d.s, probe); slices.ContainsFunc(effs, func(f machine.Effect) bool { return f.Op == machine.OpLaunch }) {
		e.Answers = map[string]policy.Decision{"LaunchPlan": d.decide(ctx, planner, policy.LaunchPlan, policy.LaunchPlanContext{Brief: e.Hash, Profile: "plan"})}
	}
	d.apply(ctx, e)
}

func (d *driver) apply(ctx workflow.Context, e machine.Event) {
	if e.Now.IsZero() {
		e.Now = workflow.Now(ctx)
	}
	ns, effs, err := machine.Apply(d.s, e)
	if err != nil { // rule 7: an unmatched pair takes F8 through T24
		ns, effs, _ = machine.Apply(d.s, machine.Event{Kind: machine.KTerminalFault, Key: "F8/" + string(e.Kind), Now: e.Now})
	}
	d.s = ns
	for _, f := range effs {
		d.exec(ctx, f)
	}
	if d.wake {
		d.wake = false
		d.onWake(ctx)
	}
}

func (d *driver) exec(ctx workflow.Context, f machine.Effect) {
	key := d.s.RunKey
	switch f.Op {
	case machine.OpRecord, machine.OpMetric:
		_ = d.call(ctx, "RecordEvent", events.Event{Kind: events.Kind(f.Arg), WorkflowID: d.id, RowID: f.Row}, nil)
	case machine.OpDecisionCreate, machine.OpDecisionWithdraw: // sent by T37, not written yet; recorded for now
		_ = d.call(ctx, "RecordEvent", events.Event{Kind: events.Kind("plan_" + f.Op), WorkflowID: d.id, RowID: f.Row,
			Data: map[string]any{"key": f.Arg}}, nil)
	case machine.OpArm:
		d.arm(ctx, f.Arg, f.At)
	case machine.OpWake:
		d.wake = true
	case machine.OpEnd:
		d.stop = true
	case machine.OpRunEnd:
		d.pending = append(d.pending, machine.Event{Kind: machine.KRunResult, RunKey: key})
	case machine.OpLaunch:
		if d.skeleton { // rule 9: simulate a successful launch in memory
			d.pending = append(d.pending, machine.Event{Kind: machine.KLaunchResult, RunKey: key, Launch: "started"})
			return
		}
		// TODO(part-launch-and-recovery.md): neon F4, CheckBrief before LaunchPlan. internal/runs has no
		// structured capacity or refusal reply yet, so a launch is started or uncertain.
		d.launch = d.start(ctx, runs.LaunchRunName, runs.Request{Name: key, Profile: "plan"})
	case machine.OpAwait:
		if d.skeleton {
			d.pending = append(d.pending, machine.Event{Kind: machine.KRunResult, RunKey: key})
			return
		}
		d.await = d.start(ctx, runs.AwaitRunName, runs.Launched{ID: cmp.Or(d.runID, key)})
	case machine.OpLookup:
		d.startLookup(ctx)
	case machine.OpRaise:
		if d.skeleton {
			return // rule 9: never signal live owners
		}
		t := signals.Target{WorkflowID: "incident/" + d.id + "/" + f.Arg, WorkflowType: "Incident", Signal: signals.RaiseIncident,
			Payload: map[string]any{"key": f.Arg, "workflow": d.id}, SenderID: d.id}
		_ = d.call(ctx, "SignalWithStart", t, nil) // a failed delivery waits for reconcile (F2)
	}
}

func (d *driver) startLookup(ctx workflow.Context) {
	if d.lookup == nil && !d.skeleton {
		d.lookup = d.start(ctx, "LookupRun", activities.Lookup{Pool: d.s.Tracker, Attempt: d.s.Attempt, Key: d.s.RunKey})
	}
}

func (d *driver) arm(ctx workflow.Context, name string, at time.Time) {
	d.timers = slices.DeleteFunc(d.timers, func(t timer) bool {
		if t.name == name {
			t.cancel()
		}
		return t.name == name
	})
	tctx, cancel := workflow.WithCancel(ctx)
	d.timers = append(d.timers, timer{name, workflow.NewTimer(tctx, max(at.Sub(workflow.Now(ctx)), time.Second)), cancel})
}

func (d *driver) fire(ctx workflow.Context, name string) {
	d.timers = slices.DeleteFunc(d.timers, func(t timer) bool { return t.name == name })
	switch name {
	case machine.Age:
		d.apply(ctx, machine.Event{Kind: machine.KAgeTimer})
	case machine.Reconcile: // rule 3: every 30 min even on holds; rule 10: repeat the lookup
		d.arm(ctx, machine.Reconcile, workflow.Now(ctx).Add(machine.ReconcileEvery))
		if d.s.LookupFlag {
			d.startLookup(ctx)
		}
		d.onWake(ctx)
	default:
		d.onWake(ctx)
	}
}

// Plan is the planner's driver. The tracking issue workflow starts it with recheck_plan by signal-with-start.
func Plan(ctx workflow.Context) error {
	info := workflow.GetInfo(ctx)
	d := &driver{skeleton: !ForceLive && mode.FromNamespace(info.Namespace) == mode.Skeleton, id: info.WorkflowExecution.ID}
	d.s = machine.State{Tracker: strings.TrimPrefix(d.id, "plan/"), Stage: machine.Start}
	if err := workflow.SetQueryHandler(ctx, "state", func() (machine.State, error) { return d.s, nil }); err != nil {
		return err
	}
	recheck, clear := workflow.GetSignalChannel(ctx, "recheck_plan"), workflow.GetSignalChannel(ctx, "clear_incident")
	var first Recheck
	recheck.Receive(ctx, &first)
	seen := map[string]bool{first.ChangeID: true}
	start := machine.Event{Kind: machine.KStart, Skeleton: d.skeleton}
	if !d.skeleton {
		start.Owner = d.owner(ctx)
	}
	d.apply(ctx, start)
	for !d.stop && !slices.Contains([]machine.Stage{machine.NotOwned, machine.HandedBack, machine.Done}, d.s.Stage) {
		if len(d.pending) > 0 {
			e := d.pending[0]
			d.pending = d.pending[1:]
			d.apply(ctx, e)
			continue
		}
		sel := workflow.NewSelector(ctx)
		sel.AddReceive(ctx.Done(), func(workflow.ReceiveChannel, bool) { d.stop = true })
		sel.AddReceive(recheck, func(c workflow.ReceiveChannel, _ bool) {
			var r Recheck
			c.Receive(ctx, &r)
			if !seen[r.ChangeID] || r.ChangeID == "" { // rule 1: drop repeat IDs before Apply
				seen[r.ChangeID] = true
				d.onWake(ctx)
			}
		})
		sel.AddReceive(clear, func(c workflow.ReceiveChannel, _ bool) {
			var cl Clear
			c.Receive(ctx, &cl)
			actor := policy.Ref{Type: "Workflow", ID: cl.Actor} // T25: the authenticated incident actor
			ans := map[string]policy.Decision{"ReleaseHold": d.decide(ctx, actor, policy.ReleaseHold, policy.ReleaseHoldContext{Hold: "incident"})}
			d.apply(ctx, machine.Event{Kind: machine.KClearIncident, Key: cl.Key, Detector: cl.Pass, Answers: ans})
		})
		for _, t := range d.timers {
			sel.AddFuture(t.f, func(workflow.Future) { d.fire(ctx, t.name) })
		}
		d.results(ctx, sel)
		sel.Select(ctx)
	}
	return ctx.Err()
}

// results adds the live run futures: launch (T12, or rule 10 when uncertain), await (rule 10 on a timeout) and
// lookup (T12, T42 to T44).
func (d *driver) results(ctx workflow.Context, sel workflow.Selector) {
	key := d.s.RunKey
	add := func(f *workflow.Future, event func(error) machine.Event, out any) {
		if *f != nil {
			sel.AddFuture(*f, func(r workflow.Future) {
				*f = nil
				e := event(r.Get(ctx, out))
				e.RunKey = key
				d.apply(ctx, e)
			})
		}
	}
	var launched runs.Launched
	add(&d.launch, func(err error) machine.Event {
		if err != nil {
			return machine.Event{Kind: machine.KLaunchResult, Launch: "uncertain"}
		}
		d.runID = launched.ID
		return machine.Event{Kind: machine.KLaunchResult, Launch: "started"}
	}, &launched)
	add(&d.await, func(err error) machine.Event { return machine.Event{Kind: machine.KRunResult, Timeout: err != nil} }, nil)
	var found activities.Found
	add(&d.lookup, func(err error) machine.Event {
		if err != nil || found.State == "" {
			found.State = "unknown"
		}
		d.runID = cmp.Or(found.ID, d.runID)
		return machine.Event{Kind: machine.KLookupResult, Lookup: found.State}
	}, &found)
}

func Register(w worker.Registry, a *activities.Activities) {
	w.RegisterWorkflowWithOptions(Plan, workflow.RegisterOptions{Name: "Plan"})
	a.Register(w)
}
