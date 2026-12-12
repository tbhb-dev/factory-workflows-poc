// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package envelope

import "testing"

func TestEnvelope(t *testing.T) {
	e := Envelope{Event: "pull_request", Delivery: "abc-1", ReceivedAt: "2026-12-12T00:00:00Z", Payload: []byte(`{"a":1}`)}
	if got := e.Subject(); got != "events.github.pull_request" {
		t.Errorf("subject %q", got)
	}
	if got := e.DeliveryKey(); got != "github:abc-1" {
		t.Errorf("key %q", got)
	}
	h := e.Headers()
	for name, want := range map[string]string{
		ProviderHeader: "github", NameHeader: "pull_request", DeliveryHeader: "abc-1",
		ReceivedAtHeader: "2026-12-12T00:00:00Z", SignatureVerifiedHeader: "true", BodyHashHeader: BodyHash(e.Payload),
	} {
		if h[name] != want {
			t.Errorf("header %s = %q, want %q", name, h[name], want)
		}
	}
	if BodyHash(nil) != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Error("body hash is not SHA-256")
	}
}

func TestPatterns(t *testing.T) {
	for name, want := range map[string]bool{"issues": true, "pull_request": true, "": false, "Issues": false, "a.b": false, "a*": false, "1x": false} {
		if got := ValidGitHubEvent(name); got != want {
			t.Errorf("event %q = %v", name, got)
		}
	}
	for id, want := range map[string]bool{"72d3162e-cc78-11e3-81ab-4c9367dc0958": true, "": false, "a b": false, "a:b": false} {
		if got := ValidGitHubDelivery(id); got != want {
			t.Errorf("delivery %q = %v", id, got)
		}
	}
}
