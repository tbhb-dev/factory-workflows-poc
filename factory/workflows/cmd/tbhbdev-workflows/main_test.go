// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ownership"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy/engine"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	plmachine "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/machine"
	plworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/plan/workflow"
	pactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/activities"
	pworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/workflow"
)

const prRef = "o/r#7"

// onceRegistry fails the test when a name is registered twice. A real worker panics on that; the test
// environment does not, which is how a duplicate went unnoticed.
type onceRegistry struct {
	worker.Registry
	t    *testing.T
	seen map[string]bool
}

func (r *onceRegistry) RegisterActivityWithOptions(a any, o activity.RegisterOptions) {
	r.t.Helper()
	if r.seen[o.Name] {
		r.t.Errorf("activity %q registered twice", o.Name)
	}
	r.seen[o.Name] = true
	r.Registry.RegisterActivityWithOptions(a, o)
}

// runPR runs the PR workflow on the real engine, registered as the worker main does.
func runPR(t *testing.T, botShare int, snap pactivities.Snap, sigs ...pworkflow.Signal) *pactivities.Activities {
	t.Helper()
	pworkflow.ForceLive = true
	t.Cleanup(func() { pworkflow.ForceLive = false })
	eng, err := engine.New()
	if err != nil {
		t.Fatal(err)
	}
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	ia, ba, pa := iactivities.New(), bactivities.New(), pactivities.New()
	// The PR's stubs own the shared names, and the real engine owns Decide, so each name registers once. The SDK
	// panics on a duplicate in a real worker, but the test environment silently lets the last one win.
	ia.RealDecide, ia.Skip = true, pactivities.SharedNames
	ba.Skip = pactivities.SharedNames
	pa.BotShare, pa.RealDecide = botShare, true
	pa.SetPR(prRef, snap)
	reg := &onceRegistry{Registry: env, t: t, seen: map[string]bool{}}
	register(reg, ia, ba, pa, eng)
	pa.RegisterShared(reg) // the PR test's stubs of ReadPR, ReadOwnership and the rest
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "pr/o/r/7"})
	for i, s := range sigs {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", s) }, time.Duration(i+1)*time.Second)
	}
	env.ExecuteWorkflow("PR")
	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	return pa
}

var (
	opened = pworkflow.Signal{Delivery: "d1", Kind: "pull_request", Action: "opened", Sender: "x"}
	merged = pworkflow.Signal{Delivery: "d2", Kind: "pull_request", Action: "closed", Sender: "x"}
)

// TestAdmissionOnRealEngine is slice d's canary cases, answered by the Cedar policies.
func TestAdmissionOnRealEngine(t *testing.T) {
	bucket := ownership.Bucket(prRef)
	in, out := bucket+1, bucket // bot_share: the bucket is under in, not under out
	renovate := pactivities.Snap{Author: pactivities.RenovateBot, Merged: true, Closed: true}

	t.Run("renovate_in_share_takes_T1", func(t *testing.T) {
		a := runPR(t, in, renovate, opened, merged)
		if got := a.Owners(); !slices.Equal(got, []string{"workflow"}) {
			t.Errorf("RecordOwnership owners = %v, want [workflow]", got)
		}
	})
	for name, c := range map[string]struct {
		share int
		snap  pactivities.Snap
	}{
		"renovate_outside_share": {out, renovate},
		"other_author":           {in, pactivities.Snap{Author: "ann"}},
		"other_bot":              {in, pactivities.Snap{Author: "dependabot[bot]"}},
		"skip_workflow":          {in, pactivities.Snap{Author: pactivities.RenovateBot, Labels: []string{"skip_workflow"}}},
	} {
		t.Run("T2_"+name+"_records_loop", func(t *testing.T) {
			a := runPR(t, c.share, c.snap, opened)
			if got := a.Owners(); !slices.Equal(got, []string{"loop"}) {
				t.Errorf("RecordOwnership owners = %v, want [loop]", got)
			}
			if n := a.Sum(pactivities.GitHubWrites, pactivities.Launches); n != 0 {
				t.Errorf("writes and launches = %d, want 0", n)
			}
		})
	}
	t.Run("spike_app_pr_takes_T1_with_the_worker_s_bot_share", func(t *testing.T) {
		pa := pactivities.New()
		stepAside(iactivities.New(), bactivities.New(), pa)
		a := runPR(t, pa.BotShare, pactivities.Snap{Author: "tbhb-dev-factory-workflows-spike[bot]", Merged: true, Closed: true}, opened, merged)
		if got := a.Owners(); !slices.Equal(got, []string{"workflow"}) {
			t.Errorf("RecordOwnership owners = %v, want [workflow]", got)
		}
	})
	t.Run("duplicate_pr_opened_one_record", func(t *testing.T) {
		a := runPR(t, in, renovate, opened, opened, merged)
		if got := a.Owners(); !slices.Equal(got, []string{"workflow"}) {
			t.Errorf("RecordOwnership owners = %v, want one record", got)
		}
	})
}

