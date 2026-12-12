// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflows

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/tbhb-dev/pr-workflow-spike/factory/loop-worker/internal/wf"
)

func pendingState(head string) wf.PRState {
	return wf.PRState{Number: 7, Open: true, HeadSHA: head, HeadRef: "agent/x", CI: "pending", MergeableState: "clean"}
}

func burstT() (t PRInput) {
	t = prInput()
	t.T.Debounce = 3 * time.Second
	t.T.CIWait = 6 * time.Hour
	t.T.Reconcile = 5 * time.Minute
	return t
}

func ev(i int, event, action, head string) wf.Event {
	return wf.Event{DeliveryID: fmt.Sprintf("d%d", i), Event: event, Action: action, Repo: "o/r", PR: 7, HeadSHA: head}
}

func TestQuietEvent(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    wf.Event
		head string
		want bool
	}{
		{"check run started", ev(1, "check_run", "created", "h1"), "h1", true},
		{"check run in progress", ev(1, "check_run", "in_progress", "h1"), "h1", true},
		{"workflow run requested", ev(1, "workflow_run", "requested", "h1"), "h1", true},
		{"check run completed", ev(1, "check_run", "completed", "h1"), "h1", false},
		{"rerun requested", ev(1, "check_run", "rerequested", "h1"), "h1", false},
		{"other head", ev(1, "check_run", "created", "h2"), "h1", false},
		{"nothing read yet", ev(1, "check_run", "created", "h1"), "", false},
		{"push", ev(1, "push", "", "h1"), "h1", false},
		{"pull request", ev(1, "pull_request", "synchronize", "h1"), "h1", false},
		{"queue ref", wf.Event{Event: "workflow_run", Action: "in_progress", HeadSHA: "h1", Branch: "gh-readonly-queue/main/pr-7-x"}, "h1", false},
	} {
		if got := quietEvent(tc.e, tc.head); got != tc.want {
			t.Errorf("%s: quietEvent = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// V2: events queued for one PR run one read.
func TestQueuedEventsRunOneRead(t *testing.T) {
	f := &fakeGH{}
	f.read = func(int) wf.PRState { return pendingState("h1") }
	env := newEnv(t, f)
	for i := 0; i < 50; i++ { // 50 completed checks inside 2 s, shorter than the debounce
		e := ev(i, "check_run", "completed", "h1")
		env.RegisterDelayedCallback(func() { env.SignalWorkflow(wf.SigEvent, e) }, 10*time.Second+time.Duration(i)*40*time.Millisecond)
	}
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, time.Minute)
	env.ExecuteWorkflow(PR, burstT())
	if f.n != 2 { // the first read, then one for the whole burst
		t.Fatalf("reads = %d, want 2", f.n)
	}
}

// Started-only events on the head just read do not read again, until the reconcile read; a completed one does.
func TestQuietEventsSkipTheRead(t *testing.T) {
	f := &fakeGH{}
	f.read = func(int) wf.PRState { return pendingState("h1") }
	env := newEnv(t, f)
	for i := 0; i < 100; i++ {
		e := ev(i, "check_run", []string{"created", "in_progress"}[i%2], "h1")
		env.RegisterDelayedCallback(func() { env.SignalWorkflow(wf.SigEvent, e) }, time.Duration(10+i*10)*time.Second)
	}
	done := ev(1000, "check_run", "completed", "h1")
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(wf.SigEvent, done) }, 20*time.Minute)
	env.RegisterDelayedCallback(func() { env.CancelWorkflow() }, 21*time.Minute)
	env.ExecuteWorkflow(PR, burstT())
	// 100 quiet events over ~17 minutes: reads at 0, then every 5 minutes (reconcile) at 5, 10, 15, then the completed one at 20.
	if f.n > 6 {
		t.Fatalf("reads = %d, want at most 6 (one per reconcile, one for the completed event)", f.n)
	}
	if f.n < 5 {
		t.Fatalf("reads = %d: the reconcile read must still happen", f.n)
	}
}

// V1 (regression): a refused ReadPR does not fail P and is not retried by the activity; P waits on its reconcile
// timer and the next read succeeds.
func TestBudgetRefusalWaitsAndRetries(t *testing.T) {
	var calls atomic.Int64
	f := &fakeGH{}
	f.read = func(n int) wf.PRState { return pendingState("h1") }
	env := newEnv(t, f)
	env.OnActivity(wf.ActReadPR, mock.Anything, mock.Anything, mock.Anything).Return(func(context.Context, string, int) (wf.PRState, error) {
		n := calls.Add(1)
		if n <= 2 { // the first two reads are refused, one call each
			return wf.PRState{}, temporal.NewNonRetryableApplicationError("request budget: ceiling", wf.ErrBudget, nil)
		}
		st := green("h1")
		st.Merged, st.Open = true, false
		return st, nil
	})
	env.ExecuteWorkflow(PR, burstT())
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("workflow: %v", env.GetWorkflowError())
	}
	if calls.Load() != 3 {
		t.Fatalf("read calls = %d, want 3", calls.Load())
	}
}

