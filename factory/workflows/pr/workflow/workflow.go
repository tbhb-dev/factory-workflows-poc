// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/events"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/mode"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ownership"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/queues"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/machine"
)

// ForceLive makes a test run in live mode: the test environment's namespace can't be set.
var ForceLive bool

// Signal is the dispatcher's github_event payload.
type Signal struct {
	Delivery, Kind, Action, Sender string
	Fields                         map[string]string
}

type driver struct {
	skeleton bool
	id       string
	ref      contracts.Ref
	seen     map[string]bool
}

var queueOf = map[string]string{
	"RecordEvent": queues.WorkflowsEvents, policy.DecideName: queues.WorkflowsPolicy, "ReadOwnership": queues.WorkflowsAPI,
	"RecordOwnership": queues.WorkflowsAPI, "TransferOwnership": queues.WorkflowsAPI, "SignalWithStart": queues.WorkflowsStart,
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

func (d *driver) refStr() string { return fmt.Sprintf("%s/%s#%d", d.ref.Owner, d.ref.Repo, d.ref.N) }

// event reads the snapshot (ReadPR) and builds the machine event for a signal.
func (d *driver) event(ctx workflow.Context, g Signal) machine.Event {
	var snap activities.Snap
	if err := d.call(ctx, "ReadPR", map[string]any{"Ref": d.refStr()}, &snap); err != nil {
		snap = activities.Snap{}
	}
	return machine.Event{Kind: machine.KGitHubEvent, Action: g.Action, Label: g.Fields["label"], Delivery: g.Delivery, Sender: g.Sender,
		Skeleton: d.skeleton, Snapshot: machine.Snapshot{Author: snap.Author, Labels: snap.Labels, Head: snap.Head,
			Merged: snap.Merged, Closed: snap.Closed, UpdatedAt: snap.UpdatedAt, LabelBy: snap.LabelBy}}
}

// gates are the decisions a candidate row names (machine rule 8 of the issue workflow, the same pattern).
// A Decide error is returned, not turned into a denial: the activity has already used its retries.
func (d *driver) gates(ctx workflow.Context, s machine.State, e *machine.Event) (err error) {
	e.Answers = map[string]policy.Decision{}
	ask := func(req policy.Request) {
		if err != nil {
			return
		}
		var dec policy.Decision
		if err = d.call(ctx, policy.DecideName, req, &dec); err == nil {
			e.Answers[string(req.Action)] = dec
		}
	}
	t := e
	if e.Kind == machine.KStart && e.Trigger != nil {
		t = e.Trigger
	}
	if s.Stage == machine.Start && !d.skeleton { // rule 1: a skeleton skips admission and the record
		var rec struct {
			Owner           string
			Share, BotShare int64
		}
		if err := d.call(ctx, "ReadOwnership", map[string]any{"Ref": d.refStr()}, &rec); err == nil {
			e.Record = rec.Owner
		}
		if e.Record == "" {
			kind := "person"
			if strings.HasSuffix(t.Snapshot.Author, "[bot]") {
				kind = "bot"
			}
			res := policy.Ref{Type: "PR", ID: d.refStr()}
			ask(policy.Request{Principal: policy.Ref{Type: "Workflow", ID: "pr"}, Action: policy.AdmitPR, Resource: res,
				Attrs: map[policy.Ref]map[string]any{res: {"author": t.Snapshot.Author, "author_kind": kind, "maker_family": "unknown"}},
				Context: policy.AdmitPRContext{
					Canary: policy.Canary{Bucket: int64(ownership.Bucket(d.refStr())), Share: rec.Share, BotShare: rec.BotShare},
					PR:     policy.PRFacts{Head: t.Snapshot.Head, CI: "pending", Labels: t.Snapshot.Labels}}})
		}
	}
	if t.Action == "labeled" && t.Label == machine.SkipLabel {
		res := policy.Ref{Type: "PR", ID: d.refStr()}
		ask(policy.Request{Principal: policy.Ref{Type: "Person", ID: t.Sender}, Action: policy.HandBack, Resource: res,
			Attrs:   map[policy.Ref]map[string]any{res: {"author": t.Snapshot.Author, "author_kind": "person", "maker_family": "unknown"}},
			Context: policy.HandBackContext{Trigger: "opt_out_label"}})
	}
	return err
}

func (d *driver) apply(ctx workflow.Context, s machine.State, e machine.Event) machine.State {
	if e.Trigger != nil {
		e.Snapshot, e.Skeleton = e.Trigger.Snapshot, d.skeleton
	}
	err := d.gates(ctx, s, &e)
	if e.Trigger != nil {
		e.Trigger.Answers = e.Answers
	}
	var ns machine.State
	var effs []machine.Effect
	if err == nil {
		ns, effs, err = machine.Apply(s, e)
	}
	if err != nil { // issue pattern: record pr_fault and hold incident. HandleFault is left for later.
		_ = d.call(ctx, "RecordEvent", events.Event{Kind: events.Fault("pr"), WorkflowID: d.id}, nil)
		ns = s
		ns.Holds = append(ns.Holds, machine.Incident)
		return ns
	}
	for _, f := range effs {
		d.exec(ctx, f)
	}
	return ns
}

func (d *driver) exec(ctx workflow.Context, f machine.Effect) {
	if machine.Writes[f.Op] && d.skeleton {
		return // rule 1: a write is a no-op in skeleton mode
	}
	switch f.Op {
	case machine.OpRecord:
		_ = d.call(ctx, "RecordEvent", events.Event{Kind: events.Kind(f.Arg), WorkflowID: d.id, RowID: f.Row,
			Data: map[string]any{"mode": modeName(d.skeleton)}}, nil)
	case machine.OpRecordOwnership:
		_ = d.call(ctx, "RecordOwnership", map[string]any{"Ref": d.refStr(), "Owner": f.Arg}, nil)
	case machine.OpTransferOwnership:
		_ = d.call(ctx, "TransferOwnership", map[string]any{"Ref": d.refStr(), "Owner": f.Arg}, nil)
	case machine.OpComment:
		_ = d.call(ctx, "CommentOnPR", map[string]any{"Ref": d.refStr(), "Key": f.Arg}, nil)
	case machine.OpSignalMain:
		_ = d.call(ctx, "SignalWithStart", map[string]any{"Target": "main/" + d.refStr()}, nil)
	}
	// OpReportEnd waits for the owner's signal path (SignalExternalWorkflow), left for later; OpEnd ends the loop.
}

func modeName(skeleton bool) string {
	if skeleton {
		return string(mode.Skeleton)
	}
	return string(mode.Live)
}

func prRef(id string) contracts.Ref { // pr/<owner>/<repo>/<n>
	p := strings.Split(id, "/")
	if len(p) != 4 {
		return contracts.Ref{}
	}
	n, _ := strconv.Atoi(p[3])
	return contracts.Ref{Owner: p[1], Repo: p[2], N: n}
}

func ended(s machine.Stage) bool {
	switch s {
	case machine.Merged, machine.Closed, machine.Failed, machine.HandedBack, machine.NotOwned:
		return true
	}
	return false
}

// PR is the skeleton driver. It reads its mode once; a signal-with-start gives it its first github_event,
// which is the start's trigger.
func PR(ctx workflow.Context) error {
	info := workflow.GetInfo(ctx)
	d := &driver{id: info.WorkflowExecution.ID, ref: prRef(info.WorkflowExecution.ID), seen: map[string]bool{}}
	d.skeleton = !ForceLive && mode.FromNamespace(info.Namespace) == mode.Skeleton
	ch := workflow.GetSignalChannel(ctx, "github_event")
	s := machine.State{PR: d.ref, Stage: machine.Start}
	// The UI (factory/ui) reads the machine state through this query. A query writes no history, so it does not change replay.
	if err := workflow.SetQueryHandler(ctx, "state", func() (machine.State, error) { return s, nil }); err != nil {
		return err
	}
	var first Signal
	ch.Receive(ctx, &first)
	d.seen[first.Delivery] = true
	trig := d.event(ctx, first)
	s = d.apply(ctx, s,
		machine.Event{Kind: machine.KStart, Trigger: &trig, Delivery: first.Delivery, Sender: first.Sender})
	for !ended(s.Stage) {
		var g Signal
		ch.Receive(ctx, &g)
		if g.Delivery != "" && d.seen[g.Delivery] { // a repeated delivery changes nothing
			continue
		}
		d.seen[g.Delivery] = true
		s = d.apply(ctx, s, d.event(ctx, g))
	}
	return nil
}

func Register(w worker.Registry, a *activities.Activities) {
	w.RegisterWorkflowWithOptions(PR, workflow.RegisterOptions{Name: "PR"})
	a.Register(w)
}