func TestWorkerOptionsVersioning(t *testing.T) {
	if o := workerOptions("d", ""); o.DeploymentOptions.UseVersioning {
		t.Error("no build id must run unversioned")
	}
	o := workerOptions("d", "b-0123456789ab")
	v := o.DeploymentOptions
	if !v.UseVersioning || v.Version.DeploymentName != "d" || v.Version.BuildID != "b-0123456789ab" || v.DefaultVersioningBehavior != workflow.VersioningBehaviorPinned {
		t.Errorf("%+v", v)
	}
}

// A host configured only through SPIKE_APP_OP_REF (no key file) must get the real ReadPR and ReadIssue.
func TestGitHubClientLoadsKeyFromConnect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/vaults":
			_, _ = w.Write([]byte(`[{"id":"v1"}]`))
		case "/v1/vaults/v1/items":
			_, _ = w.Write([]byte(`[{"id":"i1"}]`))
		default:
			_, _ = w.Write([]byte(`{"fields":[{"label":"app_id","value":"42"},{"label":"private_key","value":"-----BEGIN RSA PRI` + `VATE KEY----- AAAA -----END RSA PRI` + `VATE KEY-----"}]}`))
		}
	}))
	defer srv.Close()
	tok := filepath.Join(t.TempDir(), "tok")
	if err := os.WriteFile(tok, []byte("t"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPIKE_CONNECT_TOKEN_FILE", tok)
	t.Setenv("SPIKE_CONNECT_ENDPOINTS", srv.URL)
	t.Setenv("SPIKE_APP_OP_REF", "v/i")
	t.Setenv("SPIKE_GITHUB_APP_ID", "")
	t.Setenv("SPIKE_GITHUB_APP_KEY_FILE", "")
	t.Setenv("SPIKE_GITHUB_INSTALLATION_ID", "7")
	if githubClient() == nil {
		t.Fatal("no client: ReadPR would stay a stub")
	}
}

// With the real activities on, every name still registers once: the stubs step aside, as main wires them.
func TestRealActivitiesRegisterEachNameOnce(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	ia, ba, pa := iactivities.New(), bactivities.New(), pactivities.New()
	ia.RealDecide, pa.RealDecide = true, true
	ia.Skip, ba.Skip = []string{"ReadIssue"}, []string{"ReadPR"} // main's real reads, registered after
	stepAside(ia, ba, pa)
	eng, err := engine.New()
	if err != nil {
		t.Fatal(err)
	}
	reg := &onceRegistry{Registry: env, t: t, seen: map[string]bool{}}
	register(reg, ia, ba, pa, eng)
	registerReal(reg, &bactivities.Real{}, &pactivities.Real{}, pa)
	for _, name := range append(append(bactivities.RealNames, pactivities.RealNames...), "ReadOwnership", "SignalWithStart") {
		if !reg.seen[name] {
			t.Errorf("%s was not registered", name)
		}
	}
	// The PR's stub answers ReadOwnership (the issue's would say {"ok":true}, which admits nothing), with this share.
	if pa.Share != 100 || pa.BotShare != 100 || !slices.Contains(ia.Skip, "ReadOwnership") {
		t.Errorf("share %d, bot share %d, issue skips %v", pa.Share, pa.BotShare, ia.Skip)
	}
}

// The issue's real GitHub writes take the names of their stubs, with and without the Work project's Status IDs.
func TestIssueRealWritesRegisterEachNameOnce(t *testing.T) {
	for _, status := range []bool{true, false} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		ia, ba, pa := iactivities.New(), bactivities.New(), pactivities.New()
		ia.RealDecide = true
		ireal := &iactivities.Real{Status: status}
		ia.Skip, ba.Skip = append([]string{"ReadIssue"}, ireal.Names()...), []string{"ReadPR"}
		eng, err := engine.New()
		if err != nil {
			t.Fatal(err)
		}
		reg := &onceRegistry{Registry: env, t: t, seen: map[string]bool{}}
		register(reg, ia, ba, pa, eng)
		ireal.Register(reg)
		for _, name := range []string{"SetReadiness", "CommentOnIssue", "CreateIssue", "CloseIssue"} {
			if !reg.seen[name] {
				t.Errorf("status=%v: %s was not registered", status, name)
			}
		}
		if status && len(ireal.Names()) != 3 || !status && slices.Contains(ireal.Names(), "SetIssueStatus") {
			t.Errorf("status=%v: names = %v", status, ireal.Names())
		}
	}
}

