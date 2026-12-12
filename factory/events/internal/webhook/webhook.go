// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package webhook is the GitHub receiver. It serves POST /webhooks/github (and /github, the path the App is
// configured with) and nothing else: verify the HMAC, drop other repositories, publish the verified body
// unchanged as an envelope.
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/envelope"
	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/events"
	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/telemetry"
)

// Publisher is what the receiver needs from the bus.
type Publisher interface {
	Publish(ctx context.Context, e envelope.Envelope) error
}

// Handler returns the receiver. Anything else is a 404.
func Handler(secret []byte, repo string, p Publisher) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /webhooks/github", func(w http.ResponseWriter, r *http.Request) { receive(w, r, secret, repo, p) })
	mux.HandleFunc("POST /github", func(w http.ResponseWriter, r *http.Request) { receive(w, r, secret, repo, p) })
	return mux
}

func receive(w http.ResponseWriter, r *http.Request, secret []byte, repo string, p Publisher) {
	received := time.Now().UTC()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, envelope.MaxBody))
	if err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	if !Verify(secret, body, r.Header.Get("X-Hub-Signature-256")) {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	event, delivery := r.Header.Get("X-GitHub-Event"), r.Header.Get("X-GitHub-Delivery")
	var head struct {
		Action     string `json:"action"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if !envelope.ValidGitHubEvent(event) || !envelope.ValidGitHubDelivery(delivery) || json.Unmarshal(body, &head) != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	ctx, span := telemetry.Tracer().Start(r.Context(), "webhook.receive", trace.WithNewRoot(), trace.WithAttributes(
		attribute.String("github.event", event), attribute.String("github.action", head.Action),
		attribute.String("spike.delivery", delivery), attribute.String("spike.repo", head.Repository.FullName)))
	defer span.End()
	telemetry.Count(ctx, "spike_webhook_total", "event", event, "action", head.Action)
	if head.Repository.FullName != repo { // accepted and dropped, so GitHub does not redeliver it
		w.WriteHeader(http.StatusAccepted)
		return
	}
	err = p.Publish(ctx, envelope.Envelope{Event: event, Delivery: delivery, ReceivedAt: received.Format(time.RFC3339Nano), Payload: body})
	switch {
	case err == nil:
		w.WriteHeader(http.StatusAccepted)
	case errors.Is(err, events.ErrBodyConflict):
		http.Error(w, "conflict", http.StatusConflict)
	case errors.Is(err, events.ErrStoreLimit):
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
	default:
		http.Error(w, "try again", http.StatusServiceUnavailable) // GitHub redelivers on its own schedule
	}
}

// Verify checks X-Hub-Signature-256 in constant time.
func Verify(secret, body []byte, header string) bool {
	if len(secret) == 0 || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	want, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	return hmac.Equal(m.Sum(nil), want)
}

// Sign makes the header value for a body; tests and the scripted deliveries use it.
func Sign(secret, body []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}
