// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package signals

import (
	"context"
	"errors"
	"fmt"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/queues"
)

const (
	Attach            = "attach"
	LinkPR            = "link_pr"
	RecheckDependency = "recheck_dependency"
	RecheckChild      = "recheck_child"
	ContinueMoved     = "continue_moved_issue"
	RaiseIncident     = "raise_incident"
)

type Target struct {
	WorkflowID   string
	WorkflowType string
	StartArgs    any
	Signal       string
	Payload      any
	SenderID     string // sender's workflow ID, for the idempotency key
	SenderSeq    int    // sender's sequence number
}

// Key is the idempotency key: sender workflow ID, target ID, sender sequence number.
func (t Target) Key() string { return fmt.Sprintf("%s|%s|%d", t.SenderID, t.WorkflowID, t.SenderSeq) }

type Starter interface {
	SignalWithStart(ctx context.Context, t Target) error
}

// Request is one Temporal signal-with-start or signal. The dispatcher uses it too.
type Request struct {
	Target
	TaskQueue      string
	RequestID      string // idempotency key
	StartIfAbsent  bool   // false: plain signal
	AllowDuplicate bool   // reuse policy allow_duplicate
}

// Backend is the Temporal client. It is an interface because only the dispatcher and
// worker modules may import the SDK (the allowed-imports table).
type Backend interface {
	Send(ctx context.Context, r Request) error
}

// Default is set once by the worker or dispatcher at start-up.
var Default Backend

// SignalWithStart is the activity on the workflows-start queue.
func SignalWithStart(ctx context.Context, t Target) error {
	if Default == nil {
		return errors.New("signals: no backend set")
	}
	return Default.Send(ctx, Request{Target: t, TaskQueue: queues.Workflows, RequestID: t.Key(), StartIfAbsent: true, AllowDuplicate: true})
}
