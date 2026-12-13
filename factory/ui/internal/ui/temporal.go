// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package ui

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	commonpb "go.temporal.io/api/common/v1"
	enumspb "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	workflowpb "go.temporal.io/api/workflow/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
)

// maxRows bounds how many workflow rows one visibility query returns. maxEvents bounds a history.
const (
	maxRows   = 200
	maxEvents = 400
)

// Row is one workflow execution as visibility lists it. Stage is not a search attribute of the new
// workflows: the page fills it from the "state" query.
type Row struct {
	ID, Type, Status, Stage, RunID, Parent string
	Start, Close                           time.Time
}

// Event is one line of a workflow's history.
type Event struct {
	At         time.Time
	Type, Text string
}

// Source is everything the UI reads: Temporal visibility, queries and history. All of it is read-only.
type Source interface {
	List(ctx context.Context, query string) ([]Row, error)
	Describe(ctx context.Context, id string) (Row, error)
	// State is the answer of the workflow's "state" query, as JSON-shaped data.
	State(ctx context.Context, id string) (map[string]any, error)
	History(ctx context.Context, id string) ([]Event, error)
}

type temporalSource struct {
	c  client.Client
	ns string
}

// NewTemporalSource adapts a Temporal client to Source.
func NewTemporalSource(c client.Client, ns string) Source { return &temporalSource{c: c, ns: ns} }

func toRow(e *workflowpb.WorkflowExecutionInfo) Row {
	r := Row{
		ID:     e.GetExecution().GetWorkflowId(),
		RunID:  e.GetExecution().GetRunId(),
		Type:   e.GetType().GetName(),
		Status: strings.TrimPrefix(e.GetStatus().String(), "WORKFLOW_EXECUTION_STATUS_"),
		Parent: e.GetParentExecution().GetWorkflowId(),
	}
	if e.GetStartTime() != nil {
		r.Start = e.GetStartTime().AsTime()
	}
	if e.GetCloseTime() != nil {
		r.Close = e.GetCloseTime().AsTime()
	}
	return r
}

func (t *temporalSource) List(ctx context.Context, query string) ([]Row, error) {
	var rows []Row
	var token []byte
	for len(rows) < maxRows {
		resp, err := t.c.ListWorkflow(ctx, &workflowservice.ListWorkflowExecutionsRequest{
			Namespace: t.ns, Query: query, PageSize: 100, NextPageToken: token,
		})
		if err != nil {
			return nil, err
		}
		for _, e := range resp.GetExecutions() {
			rows = append(rows, toRow(e))
		}
		if token = resp.GetNextPageToken(); len(token) == 0 {
			break
		}
	}
	return rows, nil
}

func (t *temporalSource) Describe(ctx context.Context, id string) (Row, error) {
	resp, err := t.c.DescribeWorkflowExecution(ctx, id, "")
	if err != nil {
		return Row{}, err
	}
	return toRow(resp.GetWorkflowExecutionInfo()), nil
}

func (t *temporalSource) State(ctx context.Context, id string) (map[string]any, error) {
	v, err := t.c.QueryWorkflow(ctx, id, "", "state")
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := v.Get(&m); err != nil {
		return nil, err
	}
	return m, nil
}

func (t *temporalSource) History(ctx context.Context, id string) ([]Event, error) {
	it := t.c.GetWorkflowHistory(ctx, id, "", false, enumspb.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
	var out []Event
	for it.HasNext() && len(out) < maxEvents {
		ev, err := it.Next()
		if err != nil {
			return nil, err
		}
		if e, ok := toEvent(ev); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// toEvent keeps the history events that say what a workflow did: signals, activities, children and the end.
func toEvent(ev *historypb.HistoryEvent) (Event, bool) {
	e := Event{At: ev.GetEventTime().AsTime()}
	dc := converter.GetDefaultDataConverter()
	switch ev.GetEventType() {
	case enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED:
		a := ev.GetWorkflowExecutionSignaledEventAttributes()
		e.Type, e.Text = "signal", a.GetSignalName()+" "+payloads(dc, a.GetInput().GetPayloads())
	case enumspb.EVENT_TYPE_ACTIVITY_TASK_SCHEDULED:
		a := ev.GetActivityTaskScheduledEventAttributes()
		e.Type, e.Text = "activity", a.GetActivityType().GetName()+" scheduled on "+a.GetTaskQueue().GetName()
	case enumspb.EVENT_TYPE_ACTIVITY_TASK_COMPLETED:
		e.Type, e.Text = "activity", "completed"
	case enumspb.EVENT_TYPE_ACTIVITY_TASK_FAILED:
		e.Type, e.Text = "activity", "failed: "+ev.GetActivityTaskFailedEventAttributes().GetFailure().GetMessage()
	case enumspb.EVENT_TYPE_START_CHILD_WORKFLOW_EXECUTION_INITIATED:
		a := ev.GetStartChildWorkflowExecutionInitiatedEventAttributes()
		e.Type, e.Text = "child", a.GetWorkflowType().GetName()+" "+a.GetWorkflowId()+" started"
	case enumspb.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_COMPLETED:
		a := ev.GetChildWorkflowExecutionCompletedEventAttributes()
		e.Type, e.Text = "child", a.GetWorkflowExecution().GetWorkflowId()+" completed "+payloads(dc, a.GetResult().GetPayloads())
	case enumspb.EVENT_TYPE_CHILD_WORKFLOW_EXECUTION_FAILED:
		a := ev.GetChildWorkflowExecutionFailedEventAttributes()
		e.Type, e.Text = "child", a.GetWorkflowExecution().GetWorkflowId()+" failed: "+a.GetFailure().GetMessage()
	case enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_COMPLETED:
		e.Type, e.Text = "end", "completed "+payloads(dc, ev.GetWorkflowExecutionCompletedEventAttributes().GetResult().GetPayloads())
	case enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_FAILED:
		e.Type, e.Text = "end", "failed: "+ev.GetWorkflowExecutionFailedEventAttributes().GetFailure().GetMessage()
	default:
		return Event{}, false
	}
	return e, true
}

// payloads renders payloads as compact JSON text, "" when there are none.
func payloads(dc converter.DataConverter, ps []*commonpb.Payload) string {
	var parts []string
	for _, p := range ps {
		var v any
		if err := dc.FromPayload(p, &v); err != nil || v == nil {
			continue
		}
		b, _ := json.Marshal(v)
		parts = append(parts, string(b))
	}
	return strings.Join(parts, " ")
}
