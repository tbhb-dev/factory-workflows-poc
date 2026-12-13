// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package webhook

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/envelope"
	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/events"
)

type fakeBus struct {
	published []envelope.Envelope
	err       error
}

func (f *fakeBus) Publish(_ context.Context, e envelope.Envelope) error {
	if f.err != nil {
		return f.err
	}
	f.published = append(f.published, e)
	return nil
}

func post(h http.Handler, path string, secret []byte, id, event, body, sig string) int {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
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

const issueBody = `{"action":"opened","number":7,"repository":{"full_name":"o/r"},"issue":{"number":7}}`

// A good signature publishes the body unchanged with the delivery metadata; a bad one publishes nothing.
func TestHandlerVerifiesAndPublishesBodyUnchanged(t *testing.T) {
	secret := []byte("s3cret")
	bus := &fakeBus{}
	h := Handler(secret, "o/r", bus)
	if got := post(h, "/webhooks/github", secret, "d1", "issues", issueBody, "sha256=00"); got != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d", got)
	}
	if len(bus.published) != 0 {
		t.Fatal("published on a bad signature")
	}
	for _, path := range []string{"/webhooks/github", "/github"} {
		if got := post(h, path, secret, "d1", "issues", issueBody, ""); got != http.StatusAccepted {
			t.Fatalf("%s: %d", path, got)
		}
	}
	if len(bus.published) != 2 {
		t.Fatalf("published %d envelopes, want 2", len(bus.published))
	}
	e := bus.published[0]
	if string(e.Payload) != issueBody || e.Event != "issues" || e.Delivery != "d1" || e.ReceivedAt == "" {
		t.Fatalf("%+v", e)
	}
	if e.Subject() != "events.github.issues" || e.DeliveryKey() != "github:d1" {
		t.Fatalf("subject %q, key %q", e.Subject(), e.DeliveryKey())
	}
}

func TestHandlerDropsOtherRepositories(t *testing.T) {
	secret := []byte("s3cret")
	bus := &fakeBus{}
	h := Handler(secret, "o/r", bus)
	if got := post(h, "/webhooks/github", secret, "d2", "issues", strings.Replace(issueBody, "o/r", "x/y", 1), ""); got != http.StatusAccepted {
		t.Fatalf("other repo: %d", got)
	}
	if got := post(h, "/webhooks/github", secret, "d3", "ping", `{"zen":"x"}`, ""); got != http.StatusAccepted {
		t.Fatalf("no repository: %d", got)
	}
	if len(bus.published) != 0 {
		t.Fatalf("published %d envelopes of other repositories", len(bus.published))
	}
}

func TestHandlerRefusesMalformedDeliveries(t *testing.T) {
	secret := []byte("s3cret")
	h := Handler(secret, "o/r", &fakeBus{})
	for name, c := range map[string]struct{ id, event, body string }{
		"empty delivery":    {"", "issues", issueBody},
		"delivery with dot": {"a.b", "issues", issueBody},
		"event with dot":    {"d", "issues.x", issueBody},
		"empty event":       {"d", "", issueBody},
		"not json":          {"d", "issues", "nope"},
	} {
		if got := post(h, "/webhooks/github", secret, c.id, c.event, c.body, ""); got != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, got)
		}
	}
}

func TestHandlerMapsPublishErrors(t *testing.T) {
	secret := []byte("s3cret")
	for err, want := range map[error]int{
		events.ErrBodyConflict: http.StatusConflict,
		events.ErrStoreLimit:   http.StatusRequestEntityTooLarge,
		errors.New("down"):     http.StatusServiceUnavailable,
	} {
		if got := post(Handler(secret, "o/r", &fakeBus{err: err}), "/webhooks/github", secret, "d", "issues", issueBody, ""); got != want {
			t.Errorf("%v: %d, want %d", err, got, want)
		}
	}
}

func TestHandlerOnlyServesTheWebhookPaths(t *testing.T) {
	h := Handler([]byte("s"), "o/r", &fakeBus{})
	for _, path := range []string{"/", "/healthz", "/webhooks/other"} {
		r := httptest.NewRequest("POST", path, strings.NewReader("{}"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
	}
}
