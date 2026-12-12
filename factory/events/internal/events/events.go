// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package events is the edge's JetStream side: the GITHUB stream, publish with the delivery ID as Nats-Msg-Id, and
// the DELIVERIES log of what the receiver saw. It started as the publishing subset of loop-worker's events package.
//
// The wire format is what the dispatcher reads: subject github.webhook.<event>, the raw payload as the message body,
// and headers Nats-Msg-Id and X-GitHub-Delivery (the delivery ID), X-GitHub-Event and Traceparent. The raw payload is
// published because the dispatcher's routing fields come from it; loop-worker's reduced event does not carry them.
// The stream is new (loop-worker's EVENTS holds seven days of reduced events the dispatcher cannot route).
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	StreamName = "GITHUB"
	Subject    = "github.webhook.>"
	// HeaderEvent, HeaderDelivery and HeaderTraceparent are the message headers the dispatcher reads.
	HeaderEvent       = "X-GitHub-Event"
	HeaderDelivery    = "X-GitHub-Delivery"
	HeaderTraceparent = "Traceparent"
)

// Event is one delivery reduced to what the edge itself needs: the repository filter and the span keys.
type Event struct {
	Traceparent string `json:"traceparent,omitempty"` // the webhook span that started this step
	DeliveryID  string `json:"delivery_id"`
	Event       string `json:"event"`
	Action      string `json:"action"`
	Repo        string `json:"repo"`
	PR          int    `json:"pr"`
	HeadSHA     string `json:"head_sha"`
	Branch      string `json:"branch"`
	Issue       int    `json:"issue"`
	Label       string `json:"label,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Conclusion  string `json:"conclusion,omitempty"`
	RunID       int64  `json:"run_id,omitempty"`
}

// Delivery is one GitHub webhook delivery as the receiver saw it.
type Delivery struct {
	ID         string    `json:"id"`          // X-GitHub-Delivery
	Event      string    `json:"event"`       // X-GitHub-Event
	Action     string    `json:"action"`      // payload action, may be empty
	Repo       string    `json:"repo"`        // owner/name
	PR         int       `json:"pr"`          // 0 when the event has no PR number
	ReceivedAt time.Time `json:"received_at"` //
	Verified   bool      `json:"verified"`    // the HMAC matched
	Published  bool      `json:"published"`   // JetStream acknowledged the publish
	Duplicate  bool      `json:"duplicate"`   // JetStream reported a duplicate (same Nats-Msg-Id)
	Note       string    `json:"note"`        // why it was refused, if it was
}

// Bus is a connection plus its JetStream context and the deliveries bucket.
type Bus struct {
	NC         *nats.Conn
	JS         nats.JetStreamContext
	deliveries nats.KeyValue // webhook deliveries by delivery id
}

// Connect connects and makes sure the stream and bucket exist. It retries until ctx ends, because the service may
// start before NATS does.
func Connect(ctx context.Context, url string) (*Bus, error) {
	var nc *nats.Conn
	var err error
	for {
		nc, err = nats.Connect(url, nats.MaxReconnects(-1), nats.ReconnectWait(time.Second), nats.Name("tbhbdev-events"))
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(time.Second):
		}
	}
	js, err := nc.JetStream()
	if err != nil {
		return nil, err
	}
	b := &Bus{NC: nc, JS: js}
	if _, err := js.StreamInfo(StreamName); err != nil {
		_, err = js.AddStream(&nats.StreamConfig{
			Name: StreamName, Subjects: []string{Subject}, Storage: nats.FileStorage,
			Retention: nats.LimitsPolicy, Duplicates: 24 * time.Hour, MaxAge: 7 * 24 * time.Hour,
		})
		if err != nil {
			return nil, fmt.Errorf("add stream: %w", err)
		}
	}
	if k, err := js.KeyValue("DELIVERIES"); err == nil {
		b.deliveries = k
	} else if b.deliveries, err = js.CreateKeyValue(&nats.KeyValueConfig{Bucket: "DELIVERIES", TTL: 7 * 24 * time.Hour, Storage: nats.FileStorage}); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Bus) Close() { b.NC.Close() }

// Publish puts one delivery's raw payload on the stream with the delivery ID as the message ID. Duplicate is true
// when JetStream had already seen that ID (GitHub's redelivery of the same GUID).
func (b *Bus) Publish(ev Event, body []byte) (dup bool, err error) {
	ack, err := b.JS.PublishMsg(&nats.Msg{
		Subject: "github.webhook." + ev.Event, Data: body,
		Header: nats.Header{
			nats.MsgIdHdr: []string{ev.DeliveryID}, HeaderDelivery: []string{ev.DeliveryID},
			HeaderEvent: []string{ev.Event}, HeaderTraceparent: []string{ev.Traceparent},
		},
	})
	if err != nil {
		return false, err
	}
	return ack.Duplicate, nil
}

func key(s string) string { return strings.NewReplacer(":", "_", " ", "_", "@", "_").Replace(s) }

func (b *Bus) RecordDelivery(d Delivery) {
	v, _ := json.Marshal(d)
	_, _ = b.deliveries.Put(key(d.ID), v)
}
