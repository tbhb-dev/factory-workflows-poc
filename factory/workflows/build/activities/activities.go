// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package activities

import (
	"context"
	"slices"
	"sync"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
)

// Names lists the activities that only the build uses, as build/activities.md gives them. The shared ones
// (LaunchRun, AwaitRun, CheckRunOutput, SignalWithStart, Decide, RecordEvent) register once with the issue's stubs.
var Names = []string{"ListBuildPRs", "ReadPR", "UpdateBranchFromMain", "MarkPRReady", "ClosePR", "PostSizeOverride", "OpenPR"}

// Activities holds the call counters the tests read. Each stub returns success.
type Activities struct {
	// Skip lists names that the worker main registers as real activities, so the stub doesn't.
	Skip  []string
	mu    sync.Mutex
	calls map[string]int
}

func New() *Activities { return &Activities{calls: map[string]int{}} }

func (a *Activities) Calls(name string) int { a.mu.Lock(); defer a.mu.Unlock(); return a.calls[name] }

func (a *Activities) Register(w worker.Registry) {
	for _, n := range Names {
		if slices.Contains(a.Skip, n) {
			continue
		}
		w.RegisterActivityWithOptions(func(context.Context, any) (any, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.calls[n]++
			return map[string]any{"ok": true}, nil
		}, activity.RegisterOptions{Name: n})
	}
}
