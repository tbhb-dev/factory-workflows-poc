// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package signals

import "context"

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
}

type Starter interface {
	SignalWithStart(ctx context.Context, t Target) error
}
