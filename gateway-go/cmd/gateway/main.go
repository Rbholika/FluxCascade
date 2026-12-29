// Command gateway is the FluxCascade HTTP gateway. main does wiring only
// (docs/03-LLD.md §3.1): config, telemetry, providers, router, server, then
// serve until a signal and shut down gracefully.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/httpapi"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider/openaicompat"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("invalid config", "err", err.Error())
		os.Exit(1)
	}

	level := slog.LevelInfo
	if cfg.Debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	// Telemetry: no-op unless OTEL_EXPORTER_OTLP_ENDPOINT is set.
	shutdownTracing, err := telemetry.Init(context.Background())
	if err != nil {
		log.Error("telemetry init failed", "err", err.Error())
		os.Exit(1)
	}

	rtr, err := buildRouter(cfg)
	if err != nil {
		log.Error("router build failed", "err", err.Error())
		os.Exit(1)
	}

	srv := httpapi.New(cfg, log, rtr)
	log.Info("starting fluxcascade gateway",
		"version", version,
		"addr", cfg.ListenAddr,
		"api_keys", len(cfg.APIKeys),
		"providers", len(cfg.Providers),
		"otel", os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "",
		"debug", cfg.Debug,
	)

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serveErr:
		log.Error("server failed", "err", err.Error())
		os.Exit(1)
	case <-ctx.Done():
		log.Info("shutdown signal received")
	}

	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "err", err.Error())
	}
	if err := shutdownTracing(shutdownCtx); err != nil {
		log.Error("tracing shutdown failed", "err", err.Error())
	}
	log.Info("stopped")
}

// buildRouter constructs providers from config. STEP-04 only handles the
// openai wire (openaicompat → mock/Groq); the anthropic adapter (Ollama) comes
// in STEP-14.
func buildRouter(cfg *config.Config) (*router.Router, error) {
	var ps []provider.Provider
	for _, spec := range cfg.Providers {
		switch spec.Wire {
		case "openai":
			// Real Groq key would come from the environment later; the mock
			// needs none.
			ps = append(ps, openaicompat.New(spec.Name, spec.URL, spec.Model, "", &http.Client{Transport: otelTransport()}))
		default:
			return nil, fmt.Errorf("provider %q: wire %q not supported yet (STEP-14)", spec.Name, spec.Wire)
		}
	}
	if len(ps) == 0 {
		return nil, fmt.Errorf("no providers configured")
	}
	return router.New(ps...), nil
}

// otelTransport instruments the outbound HTTP client so upstream calls appear
// as child spans and carry the W3C traceparent header.
func otelTransport() http.RoundTripper {
	return telemetry.NewTransport(http.DefaultTransport)
}
