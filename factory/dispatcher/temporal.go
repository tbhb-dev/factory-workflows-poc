// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"context"
	"errors"

	commonpb "go.temporal.io/api/common/v1"
	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	taskqueuepb "go.temporal.io/api/taskqueue/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
)

// TemporalBackend sends requests with the real Temporal client. The SDK has no public way to set a request ID
// on a signal, so it calls the workflow service directly: the server drops a repeated request ID, which is
// how a redelivered GitHub event stays one signal.
type TemporalBackend struct {
	C         client.Client
	Namespace string
}

func (t TemporalBackend) Send(ctx context.Context, r signals.Request) error {
	input, err := converter.GetDefaultDataConverter().ToPayloads(r.Payload)
	if err != nil {
		return err
	}
	if r.StartIfAbsent {
		reuse := enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE
		if r.AllowDuplicate {
			reuse = enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE
		}
		_, err = t.C.WorkflowService().SignalWithStartWorkflowExecution(ctx, &workflowservice.SignalWithStartWorkflowExecutionRequest{
			Namespace:                t.Namespace,
			RequestId:                r.RequestID,
			WorkflowId:               r.WorkflowID,
			WorkflowType:             &commonpb.WorkflowType{Name: r.WorkflowType},
			TaskQueue:                &taskqueuepb.TaskQueue{Name: r.TaskQueue, Kind: enums.TASK_QUEUE_KIND_NORMAL},
			SignalName:               r.Signal,
			SignalInput:              input,
			WorkflowIdReusePolicy:    reuse,
			WorkflowIdConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		})
	} else {
		_, err = t.C.WorkflowService().SignalWorkflowExecution(ctx, &workflowservice.SignalWorkflowExecutionRequest{
			Namespace:         t.Namespace,
			RequestId:         r.RequestID,
			WorkflowExecution: &commonpb.WorkflowExecution{WorkflowId: r.WorkflowID},
			SignalName:        r.Signal,
			Input:             input,
		})
	}
	return classify(err)
}

// classify maps Temporal answers onto part C's outcomes: done, parked or pending.
func classify(err error) error {
	var nf *serviceerror.NotFound
	var un *serviceerror.Unavailable
	var re *serviceerror.ResourceExhausted
	var ab *serviceerror.Aborted
	var in *serviceerror.Internal
	switch {
	case err == nil:
		return nil
	case errors.As(err, &nf):
		return ErrNotFound
	case errors.As(err, &un), errors.As(err, &re), errors.As(err, &ab), errors.As(err, &in),
		errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return errors.Join(ErrTransient, err)
	}
	return err
}
