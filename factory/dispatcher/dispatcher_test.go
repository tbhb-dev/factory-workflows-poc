// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"google.golang.org/grpc"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
)

// fake models Temporal's workflow-ID semantics: a start creates an execution only when none exists.
type fake struct {
	running map[string]bool
	starts  int
	sent    []signals.Request
}

func (f *fake) Send(_ context.Context, r signals.Request) error {
	f.sent = append(f.sent, r)
	if !f.running[r.WorkflowID] {
		if !r.StartIfAbsent {
			return ErrNotFound
		}
		f.running[r.WorkflowID] = true
		f.starts++
	}
	return nil
}

func newD(t *testing.T) (*Dispatcher, *fake) {
	t.Helper()
	b, err := os.ReadFile("routes.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadRules(b)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{running: map[string]bool{}}
	return &Dispatcher{Rules: rules, TodoStatusID: "todo-id", Backend: f, Parks: FileParks{t.TempDir()}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, f
}

func TestRoutes(t *testing.T) {
	var cases []struct {
		Name    string
		Kind    string
		Payload obj
		Want    []struct {
			Rule  string
			ID    string
			Start bool
		}
		Parked []string
	}
	b, _ := os.ReadFile("testdata/cases.json")
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			d, f := newD(t)
			// every target "exists", so signal-only rules succeed
			for _, w := range c.Want {
				f.running[w.ID] = true
			}
			if err := d.Route(context.Background(), NewEvent(c.Kind, "d1", c.Payload)); err != nil {
				t.Fatal(err)
			}
			if len(f.sent) != len(c.Want) {
				t.Fatalf("sent %d, want %d: %+v", len(f.sent), len(c.Want), f.sent)
			}
			for i, w := range c.Want {
				g := f.sent[i]
				p := g.Payload.(obj)
				if g.WorkflowID != w.ID || g.StartIfAbsent != w.Start || g.Signal != "github_event" ||
					!strings.HasPrefix(g.RequestID, "d1:"+w.Rule) || p["delivery"] != "d1" || p["kind"] != c.Kind || p["sender"] != str(c.Payload, "sender", "login") {
					t.Errorf("%s: %+v", w.Rule, g)
				}
			}
			for _, r := range c.Parked {
				if !d.Parks.Has("d1", r) {
					t.Errorf("rule %s not parked", r)
				}
			}
		})
	}
}

func TestDropNotFound(t *testing.T) {
	d, f := newD(t) // nothing running: pr-events gets NotFound, which drop_not_found makes done
	p := obj{"action": "synchronize", "repository": obj{"full_name": "o/r"}, "number": 1.0, "pull_request": obj{"number": 1.0, "head": obj{"ref": "x"}}}
	if err := d.Route(context.Background(), NewEvent("pull_request", "d2", p)); err != nil || len(f.sent) != 1 {
		t.Fatal(err, f.sent)
	}
}

func TestParkedRuleIsSkippedOnRedelivery(t *testing.T) {
	d, f := newD(t)
	p := obj{"action": "sub_issue_added", "repository": obj{"full_name": "o/r"}, "parent_issue": obj{"number": 1.0}}
	for range 2 {
		if err := d.Route(context.Background(), NewEvent("sub_issues", "d3", p)); err != nil {
			t.Fatal(err)
		}
	}
	if !d.Parks.Has("d3", "issue-sub") || len(f.sent) != 2 { // issue-parent runs each time, issue-sub never
		t.Fatalf("parked=%v sent=%d", d.Parks.Has("d3", "issue-sub"), len(f.sent))
	}
}

func TestSameDeliveryTwiceStartsOnce(t *testing.T) {
	d, f := newD(t)
	p := obj{"action": "opened", "repository": obj{"full_name": "o/r"}, "issue": obj{"number": 5.0}}
	for range 2 {
		if err := d.Route(context.Background(), NewEvent("issues", "d4", p)); err != nil {
			t.Fatal(err)
		}
	}
	if f.starts != 1 || len(f.sent) != 2 || f.sent[0].RequestID != f.sent[1].RequestID {
		t.Fatalf("starts=%d sent=%d", f.starts, len(f.sent))
	}
}

