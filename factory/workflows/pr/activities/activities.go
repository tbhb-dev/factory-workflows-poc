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

// OnlyNames are the activities of pr/activities.md that no other entity registers.
var OnlyNames = []string{"ClassifyEjection", "RequestApproval", "AddLabel", "RemoveLabel", "CommentOnPR",
	"PostTier0Approval", "PostApproval", "EnqueuePR", "RerunChecks", "PostReview"}

// SharedNames are the activities that the issue's or the build's stubs register too. The test env registers them here;
// the worker main leaves them to the issue's Activities.
var SharedNames = []string{"Decide", "ReadPR", "ClosePR", "ReadOwnership", "RecordOwnership", "TransferOwnership", "SignalWithStart", "RecordEvent",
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
	// Skip lists names that the worker main registers as real activities, so the stub doesn't.
	Skip []string
	// Share is the canary share, in percent, that the ReadOwnership stub returns.
	Share int
	// RealDecide leaves the name "Decide" to the policy engine, which a test or the worker main registers.
	RealDecide bool
	mu         sync.Mutex
	calls      map[string]int
	owners     []string // owner argument of each RecordOwnership call
	snaps      map[string]Snap
	BotShare   int // the bot_share that the ReadOwnership stub returns, in percent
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

func (a *Activities) stub(name string) func(context.Context, any) (any, error) {
	return func(_ context.Context, in any) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.calls[name]++
		m, _ := in.(map[string]any)
		switch name {
		case "Decide": // tests only: the real engine runs in the worker main's tests
			return decision{"allow"}, nil
		case "ReadPR":
			return a.snaps[fmt.Sprint(m["Ref"])], nil
		case "ReadOwnership":
			return map[string]any{"Owner": "", "Share": a.Share, "BotShare": a.BotShare}, nil
		case "RecordOwnership":
			a.owners = append(a.owners, fmt.Sprint(m["Owner"]))
		}
		return map[string]any{"ok": true}, nil
	}
}

func (a *Activities) register(w worker.Registry, names []string) {
	for _, n := range names {
		if (n == "Decide" && a.RealDecide) || slices.Contains(a.Skip, n) {
			continue
		}
		w.RegisterActivityWithOptions(a.stub(n), activity.RegisterOptions{Name: n})
	}
}

// Register is for the worker main.
func (a *Activities) Register(w worker.Registry) {
	a.register(w, OnlyNames)
}

// RegisterOnly registers the stubs of just these names, for a shared name that the worker main takes from the PR's
// stubs instead of the issue's.
func (a *Activities) RegisterOnly(w worker.Registry, names ...string) { a.register(w, names) }

// RegisterShared is for tests, where no issue Activities holds the shared names.
func (a *Activities) RegisterShared(w worker.Registry) { a.register(w, SharedNames) }
