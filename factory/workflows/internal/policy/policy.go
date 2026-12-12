// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package policy

import (
	"context"
	"fmt"
	"strings"
)

type Outcome string

const (
	Allow Outcome = "allow"
	Ask   Outcome = "ask"
	Deny  Outcome = "deny"
)

// Action names an action in the policy vocabulary; the constants are in contexts.go.
type Action string

type Ref struct{ Type, ID string }

// MarshalText writes "Type:ID", so a Ref can key the Attrs map in JSON.
func (r Ref) MarshalText() ([]byte, error) { return []byte(r.Type + ":" + r.ID), nil }

func (r *Ref) UnmarshalText(b []byte) error {
	t, id, ok := strings.Cut(string(b), ":")
	if !ok {
		return fmt.Errorf("policy: ref %q has no type", b)
	}
	r.Type, r.ID = t, id
	return nil
}

type Reason struct{ ID, Text string }

type Request struct {
	Principal Ref
	Action    Action
	Resource  Ref
	Attrs     map[Ref]map[string]any
	Approvers []string
	Context   any
	Changed   []string
}

type Decision struct {
	Outcome        Outcome
	AskRole        string
	ReviewTier     int
	ExcludeFamily  []string
	IndependentRun string
	Disposition    string
	Reasons        []Reason
	PathClasses    []string
	PolicyRev      string
}

// DecideName is the activity name workflows call.
const DecideName = "Decide"

// Decider is the Decide activity interface; the engine implements it.
type Decider interface {
	Decide(ctx context.Context, r Request) (Decision, error)
}
