// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package envelope is the event envelope of the production events service (factory/events/envelope in
// tbhb-dev/tbhbdev), trimmed to GitHub: the subject, the headers, the delivery key, the size limit and the
// patterns. The verified request body is published unchanged on events.<provider>.<event>; the delivery
// metadata goes in headers, and the JetStream message ID is <provider>:<delivery>.
package envelope

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

const (
	// GitHubProvider is the provider of every delivery this service receives.
	GitHubProvider = "github"
	// BodyHashHeader carries the SHA-256 of the body, to tell a redelivery from a conflicting body.
	BodyHashHeader = "Event-Body-SHA256"
	// ProviderHeader names the event provider.
	ProviderHeader = "Event-Provider"
	// NameHeader names the provider's event type.
	NameHeader = "Event-Name"
	// DeliveryHeader carries the provider's delivery ID.
	DeliveryHeader = "Event-Delivery"
	// ReceivedAtHeader carries the time the service received the delivery.
	ReceivedAtHeader = "Event-Received-At"
	// SignatureVerifiedHeader is "true" on every published event: only a verified request is published.
	SignatureVerifiedHeader = "Event-Signature-Verified"

	// MaxMessage is the largest message the stream and the server accept.
	MaxMessage = 26 << 20
	// HeaderReserve is the part of MaxMessage kept for headers.
	HeaderReserve = 64 << 10
	// MaxBody is the largest body that can be published with its headers.
	MaxBody = MaxMessage - HeaderReserve
)

var (
	githubEvent    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	githubDelivery = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// Envelope is one verified delivery: its metadata and the exact request bytes.
type Envelope struct {
	Event      string
	Delivery   string
	ReceivedAt string
	// Payload is the provider body, kept as the bytes that were signed.
	Payload []byte
}

// Headers returns the message headers that carry the delivery metadata, so the body stays the request bytes.
func (e Envelope) Headers() map[string]string {
	return map[string]string{
		ProviderHeader:          GitHubProvider,
		NameHeader:              e.Event,
		DeliveryHeader:          e.Delivery,
		ReceivedAtHeader:        e.ReceivedAt,
		SignatureVerifiedHeader: "true",
		BodyHashHeader:          BodyHash(e.Payload),
	}
}

// Subject returns the subject the envelope is published on.
func (e Envelope) Subject() string { return "events." + GitHubProvider + "." + e.Event }

// DeliveryKey returns the key that deduplicates deliveries of the envelope: the JetStream message ID.
func (e Envelope) DeliveryKey() string { return GitHubProvider + ":" + e.Delivery }

// BodyHash returns the lowercase hex SHA-256 of the payload.
func BodyHash(payload []byte) string {
	sum := sha256.Sum256(payload)

	return hex.EncodeToString(sum[:])
}

// ValidGitHubEvent reports whether name is a well-formed GitHub event name.
func ValidGitHubEvent(name string) bool { return githubEvent.MatchString(name) }

// ValidGitHubDelivery reports whether id is a well-formed GitHub delivery ID.
func ValidGitHubDelivery(id string) bool { return githubDelivery.MatchString(id) }
