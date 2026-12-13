// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
)

// issueFake answers the issue write routes. comments is the body of the comment list, and labelStatus is what
// the label removal answers.
func issueFake(t *testing.T, comments string, labelStatus int) (*Client, *[]rec) {
	t.Helper()
	var mu sync.Mutex
	var seen []rec
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, rec{r.Method, r.URL.RequestURI(), string(b)})
		mu.Unlock()
		switch {
		case r.Method == "DELETE" && strings.Contains(r.URL.Path, "/labels/"):
			w.WriteHeader(labelStatus)
			_, _ = w.Write([]byte(`{"message":"Label does not exist"}`))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/comments"):
			_, _ = w.Write([]byte(comments))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/comments"):
			_, _ = w.Write([]byte(`{"id":77}`))
		case r.URL.Path == "/graphql" && strings.Contains(string(b), "projectItems"):
			_, _ = w.Write([]byte(`{"data":{"repository":{"issue":{"projectItems":{"nodes":[{"id":"ITEM_other","project":{"id":"P_other"}},{"id":"ITEM_1","project":{"id":"P_1"}}]}}}}}`))
		case r.URL.Path == "/graphql":
			_, _ = w.Write([]byte(`{"data":{}}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(srv.Close)
	c := New(Options{BaseURL: srv.URL, StaticToken: "t", Repo: poc, StatusProjectID: "P_1", StatusFieldID: "F_1",
		StatusOptions: map[string]string{"in_progress": "O_prog", "in_review": "O_rev"}})
	return c, &seen
}

func TestSetReadinessWritesTheReadyLabel(t *testing.T) {
	ctx := context.Background()
	c, seen := issueFake(t, `[]`, 204)
	if err := c.SetReadiness(ctx, github.ReadinessInput{Ref: poc + "#5", Value: "Ready"}); err != nil {
		t.Fatal(err)
	}
	if got := (*seen)[0]; got.method != "POST" || got.path != "/repos/"+poc+"/issues/5/labels" || !strings.Contains(got.body, `"ready"`) {
		t.Errorf("set = %+v", got)
	}
	if err := c.SetReadiness(ctx, github.ReadinessInput{Ref: poc + "#5"}); err != nil {
		t.Fatal(err)
	}
	if got := (*seen)[1]; got.method != "DELETE" || got.path != "/repos/"+poc+"/issues/5/labels/ready" {
		t.Errorf("clear = %+v", got)
	}
}

func TestSetReadinessClearIsIdempotent(t *testing.T) {
	c, _ := issueFake(t, `[]`, 404) // the label was already gone
	if err := c.SetReadiness(context.Background(), github.ReadinessInput{Ref: poc + "#5"}); err != nil {
		t.Errorf("clearing an absent label = %v, want nil", err)
	}
}

func TestSetIssueStatusWritesTheProjectItem(t *testing.T) {
	ctx := context.Background()
	c, seen := issueFake(t, `[]`, 204)
	if err := c.SetIssueStatus(ctx, github.StatusInput{Ref: poc + "#5", Status: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	last := (*seen)[len(*seen)-1]
	for _, want := range []string{"updateProjectV2ItemFieldValue", `"project":"P_1"`, `"item":"ITEM_1"`, `"field":"F_1"`, `"option":"O_prog"`} {
		if !strings.Contains(last.body, want) {
			t.Errorf("mutation %s lacks %s", last.body, want)
		}
	}
	if err := c.SetIssueStatus(ctx, github.StatusInput{Ref: poc + "#5"}); err != nil {
		t.Fatal(err)
	}
	if last := (*seen)[len(*seen)-1]; !strings.Contains(last.body, "clearProjectV2ItemFieldValue") {
		t.Errorf("clear = %s", last.body)
	}
	if err := c.SetIssueStatus(ctx, github.StatusInput{Ref: poc + "#5", Status: "nonsense"}); err == nil {
		t.Error("an unknown status wrote anyway")
	}
}

func TestSetIssueStatusUnconfigured(t *testing.T) {
	c := New(Options{BaseURL: "http://unused", StaticToken: "t", Repo: poc})
	if err := c.SetIssueStatus(context.Background(), github.StatusInput{Ref: poc + "#5", Status: "in_review"}); err == nil {
		t.Error("an unconfigured client wrote a Status")
	}
}

func TestCommentOnIssuePostsOncePerKey(t *testing.T) {
	ctx := context.Background()
	in := github.CommentInput{Ref: poc + "#5", Text: "hello", Key: "issue/5/T8/1"}
	c, seen := issueFake(t, `[]`, 204)
	if _, err := c.CommentOnIssue(ctx, in); err != nil {
		t.Fatal(err)
	}
	post := (*seen)[len(*seen)-1]
	if post.method != "POST" || post.path != "/repos/"+poc+"/issues/5/comments" || !strings.Contains(post.body, "hello") || !strings.Contains(post.body, "issue/5/T8/1") {
		t.Fatalf("post = %+v", post)
	}
	// The retry of a timed-out call: the comment list already holds the marker, so nothing is posted.
	c2, seen2 := issueFake(t, `[{"id":41,"body":"hello\n\n<!-- tbhb-key: issue/5/T8/1 -->"}]`, 204)
	id, err := c2.CommentOnIssue(ctx, in)
	if err != nil || id != 41 {
		t.Fatalf("retry = %d, %v; want the existing comment 41", id, err)
	}
	for _, r := range *seen2 {
		if r.method == "POST" {
			t.Errorf("retry posted again: %+v", r)
		}
	}
}

func TestIssueWritesRefuseAnotherRepository(t *testing.T) {
	ctx := context.Background()
	c, seen := issueFake(t, `[]`, 204)
	other := "tbhb-dev/tbhbdev-testing#5"
	if c.SetReadiness(ctx, github.ReadinessInput{Ref: other, Value: "Ready"}) == nil ||
		c.SetIssueStatus(ctx, github.StatusInput{Ref: other, Status: "in_review"}) == nil {
		t.Error("a write outside the PoC repository was accepted")
	}
	if _, err := c.CommentOnIssue(ctx, github.CommentInput{Ref: other, Text: "x", Key: "k"}); err == nil {
		t.Error("a comment outside the PoC repository was accepted")
	}
	if len(*seen) != 0 {
		t.Errorf("requests sent for a refused ref: %+v", *seen)
	}
}
