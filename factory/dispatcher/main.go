// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Command dispatcher routes GitHub webhook payloads to the issue, build and PR workflows.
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
	if len(args) == 0 || args[0] != "route" {
		return fmt.Errorf("usage: dispatcher route --kind <event> --delivery <id> <payload.json>")
	}
	fs := flag.NewFlagSet("route", flag.ContinueOnError)
	kind := fs.String("kind", "", "GitHub event name (X-GitHub-Event)")
	delivery := fs.String("delivery", "", "delivery ID (X-GitHub-Delivery)")
	addr := fs.String("temporal", "localhost:7233", "Temporal address; must be loopback")
	ns := fs.String("namespace", "default", "Temporal namespace")
	parks := fs.String("parks", ".parked", "directory for park records")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *kind == "" || *delivery == "" || fs.NArg() != 1 {
		return fmt.Errorf("need --kind, --delivery and one payload file")
	}
	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("refusing non-local Temporal address %q", *addr)
	}
	b, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	var payload obj
	if err := json.Unmarshal(b, &payload); err != nil {
		return err
	}
	rules, err := LoadRules(routesYAML)
	if err != nil {
		return err
	}
	c, err := client.Dial(client.Options{HostPort: *addr, Namespace: *ns})
	if err != nil {
		return err
	}
	defer c.Close()
	d := &Dispatcher{Rules: rules, Backend: TemporalBackend{c}, Parks: FileParks{*parks}, Log: slog.Default()}
	return d.Route(context.Background(), NewEvent(*kind, *delivery, payload))
}

func NewEvent(kind, delivery string, p obj) Event {
	return Event{Delivery: delivery, Kind: kind, Action: str(p, "action"), Sender: str(p, "sender", "login"), Fields: Fields(kind, p)}
}
