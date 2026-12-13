// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package activities

import (
	"context"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
)

// Names lists the planner-only activities in plan/activities.md. The shared ones (Decide, ReadOwnership,
// RecordOwnership, TransferOwnership, RequestApproval, SignalWithStart, RecordEvent, LaunchRun, AwaitRun and
// CheckRunOutput) are registered by the issue, build and PR packages, and a real worker panics on a duplicate.
var Names = []string{"ReadPlan", "ReadCapacity", "ReadPlanRecord", "SavePlanRecord", "ClaimPool", "EnsureMilestone",
	"LookupRun", "CancelRun", "CheckBrief"}

// Owner is ReadOwnership's planner answer: owner and version, or absent.
type Owner struct {
	Owner   string // workflow or loop
	Version int
	Found   bool
}

// Lookup is LookupRun's input: the pool and attempt, with the run key they make.
type Lookup struct {
	Pool    string
	Attempt int
	Key     string
}

// Found is LookupRun's answer: live, ended, absent (definitive) or unknown, with the run service's ID when found.
// The stub's zero answer is unknown.
type Found struct{ State, ID string }

// Activities registers the stubs. Each returns its zero answer; LookupRun's is unknown.
type Activities struct{}

func New() *Activities { return &Activities{} }

func (a *Activities) Register(w worker.Registry) {
	for _, n := range Names {
		w.RegisterActivityWithOptions(func(context.Context, any) (map[string]any, error) {
			if n == "LookupRun" {
				return map[string]any{"State": "unknown"}, nil
			}
			return map[string]any{}, nil
		}, activity.RegisterOptions{Name: n})
	}
}
