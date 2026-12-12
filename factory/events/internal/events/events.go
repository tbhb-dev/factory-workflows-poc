// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package events is the service's JetStream side: the EVENTS stream and the publish of one envelope. The
// contract is the production events service's (tbhb-dev/tbhbdev factory/events): the verified body goes out
// unchanged on events.github.<event>, the delivery metadata is in headers, and the message ID is
// github:<delivery>, so JetStream drops a redelivery. The Postgres archive of production is not part of the PoC.
package events

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/envelope"
)

const (
	// StreamName is the stream of every event. The production service names it the same.
	StreamName = "EVENTS"
	// Subject is every subject of the stream.
	Subject = "events.>"

	publishTimeout = 5 * time.Second
	dedupeWindow   = 7 * 24 * time.Hour
	maxAge         = 30 * 24 * time.Hour
)

var (
	// ErrBodyConflict means a delivery ID was published before with another body.
	ErrBodyConflict = errors.New("a delivery with this ID was stored with another body")
	// ErrStoreLimit means the body is over the largest message the stream accepts.
	ErrStoreLimit = errors.New("the body is over the store limit")
)

// Bus is a connection plus its JetStream context.
type Bus struct {
	NC *nats.Conn
	JS nats.JetStreamContext
}

// streamConfig is the stream's definition: production's EVENTS, on one local server.
func streamConfig() *nats.StreamConfig {
	return &nats.StreamConfig{
		Name: StreamName, Subjects: []string{Subject}, Storage: nats.FileStorage, Retention: nats.LimitsPolicy,
		MaxMsgSize: envelope.MaxMessage, Duplicates: dedupeWindow, MaxAge: maxAge, AllowDirect: true,
	}
}

// Connect connects and makes sure the stream matches streamConfig. It retries until ctx ends, because the
// service may start before NATS does. A stream of the same name from before (loop-worker's, on events.github.>)
// is updated in place, so its messages stay.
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
	if _, err := js.StreamInfo(StreamName); errors.Is(err, nats.ErrStreamNotFound) {
		_, err = js.AddStream(streamConfig())
		if err != nil {
			return nil, fmt.Errorf("add stream: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("stream info: %w", err)
	} else if _, err := js.UpdateStream(streamConfig()); err != nil {
		return nil, fmt.Errorf("update stream: %w", err)
	}
	return b, nil
}

func (b *Bus) Close() { b.NC.Close() }

// Publish puts the envelope's body unchanged on its subject, with the metadata in headers and the delivery key as
// the message ID. A repeat of a delivery with the same body succeeds; another body fails with ErrBodyConflict.
// A publish that JetStream does not acknowledge within five seconds fails.
func (b *Bus) Publish(ctx context.Context, e envelope.Envelope) error {
	if len(e.Payload) > envelope.MaxBody {
		return ErrStoreLimit
	}
	msg := &nats.Msg{Subject: e.Subject(), Data: e.Payload, Header: nats.Header{}}
	for name, value := range e.Headers() {
		msg.Header.Set(name, value)
	}
	msg.Header.Set(nats.MsgIdHdr, e.DeliveryKey())
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	ack, err := b.JS.PublishMsg(msg, nats.Context(ctx))
	if err != nil {
		return fmt.Errorf("publish event: %w", err)
	}
	if !ack.Duplicate {
		return nil
	}
	stored, err := b.JS.GetMsg(ack.Stream, ack.Sequence, nats.Context(ctx))
	if err != nil {
		return fmt.Errorf("read the first copy of %s: %w", e.DeliveryKey(), err)
	}
	if stored.Header.Get(envelope.BodyHashHeader) != msg.Header.Get(envelope.BodyHashHeader) {
		return fmt.Errorf("%w: %s", ErrBodyConflict, e.DeliveryKey())
	}
	return nil
}
