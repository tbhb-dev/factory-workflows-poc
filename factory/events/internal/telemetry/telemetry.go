// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package telemetry is the edge's OpenTelemetry: traces and metrics over OTLP/HTTP to a collector on loopback, the
// correlation keys on a span, and the traceparent that rides on an event. It is the subset of loop-worker's
// telemetry package the webhook receiver uses (no Temporal interceptor, no log bridge). SPIKE_OTEL=0 turns it off.
package telemetry

import (
	"context"
	"net/url"
	"os"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Init starts the providers and returns the flush function; with telemetry off it returns a no-op.
func Init(ctx context.Context, instance, build string) (shutdown func(context.Context), err error) {
	shutdown = func(context.Context) {}
	if os.Getenv("SPIKE_OTEL") == "0" {
		return shutdown, nil
	}
	ep := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if ep == "" {
		ep = "http://127.0.0.1:4318"
	}
	// Nothing leaves the machine: refuse any endpoint that is not loopback or the compose service.
	if !localEndpoint(ep) {
		return shutdown, nil
	}
	res, err := resource.New(ctx, resource.WithAttributes(
		attribute.String("service.name", "tbhbdev-events"),
		attribute.String("service.instance.id", instance),
		attribute.String("spike.build", build)))
	if err != nil {
		return shutdown, err
	}
	te, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(ep+"/v1/traces"))
	if err != nil {
		return shutdown, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(te, sdktrace.WithBatchTimeout(3*time.Second)))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	me, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(ep+"/v1/metrics"),
		otlpmetrichttp.WithTemporalitySelector(sdkmetric.DeltaTemporalitySelector))
	if err != nil {
		return shutdown, err
	}
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res),
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(me, sdkmetric.WithInterval(10*time.Second))))
	otel.SetMeterProvider(mp)
	return func(ctx context.Context) { _ = tp.Shutdown(ctx); _ = mp.Shutdown(ctx) }, nil
}

// localEndpoint reports whether the endpoint URL's hostname is exactly loopback or the compose service.
func localEndpoint(ep string) bool {
	u, err := url.Parse(ep)
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "otelcol":
		return true
	}
	return false
}

// Tracer is the service's own tracer.
func Tracer() trace.Tracer { return otel.Tracer("tbhbdev-events") }

var counters sync.Map

// Count adds 1 to the named counter with the given attribute pairs (k, v, k, v...). Labels are low-cardinality.
func Count(ctx context.Context, name string, kv ...string) {
	c, ok := counters.Load(name)
	if !ok {
		nc, err := otel.Meter("tbhbdev-events").Int64Counter(name)
		if err != nil {
			return
		}
		c, _ = counters.LoadOrStore(name, nc)
	}
	attrs := make([]attribute.KeyValue, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		attrs = append(attrs, attribute.String(kv[i], kv[i+1]))
	}
	c.(metric.Int64Counter).Add(ctx, 1, metric.WithAttributes(attrs...))
}

// Keys are the correlation keys of one span.
type Keys struct {
	Repo  string
	Issue int
	PR    int
	Head  string
}

// Attrs returns the keys as span attributes (always all six, as loop-worker's did, so a reader can rely on them).
func (k Keys) Attrs() []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("spike.repo", k.Repo), attribute.Int("spike.issue", k.Issue), attribute.Int("spike.pr", k.PR),
		attribute.String("spike.workflow_id", ""), attribute.String("spike.run_id", ""),
		attribute.String("spike.head_sha", k.Head)}
}

// Inject returns the W3C traceparent of the span in ctx, or "".
func Inject(ctx context.Context) string {
	m := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, m)
	return m.Get("traceparent")
}
