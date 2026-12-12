// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package webhook

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/webhooks/internal/events"
)

// A merge group's workflow run carries no pull request: the queue ref names it.
func TestReduceQueueRefWorkflowRun(t *testing.T) {
	body := `{"action":"completed","repository":{"full_name":"o/r"},"workflow_run":{"id":99,"conclusion":"failure","head_sha":"abc","head_branch":"gh-readonly-queue/main/pr-46-abc","pull_requests":[]}}`
	ev, err := Reduce("d", "workflow_run", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if ev.PR != 46 || ev.RunID != 99 || ev.Conclusion != "failure" || ev.Branch != "gh-readonly-queue/main/pr-46-abc" {
		t.Fatalf("%+v", ev)
	}
}

func TestReduceDequeuedReason(t *testing.T) {
	body := `{"action":"dequeued","reason":"failed checks","repository":{"full_name":"o/r"},"pull_request":{"number":46,"head":{"sha":"h","ref":"agent/x"}}}`
	ev, err := Reduce("d", "pull_request", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if ev.Action != "dequeued" || ev.Reason != "failed checks" || ev.PR != 46 {
		t.Fatalf("%+v", ev)
	}
}

// The restart label on a PR reduces to the signal the router looks for; a /restart comment reduces to nothing.
func TestReduceRestartControls(t *testing.T) {
	lab, _ := Reduce("d", "pull_request", []byte(`{"action":"labeled","label":{"name":"restart"},"repository":{"full_name":"o/r"},"pull_request":{"number":7,"head":{"sha":"h","ref":"agent/x"}}}`))
	if lab.Label != "restart" || lab.PR != 7 {
		t.Fatalf("%+v", lab)
	}
	cm, _ := Reduce("d", "issue_comment", []byte(`{"action":"created","comment":{"body":"/restart"},"repository":{"full_name":"o/r"},"issue":{"number":7,"pull_request":{}}}`))
	if cm.Event != "issue_comment" || cm.Label != "" {
		t.Fatalf("%+v", cm)
	}
}

type fakeBus struct {
	published map[string][]byte // delivery id -> body
	delivs    []events.Delivery
}

func (f *fakeBus) Publish(ev events.Event, body []byte) (bool, error) {
	_, dup := f.published[ev.DeliveryID]
	f.published[ev.DeliveryID] = body
	return dup, nil
}
func (f *fakeBus) RecordDelivery(d events.Delivery) { f.delivs = append(f.delivs, d) }

func post(h http.Handler, secret []byte, id, event, body, sig string) int {
	r := httptest.NewRequest("POST", "/github", strings.NewReader(body))
	r.Header.Set("X-GitHub-Delivery", id)
	r.Header.Set("X-GitHub-Event", event)
	if sig == "" {
		sig = Sign(secret, []byte(body))
	}
	r.Header.Set("X-Hub-Signature-256", sig)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

// A good signature publishes the raw body; a bad one publishes nothing; the same delivery twice is a duplicate.
func TestHandlerVerifiesAndPublishesRawBody(t *testing.T) {
	secret := []byte("s3cret")
	bus := &fakeBus{published: map[string][]byte{}}
	h := Handler(secret, "o/r", bus)
	body := `{"action":"opened","number":7,"repository":{"full_name":"o/r"},"issue":{"number":7}}`
	if got := post(h, secret, "d1", "issues", body, "sha256=00"); got != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d", got)
	}
	if len(bus.published) != 0 {
		t.Fatal("published on a bad signature")
	}
	if got := post(h, secret, "d1", "issues", body, ""); got != http.StatusAccepted {
		t.Fatalf("good signature: %d", got)
	}
	if string(bus.published["d1"]) != body {
		t.Fatalf("body %q", bus.published["d1"])
	}
	post(h, secret, "d1", "issues", body, "")
	if last := bus.delivs[len(bus.delivs)-1]; !last.Duplicate {
		t.Fatalf("second delivery of d1 should be a duplicate: %+v", last)
	}
	// Another repository is accepted and dropped.
	if got := post(h, secret, "d2", "issues", strings.Replace(body, "o/r", "x/y", 1), ""); got != http.StatusAccepted {
		t.Fatalf("other repo: %d", got)
	}
	if _, ok := bus.published["d2"]; ok {
		t.Fatal("published another repository's delivery")
	}
}
