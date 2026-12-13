// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Command dispatcher routes GitHub webhook payloads to the issue, build and PR workflows. `route` routes one payload
// file; `serve` consumes the webhook edge's deliveries from NATS.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"go.temporal.io/sdk/client"
)

//go:embed routes.yaml
var routesYAML []byte

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dispatcher:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && args[0] == "serve" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return serve(ctx, args[1:])
	}
	if len(args) == 0 || args[0] != "route" {
		return fmt.Errorf("usage: dispatcher route --kind <event> --delivery <id> <payload.json> | dispatcher serve")
	}
	fs := flag.NewFlagSet("route", flag.ContinueOnError)
	kind := fs.String("kind", "", "GitHub event name (the Event-Name header)")
	delivery := fs.String("delivery", "", "delivery ID (the Event-Delivery header)")
	addr, ns, parks, todo := commonFlags(fs)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *kind == "" || *delivery == "" || fs.NArg() != 1 {
		return fmt.Errorf("need --kind, --delivery and one payload file")
	}
	b, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	var payload obj
	if err := json.Unmarshal(b, &payload); err != nil {
		return err
	}
	d, closeFn, err := newDispatcher(*addr, *ns, *parks, *todo)
	if err != nil {
		return err
	}
	defer closeFn()
	return d.Route(context.Background(), NewEvent(*kind, *delivery, payload))
}

// commonFlags are the flags both subcommands share. The Temporal address defaults to TEMPORAL_ADDRESS.
func commonFlags(fs *flag.FlagSet) (addr, ns, parks, todo *string) {
	def := os.Getenv("TEMPORAL_ADDRESS")
	if def == "" {
		def = "localhost:7233"
	}
	return fs.String("temporal", def, "Temporal address (default $TEMPORAL_ADDRESS); must be loopback"),
		fs.String("namespace", "default", "Temporal namespace"),
		fs.String("parks", ".parked", "directory for park records"),
		fs.String("todo-status-id", os.Getenv("TODO_STATUS_ID"), "native Status ID or name of Todo, as an issues status_changed carries it (default $TODO_STATUS_ID); any other Status change is dropped")
}

// newDispatcher dials Temporal (loopback only) and builds the dispatcher over the embedded rules.
func newDispatcher(addr, ns, parks, todo string) (*Dispatcher, func(), error) {
	if todo == "" { // deployed `serve` commands don't pass the flag yet: fail closed, and say so
		slog.Warn("no --todo-status-id: every issues status_changed is dropped, so Todo can't request work")
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, nil, err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, nil, fmt.Errorf("refusing non-local Temporal address %q", addr)
	}
	rules, err := LoadRules(routesYAML)
	if err != nil {
		return nil, nil, err
	}
	c, err := client.Dial(client.Options{HostPort: addr, Namespace: ns})
	if err != nil {
		return nil, nil, err
	}
	return &Dispatcher{Rules: rules, TodoStatusID: todo, Backend: TemporalBackend{C: c, Namespace: ns}, Parks: FileParks{parks}, Log: slog.Default()}, c.Close, nil
}

func NewEvent(kind, delivery string, p obj) Event {
	return Event{Delivery: delivery, Kind: kind, Action: str(p, "action"), Sender: str(p, "sender", "login"), Fields: Fields(kind, p)}
}