func TestBuildKeyTable(t *testing.T) {
	b, err := os.ReadFile("../workflows/internal/ids/testdata/build_branches.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Ref      string `json:"ref"`
		BuildKey string `json:"build_key"`
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		p := obj{"pull_request": obj{"head": obj{"ref": c.Ref}}}
		if got := Fields("pull_request", p)["build_key"]; got != c.BuildKey {
			t.Errorf("%q: build_key %q, want %q", c.Ref, got, c.BuildKey)
		}
	}
}

func TestEveryRuleIsCovered(t *testing.T) {
	d, _ := newD(t)
	want := []string{"issue-events", "issue-blocked", "issue-blocking", "issue-parent", "issue-sub", "build-pr-opened", "pr-opened", "pr-events"}
	var got []string
	for _, r := range d.Rules {
		got = append(got, r.Name)
	}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestLabelAndReadinessFields(t *testing.T) {
	ev := func(action, label string) obj {
		return obj{"action": action, "label": obj{"name": label}, "issue": obj{"number": float64(7)}}
	}
	for _, c := range []struct{ action, label, want string }{
		{"labeled", "ready", "Ready"}, {"unlabeled", "ready", "removed"}, {"labeled", "bug", ""}, {"edited", "ready", ""},
	} {
		f := Fields("issues", ev(c.action, c.label))
		if f["readiness"] != c.want || f["label"] != c.label {
			t.Errorf("%s %s: readiness %q label %q, want %q", c.action, c.label, f["readiness"], f["label"], c.want)
		}
	}
	if got := Fields("pull_request", obj{"label": obj{"name": "skip_workflow"}})["label"]; got != "skip_workflow" {
		t.Errorf("PR label %q", got)
	}
}

// svc records what reaches the workflow service, which is where Temporal dedupes by request ID.
type svc struct {
	workflowservice.WorkflowServiceClient
	startIDs, signalIDs []string
}

func (s *svc) SignalWithStartWorkflowExecution(_ context.Context, r *workflowservice.SignalWithStartWorkflowExecutionRequest, _ ...grpc.CallOption) (*workflowservice.SignalWithStartWorkflowExecutionResponse, error) {
	s.startIDs = append(s.startIDs, r.RequestId)
	return &workflowservice.SignalWithStartWorkflowExecutionResponse{}, nil
}

func (s *svc) SignalWorkflowExecution(_ context.Context, r *workflowservice.SignalWorkflowExecutionRequest, _ ...grpc.CallOption) (*workflowservice.SignalWorkflowExecutionResponse, error) {
	s.signalIDs = append(s.signalIDs, r.RequestId)
	return &workflowservice.SignalWorkflowExecutionResponse{}, nil
}

type fakeClient struct {
	client.Client
	s *svc
}

func (c fakeClient) WorkflowService() workflowservice.WorkflowServiceClient { return c.s }

// TestDeliveryIDIsTheRequestID: the request that reaches Temporal carries the delivery ID, for a
// signal-with-start and for a plain signal. The fake backend above can't see this.
func TestDeliveryIDIsTheRequestID(t *testing.T) {
	s := &svc{}
	d, _ := newD(t)
	d.Backend = TemporalBackend{C: fakeClient{s: s}, Namespace: "ns"}
	issue := obj{"action": "opened", "repository": obj{"full_name": "o/r"}, "issue": obj{"number": 5.0}}
	pr := obj{"action": "synchronize", "repository": obj{"full_name": "o/r"}, "number": 1.0, "pull_request": obj{"number": 1.0, "head": obj{"ref": "x"}}}
	for _, e := range []Event{NewEvent("issues", "d9", issue), NewEvent("pull_request", "d10", pr)} {
		if err := d.Route(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(s.startIDs, []string{"d9:issue-events"}) || !slices.Equal(s.signalIDs, []string{"d10:pr-events"}) {
		t.Fatalf("start=%v signal=%v", s.startIDs, s.signalIDs)
	}
}

func statusChanged(status any) obj {
	return obj{"action": "status_changed", "sender": obj{"login": "ann"}, "repository": obj{"full_name": "o/r"},
		"issue": obj{"number": 5.0}, "status": status}
}

// A move to Todo goes on as issue_marked_todo. Every other Status change is dropped: nothing sent, nothing started.
func TestStatusChangedFilter(t *testing.T) {
	for name, tc := range map[string]struct {
		status   any
		forwards bool
	}{
		"todo, as an object":       {obj{"id": "todo-id"}, true},
		"todo, as a bare ID":       {"todo-id", true},
		"in progress":              {obj{"id": "ip-id"}, false},
		"in review":                {obj{"id": "ir-id"}, false},
		"backlog":                  {obj{"id": "backlog-id"}, false},
		"done":                     {"done-id", false},
		"no status in the payload": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			d, f := newD(t)
			if err := d.Route(context.Background(), NewEvent("issues", "d9", statusChanged(tc.status))); err != nil {
				t.Fatal(err)
			}
			if !tc.forwards {
				if len(f.sent) != 0 || f.starts != 0 {
					t.Fatalf("sent %d, starts %d, want none", len(f.sent), f.starts)
				}
				return
			}
			if len(f.sent) != 1 || f.sent[0].WorkflowID != "issue/o/r/5" || !f.sent[0].StartIfAbsent {
				t.Fatalf("sent %+v", f.sent)
			}
			p := f.sent[0].Payload.(obj)
			if fl := p["fields"].(map[string]string); p["action"] != "status_changed" || fl["factory_event"] != "issue_marked_todo" {
				t.Errorf("payload %+v", p)
			}
		})
	}
}

// GitHub's issues status_changed carries the native Status as {id (a number), name, category}. Todo is configured by
// its name (the Projects v2 option ID is a different value and never matches), or by the native numeric ID.
func TestStatusChangedNativeStatus(t *testing.T) {
	backlog := obj{"id": 2.0, "name": "Backlog", "category": "backlog"}
	todo := obj{"id": 3.0, "name": "Todo", "category": "todo"}
	for name, tc := range map[string]struct {
		configured string
		status     obj
		forwards   bool
	}{
		"todo by name":           {"Todo", todo, true},
		"todo by name, any case": {"todo", todo, true},
		"backlog by name":        {"Todo", backlog, false},
		"todo by native id":      {"3", todo, true},
		"backlog by native id":   {"3", backlog, false},
		"projects v2 option id":  {"49fc0a09", todo, false},
	} {
		t.Run(name, func(t *testing.T) {
			d, f := newD(t)
			d.TodoStatusID = tc.configured
			if err := d.Route(context.Background(), NewEvent("issues", "d12", statusChanged(tc.status))); err != nil {
				t.Fatal(err)
			}
			if got := len(f.sent) == 1; got != tc.forwards {
				t.Fatalf("forwarded %v, want %v (sent %+v)", got, tc.forwards, f.sent)
			}
		})
	}
}

// An unconfigured Todo ID can't match anything, so it drops: it never forwards a status change on a guess.
func TestStatusChangedWithoutConfiguredID(t *testing.T) {
	d, f := newD(t)
	d.TodoStatusID = ""
	if err := d.Route(context.Background(), NewEvent("issues", "d10", statusChanged(obj{"id": ""}))); err != nil || len(f.sent) != 0 {
		t.Fatal(err, f.sent)
	}
}

// Only status_changed is filtered: the other issues actions still reach issue-events.
func TestOtherIssuesActionsStillForward(t *testing.T) {
	d, f := newD(t)
	p := obj{"action": "edited", "repository": obj{"full_name": "o/r"}, "issue": obj{"number": 5.0}, "status": obj{"id": "ip-id"}}
	if err := d.Route(context.Background(), NewEvent("issues", "d11", p)); err != nil || len(f.sent) != 1 {
		t.Fatal(err, f.sent)
	}
}
