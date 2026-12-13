// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
)

const poc = "tbhb-dev/factory-workflows-poc"

type rec struct{ method, path, body string }

// fake answers the write routes and keeps what it was sent.
func fake(t *testing.T, open string, head string) (*Client, *[]rec) {
	t.Helper()
	var mu sync.Mutex
	var seen []rec
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, rec{r.Method, r.URL.RequestURI(), string(b)})
		mu.Unlock()
		switch {
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/repos/"+poc+"/pulls/9"):
			_, _ = w.Write([]byte(`{"number":9,"node_id":"PR_9","head":{"sha":"` + head + `"}}`))
		case r.Method == "GET" && r.URL.Path == "/repos/"+poc+"/pulls":
			_, _ = w.Write([]byte(open))
		case r.Method == "POST" && r.URL.Path == "/repos/"+poc+"/pulls":
			_, _ = w.Write([]byte(`{"number":9,"node_id":"PR_9","head":{"sha":"aaa"}}`))
		case r.URL.Path == "/graphql":
			_, _ = w.Write([]byte(`{"data":{"enqueuePullRequest":{"mergeQueueEntry":{"id":"q1"}}}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return New(Options{BaseURL: srv.URL, StaticToken: "t", Repo: poc}), &seen
}

func TestOpenPRCreatesOnceAndReusesTheOpenOne(t *testing.T) {
	in := github.OpenPRInput{Repo: poc, Branch: "agent/build/5/1", Title: "t", Body: "b"}
	c, seen := fake(t, `[]`, "aaa")
	got, err := c.OpenPR(context.Background(), in)
	if err != nil || got.Ref != poc+"#9" || got.Head != "aaa" {
		t.Fatalf("OpenPR = %+v, %v", got, err)
	}
	if last := (*seen)[len(*seen)-1]; last.method != "POST" || !strings.Contains(last.body, `"head":"agent/build/5/1"`) || !strings.Contains(last.body, `"base":"main"`) {
		t.Errorf("create = %+v", last)
	}
	c, seen = fake(t, `[{"number":9,"head":{"sha":"bbb"}}]`, "bbb")
	if got, err = c.OpenPR(context.Background(), in); err != nil || got.Number != 9 || got.Head != "bbb" {
		t.Fatalf("OpenPR again = %+v, %v", got, err)
	}
	for _, r := range *seen {
		if r.method == "POST" {
			t.Errorf("a branch with an open PR got a POST: %+v", r)
		}
	}
	if _, err := c.OpenPR(context.Background(), github.OpenPRInput{Repo: "tbhb-dev/other", Branch: "b"}); err == nil {
		t.Error("another repository must be refused")
	}
}

func TestPostReviewMapsTheVerdictAtTheHead(t *testing.T) {
	for verdict, event := range map[string]string{"GO": "APPROVE", "BLOCK": "REQUEST_CHANGES"} {
		c, seen := fake(t, `[]`, "aaa")
		if err := c.PostReview(context.Background(), github.ReviewInput{Ref: poc + "#9", Head: "aaa", Verdict: verdict, Note: "n"}); err != nil {
			t.Fatal(err)
		}
		r := (*seen)[0]
		var body map[string]string
		_ = json.Unmarshal([]byte(r.body), &body)
		if r.path != "/repos/"+poc+"/pulls/9/reviews" || body["event"] != event || body["commit_id"] != "aaa" || !strings.HasPrefix(body["body"], "VERDICT: "+verdict) {
			t.Errorf("%s: %+v", verdict, r)
		}
	}
}

func TestEnqueuePR(t *testing.T) {
	c, seen := fake(t, `[]`, "aaa")
	if err := c.EnqueuePR(context.Background(), github.EnqueueInput{Ref: poc + "#9", Head: "aaa"}); err != nil {
		t.Fatal(err)
	}
	last := (*seen)[len(*seen)-1]
	if last.path != "/graphql" || !strings.Contains(last.body, `"id":"PR_9"`) || !strings.Contains(last.body, `"head":"aaa"`) {
		t.Errorf("mutation = %+v", last)
	}
	c, seen = fake(t, `[]`, "moved")
	err := c.EnqueuePR(context.Background(), github.EnqueueInput{Ref: poc + "#9", Head: "aaa"})
	if !errors.Is(err, github.ErrHeadMoved) {
		t.Errorf("err = %v, want ErrHeadMoved", err)
	}
	for _, r := range *seen {
		if r.path == "/graphql" {
			t.Error("a moved head must not reach the mutation")
		}
	}
}

func TestRepoOptionGuardsReads(t *testing.T) {
	c := New(Options{StaticToken: "t", Repo: "tbhb-dev/other"})
	if _, err := c.ReadPR(context.Background(), github.ReadInput{Ref: Repo + "#9"}); err == nil {
		t.Error("a client set to another repository must refuse the default one")
	}
}
