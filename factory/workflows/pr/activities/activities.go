// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package activities

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
)

// RenovateBot is the one bot that the starting policy admit-pr-renovate admits.
const RenovateBot = "tbhb-dev-renovate[bot]"

// OnlyNames are the activities of pr/activities.md that no other entity registers. DecideName is the PR
// stub's own Decide: the issue's stub already holds the name "Decide" on the worker, and slice e replaces both.
var OnlyNames = []string{"ClassifyEjection", "RequestApproval", "AddLabel", "RemoveLabel", "CommentOnPR",
	"PostTier0Approval", "PostApproval", "EnqueuePR", "RerunChecks"}

const DecideName = "DecidePR"

// SharedNames are the activities that the issue's or the build's stubs register too. The test env registers them here;
// the worker main leaves them to the issue's Activities.
var SharedNames = []string{"ReadPR", "ClosePR", "ReadOwnership", "RecordOwnership", "TransferOwnership", "SignalWithStart", "RecordEvent",
	"LaunchRun", "AwaitRun", "CheckRunOutput"}

// Classes the tests count. Nothing here leaves the process.
var (
	GitHubWrites = []string{"AddLabel", "RemoveLabel", "CommentOnPR", "PostTier0Approval", "PostApproval", "EnqueuePR", "RerunChecks", "ClosePR"}
	Launches     = []string{"LaunchRun"}
	Ownership    = []string{"RecordOwnership", "TransferOwnership"}
	Signals      = []string{"SignalWithStart"}
)

// Snap is what the ReadPR stub returns for a PR; the test sets it with SetPR.
type Snap struct {
	Author             string
	Labels             []string
	Head               string
	Merged, Closed     bool
	LabelBy, UpdatedAt string
}

type Activities struct {
	mu       sync.Mutex
	calls    map[string]int
	owners   []string // owner argument of each RecordOwnership call
	snaps    map[string]Snap
	BotShare int // test-set share of the policy admit-pr-renovate, in percent
}

func New() *Activities { return &Activities{calls: map[string]int{}, snaps: map[string]Snap{}} }

func (a *Activities) SetPR(ref string, s Snap) { a.mu.Lock(); a.snaps[ref] = s; a.mu.Unlock() }
func (a *Activities) Calls(name string) int    { a.mu.Lock(); defer a.mu.Unlock(); return a.calls[name] }

// Owners returns the owner of each RecordOwnership call, in order.
func (a *Activities) Owners() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.owners...)
}

func (a *Activities) Sum(lists ...[]string) (n int) {
	for _, l := range lists {
		for _, name := range l {
			n += a.Calls(name)
		}
	}
	return n
}

type decision struct{ Outcome string }

// admitPR is the starting policies pr-opt-out and admit-pr-renovate: allow a Renovate PR whose bucket is under bot_share.
func (a *Activities) admitPR(in map[string]any) decision {
	c, _ := in["Context"].(map[string]any)
	bucket, _ := c["bucket"].(float64)
	if labels, _ := c["labels"].([]any); slices.Contains(labels, any("skip_workflow")) { // policy pr-opt-out
		return decision{"deny"}
	}
	if c["author"] == RenovateBot && int(bucket) < a.BotShare {
		return decision{"allow"}
	}
	return decision{"deny"}
}

func (a *Activities) stub(name string) func(context.Context, any) (any, error) {
	return func(_ context.Context, in any) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.calls[name]++
		m, _ := in.(map[string]any)
		switch name {
		case DecideName:
			if m["Action"] == "AdmitPR" {
				return a.admitPR(m), nil
			}
			return decision{"allow"}, nil // every other gate allows
		case "ReadPR":
			return a.snaps[fmt.Sprint(m["Ref"])], nil
		case "ReadOwnership":
			return map[string]any{"Owner": ""}, nil
		case "RecordOwnership":
			a.owners = append(a.owners, fmt.Sprint(m["Owner"]))
		}
		return map[string]any{"ok": true}, nil
	}
}

func (a *Activities) register(w worker.Registry, names []string) {
	for _, n := range names {
		w.RegisterActivityWithOptions(a.stub(n), activity.RegisterOptions{Name: n})
	}
}

// Register is for the worker main.
func (a *Activities) Register(w worker.Registry) {
	a.register(w, append([]string{DecideName}, OnlyNames...))
}

// RegisterShared is for tests, where no issue Activities holds the shared names.
func (a *Activities) RegisterShared(w worker.Registry) { a.register(w, SharedNames) }
