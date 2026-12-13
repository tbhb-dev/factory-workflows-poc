// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/events"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/mode"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ownership"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/queues"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/machine"
)

// ForceLive makes a test run in live mode: the test environment's namespace can't be set.
var ForceLive bool

// Signal is the dispatcher's github_event payload. The dispatcher doesn't send Readiness yet: the driver
// reads it from Fields["readiness"] ("Ready" or "removed"). See the PR's open questions.
// Status is the same kind of stand-in until ReadIssue returns the Status ID: a status_changed, which the
// dispatcher forwards only for a move to Todo, or Fields["todo"] == "true", means the issue has Todo.
type Signal struct {
	Delivery, Kind, Action, Sender string
	Fields                         map[string]string
}

func (g Signal) event() machine.Event {
	e := machine.Event{Kind: machine.KGitHubEvent, Action: g.Action, Delivery: g.Delivery, Sender: g.Sender, Readiness: g.Fields["readiness"]}
	e.Gate.Pass = true // CheckReadyGate stub
	return e
}

type driver struct {
	todo     bool // Todo, as the last signal showed it (rule 19's read, until ReadIssue has the Status)
	ready    bool // Readiness is Ready, the same way
	skeleton bool
	id       string
	child    workflow.ChildWorkflowFuture
	cancel   workflow.CancelFunc
}

// writes are the effects that skeleton mode turns into no-ops (rule 2).
var writes = map[string]bool{machine.OpSetStatus: true, machine.OpAllocateBuild: true, machine.OpRecordBuildResult: true, machine.OpRunClosureChecks: true}

var queueOf = map[string]string{
	"RecordEvent": queues.WorkflowsEvents, policy.DecideName: queues.WorkflowsPolicy, "CheckBody": queues.WorkflowsChecks,
	"CheckReadyGate": queues.WorkflowsChecks, "RunClosureChecks": queues.WorkflowsChecks, "ReadEdges": queues.WorkflowsAPI,
	"SetIssueStatus": queues.WorkflowsGitHub, "AllocateBuild": queues.WorkflowsAPI, "RecordBuildResult": queues.WorkflowsAPI,
	"ReadOwnership": queues.WorkflowsAPI, "ReadPlanRecord": queues.WorkflowsAPI, "StorePlanResult": queues.WorkflowsAPI,
	"SignalWithStart": queues.WorkflowsStart,
}

var opActivity = map[string]string{
	machine.OpSetStatus: "SetIssueStatus", machine.OpAllocateBuild: "AllocateBuild", machine.OpRecordBuildResult: "RecordBuildResult",
	machine.OpRunClosureChecks: "RunClosureChecks", machine.OpReadEdges: "ReadEdges", machine.OpCheckBody: "CheckBody",
}

func (d *driver) call(ctx workflow.Context, name string, in, out any) error {
	q := queueOf[name]
	if q == "" {
		q = queues.WorkflowsGitHub
	}
	o := workflow.ActivityOptions{TaskQueue: q, StartToCloseTimeout: time.Minute, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3}}
	if name == policy.DecideName { // policy/overview.md: 10 s, 2 min, the read retry
		o.StartToCloseTimeout, o.ScheduleToCloseTimeout = 10*time.Second, 2*time.Minute
	}
	ctx = workflow.WithActivityOptions(ctx, o)
	return workflow.ExecuteActivity(ctx, name, in).Get(ctx, out)
}

// request builds the gate's policy request. The skeleton has no ReadIssue yet, so the issue type is Feature.
func (d *driver) request(gate string, e machine.Event) policy.Request {
	ref := d.ref()
	res := policy.Ref{Type: "Issue", ID: ref}
	r := policy.Request{Action: policy.Action(gate), Resource: res,
		Attrs: map[policy.Ref]map[string]any{res: {"type": "Feature"}}}
	switch gate {
	case "SetReady":
		r.Principal = policy.Ref{Type: "Person", ID: e.Sender}
		r.Context = policy.SetReadyContext{ReadyGateOK: e.Gate.Pass}
	default: // StartBuild
		r.Principal = policy.Ref{Type: "Workflow", ID: "issue"}
		r.Context = policy.StartBuildContext{BuildReason: "first", ReadyGateOK: e.Gate.Pass}
	}
	return r
}

