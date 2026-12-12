// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Command tbhbdev-events receives GitHub webhooks, as the production events service does: it verifies the HMAC
// signature and publishes the body unchanged on events.github.<event> in NATS JetStream, with the delivery metadata in
// headers and github:<delivery> as the message ID, so JetStream drops a redelivery. The dispatcher consumes the stream.
// It also redelivers the App's failed deliveries on a schedule, since GitHub never retries them.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/connect"
	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/events"
	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/hookapp"
	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/redeliver"
	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/telemetry"
	"github.com/tbhb-dev/pr-workflow-spike/factory/events/internal/webhook"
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
		fmt.Fprintln(os.Stderr, "tbhbdev-events:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("tbhbdev-events", flag.ContinueOnError)
	addr := fs.String("addr", env("SPIKE_WEBHOOK_ADDR", "127.0.0.1:8080"), "listen address")
	repo := fs.String("repo", os.Getenv("SPIKE_REPO"), "owner/name; deliveries for other repositories are accepted and dropped")
	secretFile := fs.String("secret-file", os.Getenv("SPIKE_WEBHOOK_SECRET_FILE"), "file holding the webhook secret")
	natsURL := fs.String("nats", env("NATS_URL", "nats://127.0.0.1:4222"), "NATS URL")
	instance := fs.String("instance", "edge", "instance name, on telemetry")
	redeliverEvery := fs.Duration("redeliver", 60*time.Second, "how often failed deliveries are redelivered; 0 turns it off (env SPIKE_T_REDELIVER)")
	if v := os.Getenv("SPIKE_T_REDELIVER"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			*redeliverEvery = d
		}
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *repo == "" || *secretFile == "" {
		return fmt.Errorf("need --repo (SPIKE_REPO) and --secret-file (SPIKE_WEBHOOK_SECRET_FILE)")
	}
	build := os.Getenv("SPIKE_BUILD_ID")
	log := slog.New(slog.NewTextHandler(os.Stderr, nil)).With("instance", *instance)
	flush, err := telemetry.Init(ctx, *instance, build)
	if err != nil {
		log.Warn("telemetry did not start; running without it", "error", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		flush(sctx)
	}()
	secret, err := os.ReadFile(*secretFile)
	if err != nil {
		return fmt.Errorf("webhook secret: %w", err)
	}
	bus, err := events.Connect(ctx, *natsURL)
	if err != nil {
		return fmt.Errorf("nats: %w", err)
	}
	defer bus.Close()
	if *redeliverEvery > 0 {
		gh, err := appClient(ctx)
		if err != nil {
			return err
		}
		go (&redeliver.Redeliverer{GH: gh, Log: log}).Run(ctx, *redeliverEvery)
	}
	srv := &http.Server{Addr: *addr, Handler: webhook.Handler([]byte(strings.TrimSpace(string(secret))), *repo, bus), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("serving", "addr", *addr, "repo", *repo, "nats", *natsURL, "redeliver", *redeliverEvery)
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(sctx)
	case err := <-errc:
		return err
	}
}

// appClient builds the App's client for redelivery. The key comes from 1Password Connect (SPIKE_APP_OP_REF,
// "vault/item" with app_id and private_key) and stays in memory, or from SPIKE_GITHUB_APP_KEY_FILE (tests only).
func appClient(ctx context.Context) (*hookapp.Client, error) {
	appID, key := os.Getenv("SPIKE_GITHUB_APP_ID"), []byte(nil)
	if ref := os.Getenv("SPIKE_APP_OP_REF"); ref != "" {
		vault, item, ok := strings.Cut(ref, "/")
		if !ok {
			return nil, fmt.Errorf("SPIKE_APP_OP_REF must be vault/item")
		}
		cc, err := connect.FromHost()
		if err != nil {
			return nil, err
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		f, err := cc.Fields(rctx, vault, item, "app_id", "private_key")
		if err != nil {
			return nil, err
		}
		appID, key = strings.TrimSpace(f["app_id"]), []byte(connect.RebuildPEM(f["private_key"]))
	} else if kf := os.Getenv("SPIKE_GITHUB_APP_KEY_FILE"); kf != "" {
		b, err := os.ReadFile(kf)
		if err != nil {
			return nil, fmt.Errorf("cannot read the app private key file")
		}
		key = b
	}
	if appID == "" || len(key) == 0 {
		return nil, fmt.Errorf("redelivery needs the App: set SPIKE_GITHUB_APP_ID and SPIKE_APP_OP_REF (or SPIKE_GITHUB_APP_KEY_FILE), or SPIKE_T_REDELIVER=0")
	}
	return hookapp.New(appID, key)
}
