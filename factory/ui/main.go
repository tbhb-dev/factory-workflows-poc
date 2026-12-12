// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Command ui serves the read-only web UI of the factory workflows on loopback.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"go.temporal.io/sdk/client"

	"github.com/tbhb-dev/pr-workflow-spike/factory/ui/internal/ui"
)

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ui:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("ui", flag.ContinueOnError)
	addr := fs.String("addr", env("SPIKE_UI_ADDR", "127.0.0.1:8190"), "listen address (loopback only)")
	temporal := fs.String("temporal", env("TEMPORAL_ADDRESS", "127.0.0.1:7233"), "Temporal address")
	namespace := fs.String("namespace", env("TEMPORAL_NAMESPACE", "default"), "Temporal namespace")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := client.Dial(client.Options{HostPort: *temporal, Namespace: *namespace})
	if err != nil {
		return fmt.Errorf("temporal: %w", err)
	}
	defer c.Close()
	ui.BuildID = os.Getenv("SPIKE_BUILD_ID")
	slog.Info("serving", "addr", *addr, "temporal", *temporal, "namespace", *namespace)
	return ui.ListenLocal(ctx, *addr, ui.New(ui.NewTemporalSource(c, *namespace)))
}