func (d *driver) ref() string {
	r := issueRef(d.id)
	return fmt.Sprintf("%s/%s#%d", r.Owner, r.Repo, r.N)
}

// snapshot is the stand-in for ReadIssue: what the signals have shown of Todo and Readiness so far.
func (d *driver) snapshot(g Signal) machine.Snapshot {
	d.todo = d.todo || g.Action == "status_changed" || g.Fields["todo"] == "true"
	switch g.Fields["readiness"] {
	case "Ready":
		d.ready = true
	case "removed":
		d.ready = false
	}
	snap := machine.Snapshot{State: "open", Todo: d.todo}
	if d.ready {
		snap.Readiness = "Ready"
	}
	return snap
}

func (d *driver) apply(ctx workflow.Context, s machine.State, e machine.Event) machine.State {
	e.Answers = map[string]policy.Decision{}
	var err error
	for g := machine.Gates(s, e); g != ""; g = machine.Gates(s, e) { // the row first, then its gates
		var dec policy.Decision
		// An error here is a fault, not a denial: the activity has already used its retries.
		if err = d.call(ctx, policy.DecideName, d.request(g, e), &dec); err != nil {
			break
		}
		e.Answers[g] = dec
	}
	if e.Trigger != nil {
		e.Trigger.Gate.Pass = true
	}
	var ns machine.State
	var effs []machine.Effect
	if err == nil {
		ns, effs, err = machine.Apply(s, e)
	}
	if err != nil { // rule 7: record issue_fault and take hold incident. HandleFault is left for later.
		_ = d.call(ctx, "RecordEvent", events.Event{Kind: events.Fault("issue"), WorkflowID: d.id}, nil)
		ns = s
		ns.Holds = append(ns.Holds, machine.Incident)
		ns.Resume = s.Stage
		return ns
	}
	for _, f := range effs {
		d.exec(ctx, f)
	}
	return ns
}

func (d *driver) exec(ctx workflow.Context, f machine.Effect) {
	switch f.Op {
	case machine.OpRecord:
		_ = d.call(ctx, "RecordEvent", events.Event{Kind: events.Kind(f.Arg), WorkflowID: d.id, RowID: f.Row}, nil)
	case machine.OpStartChild:
		cctx, cancel := workflow.WithCancel(ctx)
		d.cancel = cancel
		cctx = workflow.WithChildOptions(cctx, workflow.ChildWorkflowOptions{WorkflowID: f.Arg, TaskQueue: queues.Workflows})
		d.child = workflow.ExecuteChildWorkflow(cctx, "Build", contracts.BuildInput{Version: 1, Issue: issueRef(d.id)})
	case machine.OpCancelChild:
		if d.cancel != nil {
			d.cancel()
		}
		d.child = nil
	case machine.OpEnd:
	default:
		if writes[f.Op] && d.skeleton {
			return // rule 2: a write or launch is a no-op in skeleton mode
		}
		var in any = map[string]any{"workflow": d.id}
		if f.Op == machine.OpSetStatus { // the real SetIssueStatus needs the issue and the Status
			in = github.StatusInput{Ref: d.ref(), Status: f.Arg}
		}
		if name := opActivity[f.Op]; name != "" {
			_ = d.call(ctx, name, in, nil)
		}
	}
}

// planChange is the receiver of the planner's request_plan_change (machine.ReceivePlanChange). It reads the
// target and any stored result, stores a refusal by key, and replies plan_receipt to the sender. It reports
// whether the workflow exits: a closed or loop-owned target replies and ends instead of a silent T1 or rule 1 end.
func (d *driver) planChange(ctx workflow.Context, r machine.PlanRequest) bool {
	var snap github.IssueSnapshot
	var own ownership.Record
	var stored machine.PlanRecord
	_ = d.call(ctx, github.ReadIssueName, github.ReadInput{Ref: d.ref()}, &snap)
	_ = d.call(ctx, "ReadOwnership", d.id, &own)
	if err := d.call(ctx, "ReadPlanRecord", r.Key, &stored); err != nil {
		return false // no reply without the stored result; the planner retries by key
	}
	t := machine.PlanTarget{Closed: snap.State == "closed", LoopOwned: own.Owner == ownership.Loop}
	reply, store, execute := machine.ReceivePlanChange(r, t, stored)
	if execute { // TODO(part-issue-contract-gaps.md): neon B5.3, the acceptance row for an open target
		_ = d.call(ctx, "RecordEvent", events.Event{Kind: "plan_change_deferred", WorkflowID: d.id}, nil)
		return false
	}
	if store && !d.skeleton {
		if err := d.call(ctx, "StorePlanResult", reply, nil); err != nil {
			return false // the refusal must be stored before the reply
		}
	}
	_ = d.call(ctx, "SignalWithStart", signals.Target{WorkflowID: r.Sender, WorkflowType: "Plan", Signal: "plan_receipt",
		Payload: reply, SenderID: d.id}, nil)
	return t.Closed || t.LoopOwned
}

