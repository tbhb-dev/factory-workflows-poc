// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/nats-io/nats.go"
)

// The wire format is the production events service's, which factory/events mirrors: the verified body unchanged on
// events.github.<event> in the EVENTS stream, with the event name and delivery ID in headers.
const (
	streamName     = "EVENTS"
	subject        = "events.github.>"
	headerEvent    = "Event-Name"
	headerDelivery = "Event-Delivery"
)

// router is what serve needs from a dispatcher; *Dispatcher satisfies it.
type router interface {
	Route(ctx context.Context, e Event) error
}

// handle routes one message. Retry is true when the message should be redelivered (a transient Temporal outcome);
// a message that cannot be decoded is dropped for good, since redelivery would not change it.
func handle(ctx context.Context, d router, log *slog.Logger, kind, delivery string, body []byte) (retry bool) {
	var payload obj
	if kind == "" || delivery == "" || json.Unmarshal(body, &payload) != nil {
		log.Warn("undecodable delivery dropped", "kind", kind, "delivery", delivery)
		return false
	}
	if err := d.Route(ctx, NewEvent(kind, delivery, payload)); err != nil {
		log.Warn("routing pending; will redeliver", "kind", kind, "delivery", delivery, "err", err)
		return true
	}
	log.Info("routed", "kind", kind, "action", str(payload, "action"), "delivery", delivery)
	return false
}

// serve consumes the EVENTS stream with a durable consumer named by --durable, one message at a time, and acks
// each only after Route returned (parked outcomes are recorded and acked; transient ones are nak'd).
func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr, ns, parks, todo := commonFlags(fs)
	natsURL := fs.String("nats", envOr("NATS_URL", "nats://127.0.0.1:4222"), "NATS URL (default $NATS_URL)")
	durable := fs.String("durable", "dispatcher", "durable consumer name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	log := slog.Default()
	d, closeFn, err := newDispatcher(*addr, *ns, *parks, *todo)
	if err != nil {
		return err
	}
	defer closeFn()
	nc, err := nats.Connect(*natsURL, nats.MaxReconnects(-1), nats.ReconnectWait(time.Second), nats.Name("dispatcher"))
	for err != nil { // the service may start before NATS does
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Second):
		}
		nc, err = nats.Connect(*natsURL, nats.MaxReconnects(-1), nats.ReconnectWait(time.Second), nats.Name("dispatcher"))
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		return err
	}
	for { // the edge creates the stream; wait for it rather than create a second definition
		if _, err = js.StreamInfo(streamName); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("stream %s: %w", streamName, err)
		case <-time.After(time.Second):
		}
	}
	sub, err := js.Subscribe(subject, func(m *nats.Msg) {
		if handle(ctx, d, log, m.Header.Get(headerEvent), m.Header.Get(headerDelivery), m.Data) {
			_ = m.NakWithDelay(2 * time.Second)
			return
		}
		_ = m.AckSync()
	}, nats.BindStream(streamName), nats.Durable(*durable), nats.ManualAck(), nats.AckExplicit(), nats.MaxAckPending(1), nats.AckWait(30*time.Second), nats.DeliverAll())
	if err != nil {
		return err
	}
	log.Info("serving", "nats", *natsURL, "temporal", *addr, "stream", streamName, "durable", *durable, "parks", *parks)
	<-ctx.Done()
	return sub.Drain()
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
