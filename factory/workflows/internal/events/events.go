// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package events

import "context"

type Kind string

const (
	BreakerOpened  Kind = "breaker_opened"
	BreakerProbed  Kind = "breaker_probed"
	BreakerClosed  Kind = "breaker_closed"
	IncidentRaised Kind = "incident_raised"
)

// Entity kinds are "<entity>_decided" and so on.
func Decided(entity string) Kind    { return Kind(entity + "_decided") }
func ChildEnded(entity string) Kind { return Kind(entity + "_child_ended") }
func Ended(entity string) Kind      { return Kind(entity + "_ended") }
func Fault(entity string) Kind      { return Kind(entity + "_fault") }

type Event struct {
	Kind          Kind
	WorkflowID    string
	RowID         string
	Seq           int
	CorrelationID string
	Data          map[string]any
}

type Recorder interface {
	RecordEvent(ctx context.Context, e Event) error
}
