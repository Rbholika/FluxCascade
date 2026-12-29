// Package telemetry sets up OpenTelemetry tracing (OTLP/HTTP → Jaeger, profile
// obs) and the X-Flux-* response headers (docs/11-OBSERVABILITY.md). When no
// OTLP endpoint is configured it installs a no-op provider, so tests and CI are
// hermetic — they never need Jaeger (defend-it).
//
// Package paths and API verified against the official docs (V12):
//   - https://opentelemetry.io/docs/languages/go/
//   - https://pkg.go.dev/go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp
//   - https://pkg.go.dev/go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp
package telemetry

import (
	"context"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// ServiceName is the resource service.name for all gateway spans.
const ServiceName = "flux-gateway"

// Init installs the global tracer provider and the W3C propagator and returns a
// shutdown func that flushes spans. If OTEL_EXPORTER_OTLP_ENDPOINT is unset, the
// global provider stays the SDK's no-op and shutdown is a no-op.
func Init(ctx context.Context) (shutdown func(context.Context) error, err error) {
	// Always set the propagator so traceparent flows on outbound calls even in
	// no-op mode (it just won't carry a sampled trace).
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))

	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}

	// otlptracehttp.New reads OTEL_EXPORTER_OTLP_ENDPOINT; an http:// scheme in
	// that value is sent as plaintext (the scheme governs TLS), so no
	// WithInsecure is needed for a local Jaeger on http://localhost:4318.
	exp, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}

	// service.name is the OTel semantic-convention resource attribute; set it
	// directly to avoid coupling to a specific semconv package version.
	res, err := resource.New(ctx, resource.WithAttributes(
		attribute.String("service.name", ServiceName),
	))
	if err != nil {
		return nil, err
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)
	return tp.Shutdown, nil
}

// Tracer returns the gateway's named tracer.
func Tracer() trace.Tracer { return otel.Tracer("fluxcascade/gateway") }