// AC2: a budget that refuses for an hour raises the platform fault class (the test above shows two refusals do not).
func TestBudgetRefusalForAnHourIsAPlatformFault(t *testing.T) {
	env := newEnv(t, &fakeGH{read: func(int) wf.PRState { return pendingState("h1") }})
	env.OnActivity(wf.ActReadPR, mock.Anything, mock.Anything, mock.Anything).Return(wf.PRState{}, temporal.NewNonRetryableApplicationError("request budget", wf.ErrBudget, nil))
	env.ExecuteWorkflow(PR, burstT())
	if err := env.GetWorkflowError(); err == nil || !strings.Contains(err.Error(), wf.ErrPlatformFault) {
		t.Fatalf("want a platform fault after an hour of refusals, got %v", err)
	}
}

// V1: a replayed burst of 1,400 deliveries over six PRs, with the budget refusing a stretch of reads in the
// middle, fails no workflow, and reads far less than once per delivery. Events come in clumps, as one CI job
// emits them.
func TestReplayedBurstFailsNoWorkflow(t *testing.T) {
	const prs, deliveries = 6, 1400
	var reads, refused atomic.Int64
	for p := 0; p < prs; p++ {
		var over atomic.Bool
		f := &fakeGH{}
		env := newEnv(t, f)
		env.OnActivity(wf.ActReadPR, mock.Anything, mock.Anything, mock.Anything).Return(func(context.Context, string, int) (wf.PRState, error) {
			n := reads.Add(1)
			if n > 60 && n <= 70 { // the budget is out for a stretch (a refusal is one read, not five attempts)
				refused.Add(1)
				return wf.PRState{}, temporal.NewNonRetryableApplicationError("request budget: ceiling", wf.ErrBudget, nil)
			}
			if over.Load() {
				st := green("h1")
				st.Merged, st.Open = true, false
				return st, nil
			}
			return pendingState("h1"), nil
		})
		per := deliveries / prs
		kinds := []struct{ event, action string }{
			{"check_run", "created"}, {"check_run", "in_progress"}, {"check_run", "completed"},
			{"workflow_run", "requested"}, {"workflow_run", "in_progress"}, {"workflow_run", "completed"},
			{"check_suite", "requested"}, {"check_suite", "completed"},
		}
		for i := 0; i < per; i++ {
			k := kinds[(i*7+p)%len(kinds)]
			e := ev(p*10000+i, k.event, k.action, "h1")
			env.RegisterDelayedCallback(func() { env.SignalWorkflow(wf.SigEvent, e) }, time.Duration(i/8)*40*time.Second+time.Duration(i%8)*150*time.Millisecond) // a CI job emits 8 events within 1.2 s; one job per 40 s
		}
		env.RegisterDelayedCallback(func() { over.Store(true); env.SignalWorkflow(wf.SigEvent, ev(99999, "check_suite", "completed", "h1")) }, 40*time.Minute)
		env.ExecuteWorkflow(PR, burstT())
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
			t.Fatalf("PR %d workflow failed: %v", p, env.GetWorkflowError())
		}
	}
	if refused.Load() == 0 {
		t.Fatal("the test never exercised a refusal")
	}
	if reads.Load() >= deliveries/4 {
		t.Fatalf("reads = %d for %d deliveries, want under a quarter", reads.Load(), deliveries)
	}
	t.Logf("%d deliveries, %d reads (%d refused and waited out)", deliveries, reads.Load(), refused.Load())
}

// A refused ReadReview in the fix path waits and reads again instead of failing P with ReviewUnreadable.
func TestBudgetRefusalOnReadReviewWaitsAndRetries(t *testing.T) {
	env := newEnv(t, &fakeGH{read: blockedPR})
	var reads int
	env.RegisterActivityWithOptions(func(context.Context, string, int, string) (string, error) {
		reads++
		if reads == 1 {
			return "", temporal.NewNonRetryableApplicationError("request budget: ceiling", wf.ErrBudget, nil)
		}
		return "rename Foo to Bar", nil
	}, activity.RegisterOptions{Name: wf.ActReadReview})
	var brief string
	env.OnWorkflow(Run, mock.Anything, mock.Anything).Return(func(_ workflow.Context, in RunWFInput) (wf.RunResult, error) {
		if in.Run.Profile == wf.ProfileFix {
			brief = in.Run.Brief
		}
		return wf.RunResult{Launched: true, OK: true}, nil
	})
	env.ExecuteWorkflow(PR, prInput())
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow: %v", err)
	}
	if reads < 2 || !strings.Contains(brief, "rename Foo to Bar") {
		t.Fatalf("reads = %d, brief = %q", reads, brief)
	}
}

// A ReadReview refused for an hour is a platform fault, not ReviewUnreadable.
func TestBudgetRefusalOnReadReviewForAnHourIsAPlatformFault(t *testing.T) {
	env := newEnv(t, &fakeGH{read: blockedPR})
	env.RegisterActivityWithOptions(func(context.Context, string, int, string) (string, error) {
		return "", temporal.NewNonRetryableApplicationError("request budget", wf.ErrBudget, nil)
	}, activity.RegisterOptions{Name: wf.ActReadReview})
	env.ExecuteWorkflow(PR, prInput())
	if err := env.GetWorkflowError(); err == nil || !strings.Contains(err.Error(), wf.ErrPlatformFault) || strings.Contains(err.Error(), "ReviewUnreadable") {
		t.Fatalf("want a platform fault, got %v", err)
	}
}