func issueRef(id string) contracts.Ref { // issue/<owner>/<repo>/<n>
	p := strings.Split(id, "/")
	if len(p) != 4 {
		return contracts.Ref{}
	}
	n, _ := strconv.Atoi(p[3])
	return contracts.Ref{Owner: p[1], Repo: p[2], N: n}
}

// Issue is the walking skeleton's driver. A signal-with-start gives it its first github_event, which is the
// start's trigger (rule 11).
func Issue(ctx workflow.Context) error {
	info := workflow.GetInfo(ctx)
	d := &driver{skeleton: !ForceLive && mode.FromNamespace(info.Namespace) == mode.Skeleton, id: info.WorkflowExecution.ID}
	ch := workflow.GetSignalChannel(ctx, "github_event")
	s := machine.State{Issue: issueRef(d.id), Stage: machine.Start}
	// The UI (factory/ui) reads the machine state through this query. A query writes no history, so it does not change replay.
	if err := workflow.SetQueryHandler(ctx, "state", func() (machine.State, error) { return s, nil }); err != nil {
		return err
	}
	reqs := workflow.GetSignalChannel(ctx, "request_plan_change")
	var first Signal
	for got, exit := false, false; !got; {
		sel := workflow.NewSelector(ctx)
		sel.AddReceive(ch, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, &first); got = true })
		sel.AddReceive(reqs, func(c workflow.ReceiveChannel, _ bool) {
			var r machine.PlanRequest
			c.Receive(ctx, &r)
			exit = d.planChange(ctx, r)
		})
		if sel.Select(ctx); exit {
			return nil
		}
	}
	seen := map[string]bool{first.Delivery: true}
	trig := first.event()
	start := machine.Event{Kind: machine.KStart, Trigger: &trig, Delivery: first.Delivery, Sender: first.Sender,
		Snapshot: d.snapshot(first), Gate: trig.Gate}
	// Skeleton: the snapshot comes from the trigger, with no ReadIssue (the stub has nothing real to read).
	s = d.apply(ctx, s, start)

	for s.Stage != machine.Closed {
		sel := workflow.NewSelector(ctx)
		sel.AddReceive(ch, func(c workflow.ReceiveChannel, _ bool) {
			var g Signal
			c.Receive(ctx, &g)
			if g.Delivery != "" && seen[g.Delivery] { // a repeated delivery changes nothing
				return
			}
			seen[g.Delivery] = true
			e := g.event()
			e.Snapshot = d.snapshot(g)
			s = d.apply(ctx, s, e)
		})
		sel.AddReceive(reqs, func(c workflow.ReceiveChannel, _ bool) {
			var r machine.PlanRequest
			c.Receive(ctx, &r)
			d.planChange(ctx, r) // replies; T35 and the other rows end a running issue, not the receiver
		})
		if d.child != nil {
			id := s.Child
			sel.AddFuture(d.child, func(f workflow.Future) {
				var r contracts.BuildResult
				e := machine.Event{Kind: machine.KChildEnded, ChildID: id}
				if err := f.Get(ctx, &r); err != nil {
					var ce *temporal.CanceledError
					if !errors.As(err, &ce) {
						e.Fault = err.Error()
					}
				}
				e.Result = r
				d.child = nil
				s = d.apply(ctx, s, e)
			})
		}
		sel.Select(ctx)
	}
	return nil
}

func Register(w worker.Registry, a *activities.Activities) {
	w.RegisterWorkflowWithOptions(Issue, workflow.RegisterOptions{Name: "Issue"})
	a.Register(w)
}
