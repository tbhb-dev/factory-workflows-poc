// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"context"
	"errors"

	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
)

// TemporalBackend sends requests with the real Temporal client.
type TemporalBackend struct{ C client.Client }

func (t TemporalBackend) Send(ctx context.Context, r signals.Request) error {
	var err error
	if r.StartIfAbsent {
		reuse := enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE
		if r.AllowDuplicate {
			reuse = enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE
		}
		_, err = t.C.SignalWithStartWorkflow(ctx, r.WorkflowID, r.Signal, r.Payload, client.StartWorkflowOptions{
			ID: r.WorkflowID, TaskQueue: r.TaskQueue,
			WorkflowIDReusePolicy:    reuse,
			WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
		}, r.WorkflowType)
	} else {
		err = t.C.SignalWorkflow(ctx, r.WorkflowID, "", r.Signal, r.Payload)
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
