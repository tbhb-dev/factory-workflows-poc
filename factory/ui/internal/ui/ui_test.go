// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package ui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeSource struct {
	queries []string
	states  map[string]map[string]any
}

func (f *fakeSource) List(_ context.Context, q string) ([]Row, error) {
	f.queries = append(f.queries, q)
	at := time.Unix(0, 0)
	switch {
	case q == "WorkflowId STARTS_WITH 'issue/'":
		return []Row{{ID: "issue/o/r/5", Type: "Issue", Status: "RUNNING", Start: at}}, nil
	case q == "WorkflowId STARTS_WITH 'build/'":
		return []Row{{ID: "build/o/r/5/1", Type: "Build", Status: "COMPLETED", Start: at, Parent: "issue/o/r/5"}}, nil
	case q == "WorkflowId STARTS_WITH 'pr/'":
		return []Row{{ID: "pr/o/r/7", Type: "PR", Status: "RUNNING", Start: at}}, nil
	case q == "ParentWorkflowId = 'issue/o/r/5'":
		return []Row{{ID: "build/o/r/5/1", Type: "Build", Status: "COMPLETED", Start: at}}, nil
	}
	return nil, nil
}

func (f *fakeSource) Describe(_ context.Context, id string) (Row, error) {
	return Row{ID: id, Type: "Issue", Status: "RUNNING", RunID: "run-1", Start: time.Unix(0, 0)}, nil
}

func (f *fakeSource) State(_ context.Context, id string) (map[string]any, error) {
	if s, ok := f.states[id]; ok {
		return s, nil
	}
	return nil, errors.New("no state")
}

func (f *fakeSource) History(context.Context, string) ([]Event, error) {
	return []Event{{At: time.Unix(0, 0), Type: "signal", Text: `github_event <script>alert(1)</script>`}}, nil
}

func testSource() *fakeSource {
	return &fakeSource{states: map[string]map[string]any{
		"issue/o/r/5": {"Stage": "building", "Issue": map[string]any{"Owner": "o", "Repo": "r", "N": 5}},
		"pr/o/r/7":    {"Stage": "review"},
	}}
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestPages(t *testing.T) {
	h := New(testSource())
	tests := []struct {
		path string
		want []string
	}{
		{"/", []string{"Issue workflows", "Build workflows", "PR workflows", "issue/o/r/5", "build/o/r/5/1", "pr/o/r/7", "building", "review", `content="5"`}},
		{"/workflow?id=issue%2Fo%2Fr%2F5", []string{"building", "Issue.N", "build/o/r/5/1", "github_event", "https://github.com/o/r/issues/5", "run-1"}},
		{"/workflow?id=build%2Fo%2Fr%2F5%2F1", []string{"answers no state query"}},
		{"/healthz", []string{"ok"}},
		{"/style.css", []string{"font"}},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := get(h, tt.path)
			if rec.Code != 200 {
				t.Fatalf("status %d", rec.Code)
			}
			if rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") {
				t.Errorf("missing security headers: %v", rec.Header())
			}
			for _, w := range tt.want {
				if !strings.Contains(rec.Body.String(), w) {
					t.Errorf("body lacks %q:\n%s", w, rec.Body)
				}
			}
		})
	}
}

func TestWorkflowRefusesOtherIDs(t *testing.T) {
	if body := get(New(testSource()), "/workflow?id=repo%2Fo%2Fr").Body.String(); !strings.Contains(body, "not an issue, build or PR workflow id") {
		t.Errorf("body: %s", body)
	}
}

func TestNotFound(t *testing.T) {
	if rec := get(New(testSource()), "/nope"); rec.Code != 404 {
		t.Errorf("status %d", rec.Code)
	}
}

func TestMethods(t *testing.T) {
	h := New(testSource())
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, "/", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: status %d", m, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/healthz", nil))
	if rec.Code != 200 {
		t.Errorf("HEAD: status %d", rec.Code)
	}
}

func TestEscaping(t *testing.T) {
	body := get(New(testSource()), "/workflow?id=issue%2Fo%2Fr%2F5").Body.String()
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("not escaped:\n%s", body)
	}
}

type errSource struct{ fakeSource }

func (*errSource) List(context.Context, string) ([]Row, error) { return nil, errors.New("boom") }

func TestIndexListError(t *testing.T) {
	rec := get(New(&errSource{}), "/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "boom") {
		t.Errorf("status %d body %s", rec.Code, rec.Body)
	}
}

func TestQuote(t *testing.T) {
	if got := quote(`a'b\c`); got != `a\'b\\c` {
		t.Errorf("got %q", got)
	}
}

func TestGitHubURL(t *testing.T) {
	for id, want := range map[string]string{
		"issue/o/r/5":    "https://github.com/o/r/issues/5",
		"build/o/r/5/1":  "https://github.com/o/r/issues/5",
		"pr/o/r/7":       "https://github.com/o/r/pull/7",
		"pr/o/r":         "",
		"pr/o/r/x":       "",
		"pr/o/r\"><b>/7": "",
		"pr/o/../7":      "",
		"pr/o/r/7/extra": "",
		"build/o/r/5":    "",
	} {
		if got := githubURL(id); got != want {
			t.Errorf("githubURL(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestListenLocalRefusals(t *testing.T) {
	for _, addr := range []string{":8190", "0.0.0.0:8190", "192.0.2.1:8190", "example.invalid:8190", "8190", "[::]:8190"} {
		if err := ListenLocal(context.Background(), addr, http.NotFoundHandler()); err == nil {
			t.Errorf("%s: expected refusal", addr)
		}
	}
}

func TestListenLocalAccepts(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0", "localhost:0"} {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- ListenLocal(ctx, addr, http.NotFoundHandler()) }()
		time.Sleep(50 * time.Millisecond)
		cancel()
		if err := <-done; err != nil && !strings.Contains(err.Error(), "address family") && !strings.Contains(err.Error(), "cannot assign") {
			t.Errorf("%s: %v", addr, err)
		}
	}
}