// TestPlanOnTheRealEngine runs a skeleton Plan registered as the worker main does, on the real policy engine. A
// bad goal mapping takes F3 and its hold (PLAN-R16); the incident workflow's clear passes ReleaseHold and T25
// lifts it (PLAN-R12); the next read launches under LaunchPlan, and the simulated launch is confirmed (T12).
func TestPlanOnTheRealEngine(t *testing.T) {
	t.Run("PLAN-R16/goal_reassigned_mapping_hold_then_PLAN-R12/authorized_clear", planOnTheRealEngine)
}

func planOnTheRealEngine(t *testing.T) {
	eng, err := engine.New()
	if err != nil {
		t.Fatal(err)
	}
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	ia, ba, pa := iactivities.New(), bactivities.New(), pactivities.New()
	ia.RealDecide, ia.Skip, ba.Skip, pa.RealDecide = true, pactivities.SharedNames, pactivities.SharedNames, true
	reg := &onceRegistry{Registry: env, t: t, seen: map[string]bool{}}
	register(reg, ia, ba, pa, eng)
	pa.RegisterShared(reg)
	read := func(goals []string) map[string]any {
		r := plmachine.Read{Issues: map[string]plmachine.Issue{"x": {ID: "x", Type: "Task"}},
			Plans: []plmachine.Plan{{ID: "P1", Slug: "p", Priority: 1, Lifecycle: "active", Links: []string{"x"}}},
			Goals: []plmachine.Goal{{ID: "G1", Rank: 1, Plans: goals}}}
		var m map[string]any
		b, _ := json.Marshal(r)
		_ = json.Unmarshal(b, &m)
		return m
	}
	env.OnActivity("ReadPlan", mock.Anything, mock.Anything).Return(read(nil), nil).Once()
	env.OnActivity("ReadPlan", mock.Anything, mock.Anything).Return(read([]string{"P1"}), nil)
	env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "plan/I_1"})
	var held, after plmachine.State
	query := func(s *plmachine.State) {
		if v, err := env.QueryWorkflow("state"); err == nil {
			_ = v.Get(s)
		}
	}
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("recheck_plan", plworkflow.Recheck{Tracker: "I_1", ChangeID: "c1"}) }, time.Second)
	env.RegisterDelayedCallback(func() { query(&held) }, 2*time.Second)
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow("clear_incident", plworkflow.Clear{Actor: "incident", Key: "F3/goal_mapping/missing:P1", Pass: true})
	}, 3*time.Second)
	env.RegisterDelayedCallback(func() { query(&after) }, 4*time.Second)
	env.RegisterDelayedCallback(env.CancelWorkflow, 5*time.Second)
	env.ExecuteWorkflow("Plan")
	if len(held.Incidents) != 1 || held.Stage != plmachine.Paused {
		t.Errorf("PLAN-R16/goal_mapping_hold: %+v", held)
	}
	if len(after.Incidents) != 0 || after.Stage != plmachine.Planning || !after.Confirmed {
		t.Errorf("PLAN-R12/authorized_clear then launch: %+v", after)
	}
}
