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

// Names lists every activity in issue/activities.md. Each is a stub that returns success and counts the call.
var Names = []string{
	"ReadIssue", "ReadSubIssues", "ReadDependencies", "ReadLinkedPRs", "ReadEdges", "ReadIssueRecord", "ReadDependents",
	"ReadOwnership", "CheckBody", "CheckReadyGate", "RunClosureChecks", "Decide", "SetIssueStatus",
	"SetReadiness", "CommentOnIssue", "CreateIssue", "CreateSubIssues", "CloseIssue", "ReopenIssue", "AllocateBuild",
	"RecordBuildResult", "WriteEdges", "RecordOwnership", "TransferOwnership", "SignalWithStart", "RecordEvent",
	"LaunchRun", "AwaitRun", "CheckRunOutput", "StorePlanResult",
}

// Classes the skeleton's acceptance test counts. Nothing here leaves the process.
var (
	GitHubWrites = []string{"SetIssueStatus", "SetReadiness", "CommentOnIssue", "CreateIssue", "CreateSubIssues", "CloseIssue", "ReopenIssue"}
	APIWrites    = []string{"AllocateBuild", "RecordBuildResult", "WriteEdges", "StorePlanResult"}
	Launches     = []string{"LaunchRun"}
	Ownership    = []string{"RecordOwnership", "TransferOwnership"}
)

// Activities holds the call counters the tests read.
type Activities struct {
	// RealDecide leaves the name "Decide" to the policy engine, which the worker main registers.
	RealDecide bool
	// Skip lists names that the worker main registers as real activities, so the stub doesn't.
	Skip   []string
	mu     sync.Mutex
	calls  map[string]int
	events map[string]int // RecordEvent calls by event kind
}

func New() *Activities { return &Activities{calls: map[string]int{}, events: map[string]int{}} }

func (a *Activities) Calls(name string) int  { a.mu.Lock(); defer a.mu.Unlock(); return a.calls[name] }
func (a *Activities) Events(kind string) int { a.mu.Lock(); defer a.mu.Unlock(); return a.events[kind] }

// Sum adds the counters of every name in the list.
func (a *Activities) Sum(lists ...[]string) (n int) {
	for _, l := range lists {
		for _, name := range l {
			n += a.Calls(name)
		}
	}
	return n
}

// decision has the shape of policy.Decision, which an activities package may not import.
type decision struct{ Outcome string }

type pass struct{ Pass bool }

func (a *Activities) stub(name string) func(context.Context, any) (any, error) {
	return func(_ context.Context, in any) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.calls[name]++
		switch name {
		case "Decide": // tests only: the worker main registers the engine
			return decision{Outcome: "allow"}, nil
		case "CheckBody", "CheckReadyGate":
			return pass{Pass: true}, nil
		case "RecordEvent":
			if m, ok := in.(map[string]any); ok {
				if k, ok := m["Kind"].(string); ok {
					a.events[k]++
				}
			}
		}
		return map[string]any{"ok": true}, nil
	}
}

// Register registers the stubs. Names that the build also uses are registered here only.
func (a *Activities) Register(w worker.Registry) {
	for _, n := range Names {
		if (n == "Decide" && a.RealDecide) || slices.Contains(a.Skip, n) {
			continue
		}
		w.RegisterActivityWithOptions(a.stub(n), activity.RegisterOptions{Name: n})
	}
}
