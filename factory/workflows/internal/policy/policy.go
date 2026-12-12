// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package policy

import "context"

type Outcome string

const (
	Allow Outcome = "allow"
	Ask   Outcome = "ask"
	Deny  Outcome = "deny"
)

// Action is one constant per action in the policy vocabulary; the vocabulary is not in the brief.
type Action string

type Ref struct{ Type, ID string }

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
