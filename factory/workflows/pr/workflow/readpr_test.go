// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	ghclient "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github/client"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/pr/workflow"
)

// The real ReadPR, against a GitHub that answers for the PoC repo, takes a merged PR and a closed one to their end
// stages (S5 of the first live validation ended both in pr_fault).
func TestRealReadPRTakesMergedAndClosedToTheirEnds(t *testing.T) {
	const root = "/repos/tbhb-dev/factory-workflows-poc/pulls/"
	h := http.NewServeMux()
	pull := func(n, merged string) {
		h.HandleFunc(root+n, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"state":"closed","merged":` + merged + `,"updated_at":"2026-12-12T01:00:00Z","user":{"login":"ann"},
				"head":{"sha":"abc123456789","ref":"feature"},"base":{"ref":"main"},"labels":[]}`))
		})
		h.HandleFunc(root+n+"/files", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`[]`)) })
		h.HandleFunc(root+n+"/reviews", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	}
	pull("7", "true")
	pull("8", "false")
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	gh := ghclient.New(ghclient.Options{BaseURL: s.URL, StaticToken: "test"})

	for n, want := range map[string]string{"7": "merged", "8": "closed"} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		a := activities.New()
		a.Skip = []string{"ReadPR"}
		workflow.Register(env, a)
		a.RegisterShared(env)
		env.RegisterActivityWithOptions(gh.ReadPR, activity.RegisterOptions{Name: github.ReadPRName})
		env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: "pr/tbhb-dev/factory-workflows-poc/" + n})
		env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", opened) }, time.Second)
		env.RegisterDelayedCallback(func() { env.SignalWorkflow("github_event", merged) }, 2*time.Second)
		env.ExecuteWorkflow("PR")
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
			t.Fatalf("#%s: completed %v, err %v", n, env.IsWorkflowCompleted(), env.GetWorkflowError())
		}
		v, err := env.QueryWorkflow("state")
		if err != nil {
			t.Fatal(err)
		}
		var st struct{ Stage string }
		if err := v.Get(&st); err != nil || st.Stage != want {
			t.Errorf("#%s ended in %q (%v), want %q", n, st.Stage, err, want)
		}
	}
}
