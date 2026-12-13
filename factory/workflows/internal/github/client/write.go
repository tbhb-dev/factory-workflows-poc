// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
)

// Token returns an installation token, for the run launcher's git credentials. It never reaches a run.
func (c *Client) Token(ctx context.Context) (string, error) { return c.bearer(ctx) }

// do sends one write. A non-2xx answer is an error that carries the status and GitHub's message, never a token.
func (c *Client) do(ctx context.Context, method, path string, in any) ([]byte, error) {
	tok, err := c.bearer(ctx)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(ctx, method, c.o.BaseURL+path, body)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.o.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		var m struct{ Message string }
		_ = json.Unmarshal(raw, &m)
		return nil, &httpError{method, path, resp.StatusCode, m.Message}
	}
	return raw, nil
}

// httpError is a non-2xx answer. Its text carries the status and GitHub's message, never a token.
type httpError struct {
	method, path string
	status       int
	message      string
}

func (e *httpError) Error() string {
	return fmt.Sprintf("github: %s %s: status %d: %s", e.method, e.path, e.status, e.message)
}

func (c *Client) graphql(ctx context.Context, query string, vars map[string]any) (json.RawMessage, error) {
	raw, err := c.do(ctx, "POST", "/graphql", map[string]any{"query": query, "variables": vars})
	if err != nil {
		return nil, err
	}
	var r struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if json.Unmarshal(raw, &r) != nil {
		return nil, errors.New("github: bad GraphQL response")
	}
	if len(r.Errors) > 0 {
		return nil, fmt.Errorf("github: GraphQL: %s", r.Errors[0].Message)
	}
	return r.Data, nil
}

type pullHead struct {
	Number int
	NodeID string `json:"node_id"`
	Head   struct{ SHA string }
}

// OpenPR opens the PR for a pushed branch, or returns the open one that the branch already has, so the retry
// of a timed-out call opens nothing twice.
func (c *Client) OpenPR(ctx context.Context, in github.OpenPRInput) (github.PRRef, error) {
	if in.Repo != c.o.Repo {
		return github.PRRef{}, fmt.Errorf("github: %q is not %s", in.Repo, c.o.Repo)
	}
	owner, _, _ := strings.Cut(in.Repo, "/")
	raw, err := c.do(ctx, "GET", "/repos/"+in.Repo+"/pulls?state=open&head="+owner+":"+in.Branch, nil)
	if err != nil {
		return github.PRRef{}, err
	}
	var open []pullHead
	_ = json.Unmarshal(raw, &open)
	if len(open) == 0 {
		raw, err = c.do(ctx, "POST", "/repos/"+in.Repo+"/pulls", map[string]any{"title": in.Title, "head": in.Branch, "base": "main", "body": in.Body})
		if err != nil {
			return github.PRRef{}, err
		}
		var one pullHead
		if json.Unmarshal(raw, &one) != nil || one.Number == 0 {
			return github.PRRef{}, errors.New("github: bad pull response")
		}
		open = append(open, one)
	}
	return github.PRRef{Ref: in.Repo + "#" + strconv.Itoa(open[0].Number), Number: open[0].Number, Head: open[0].Head.SHA}, nil
}

// PostReview posts the verdict as a review at the judged head: APPROVE for GO, REQUEST_CHANGES for BLOCK. The
// client must hold the reviews App, which isn't the PR's author, so GitHub counts the approval.
func (c *Client) PostReview(ctx context.Context, in github.ReviewInput) error {
	_, n, err := c.split(in.Ref)
	if err != nil {
		return err
	}
	event := "REQUEST_CHANGES"
	if in.Verdict == "GO" {
		event = "APPROVE"
	}
	note := in.Note
	if len(note) > 20000 {
		note = note[:20000]
	}
	_, err = c.do(ctx, "POST", "/repos/"+c.o.Repo+"/pulls/"+strconv.Itoa(n)+"/reviews",
		map[string]any{"commit_id": in.Head, "event": event, "body": "VERDICT: " + in.Verdict + "\n\n" + note})
	return err
}

const enqueueMutation = `mutation($id: ID!, $head: GitObjectID!) {
  enqueuePullRequest(input: {pullRequestId: $id, expectedHeadOid: $head}) { mergeQueueEntry { id position state } }
}`

// EnqueuePR adds the PR to the merge queue at the judged head. A moved head returns github.ErrHeadMoved; any
// other refusal (checks still running, no approval yet) is returned as it is, for the caller's retry policy.
func (c *Client) EnqueuePR(ctx context.Context, in github.EnqueueInput) error {
	_, n, err := c.split(in.Ref)
	if err != nil {
		return err
	}
	raw, err := c.do(ctx, "GET", "/repos/"+c.o.Repo+"/pulls/"+strconv.Itoa(n), nil)
	if err != nil {
		return err
	}
	var p pullHead
	if json.Unmarshal(raw, &p) != nil || p.NodeID == "" {
		return errors.New("github: bad pull response")
	}
	if p.Head.SHA != in.Head {
		return fmt.Errorf("%w: %s is at %.12s, judged %.12s", github.ErrHeadMoved, in.Ref, p.Head.SHA, in.Head)
	}
	_, err = c.graphql(ctx, enqueueMutation, map[string]any{"id": p.NodeID, "head": in.Head})
	return err
}
