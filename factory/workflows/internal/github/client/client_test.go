// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
)

// Recorded-shape responses for tbhb-dev/factory-workflows-poc, trimmed to the fields the reads use. No live run
// had App credentials, so these stand in for the live reads.
const (
	issueJSON = `{"state":"open","state_reason":null,"body":"hello","updated_at":"2026-12-12T00:00:00Z","type":{"name":"Feature"}}`
	prJSON    = `{"state":"open","draft":false,"merged":false,"updated_at":"2026-12-12T00:00:00Z","user":{"login":"tbhb-dev-renovate[bot]"},
		"head":{"sha":"abc123","ref":"renovate/x"},"base":{"ref":"main"},"labels":[{"name":"skip_workflow"}]}`
	filesJSON    = `[{"filename":"go.sum"},{"filename":"go.mod"}]`
	timelineJSON = `[{"event":"labeled","actor":{"login":"ann"},"label":{"name":"skip_workflow"}}]`
)

func server(t *testing.T, hits *atomic.Int32) *Client {
	t.Helper()
	h := http.NewServeMux()
	serve := func(path, tag, body string) {
		h.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			if tag != "" && r.Header.Get("If-None-Match") == tag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", tag)
			_, _ = w.Write([]byte(body))
		})
	}
	serve("/repos/tbhb-dev/factory-workflows-poc/issues/5", `"i1"`, issueJSON)
	serve("/repos/tbhb-dev/factory-workflows-poc/pulls/7", `"p1"`, prJSON)
	serve("/repos/tbhb-dev/factory-workflows-poc/pulls/7/files", "", filesJSON)
	serve("/repos/tbhb-dev/factory-workflows-poc/issues/7/timeline", "", timelineJSON)
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return New(Options{BaseURL: s.URL, StaticToken: "test"})
}

func TestReadIssue(t *testing.T) {
	var hits atomic.Int32
	c := server(t, &hits)
	a, err := c.ReadIssue(context.Background(), github.ReadInput{Ref: Repo + "#5"})
	if err != nil {
		t.Fatal(err)
	}
	if a.State != "open" || a.Type != "Feature" || a.ETag != `"i1"` || len(a.BodyRevision) != 12 {
		t.Errorf("snapshot = %+v", a)
	}
	b, err := c.ReadIssue(context.Background(), github.ReadInput{Ref: Repo + "#5"}) // 304: the cached snapshot
	if err != nil || b != a {
		t.Errorf("second read = %+v, %v; want the cached %+v", b, err, a)
	}
}

func TestReadPR(t *testing.T) {
	var hits atomic.Int32
	c := server(t, &hits)
	a, err := c.ReadPR(context.Background(), github.ReadInput{Ref: Repo + "#7"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Author != "tbhb-dev-renovate[bot]" || a.AuthorKind != "bot" || a.Head != "abc123" || a.LabelBy != "ann" ||
		!slices.Equal(a.Labels, []string{"skip_workflow"}) || !slices.Equal(a.Changed, []string{"go.sum", "go.mod"}) {
		t.Errorf("snapshot = %+v", a)
	}
	before := hits.Load()
	b, err := c.ReadPR(context.Background(), github.ReadInput{Ref: Repo + "#7"})
	if err != nil || !slices.Equal(b.Changed, a.Changed) || b.Head != a.Head {
		t.Errorf("second read = %+v, %v", b, err)
	}
	if n := hits.Load() - before; n != 1 {
		t.Errorf("a 304 read made %d requests, want 1", n)
	}
}

func TestOtherRepoRefused(t *testing.T) {
	var hits atomic.Int32
	c := server(t, &hits)
	if _, err := c.ReadPR(context.Background(), github.ReadInput{Ref: "tbhb-dev/other#7"}); err == nil || hits.Load() != 0 {
		t.Errorf("err = %v, hits = %d; want a refusal before any request", err, hits.Load())
	}
}

func TestDefaultTargetIsThePoCRepo(t *testing.T) {
	if Repo != "tbhb-dev/factory-workflows-poc" {
		t.Errorf("Repo = %q", Repo)
	}
	if got := New(Options{StaticToken: "test"}).o.Repo; got != "tbhb-dev/factory-workflows-poc" {
		t.Errorf("default client target = %q", got)
	}
}

func TestOldTestRepoIsRefused(t *testing.T) {
	var hits atomic.Int32
	c := server(t, &hits)
	if _, err := c.ReadIssue(context.Background(), github.ReadInput{Ref: "tbhb-dev/tbhbdev-testing#5"}); err == nil {
		t.Error("a reference in tbhbdev-testing was accepted")
	}
	if hits.Load() != 0 {
		t.Error("a request left for tbhbdev-testing")
	}
}
