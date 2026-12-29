// Command gateway is the FluxCascade HTTP gateway. main does wiring only
// (docs/03-LLD.md §3.1): load config, build the server, serve until a signal,
// then shut down gracefully.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/httpapi"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cfg, err := config.Load()
	if err != nil {
		// Fail fast on bad config; use a plain logger since cfg isn't trusted.
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("invalid config", "err", err.Error())
		os.Exit(1)
	}

	level := slog.LevelInfo
	if cfg.Debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	srv := httpapi.New(cfg, log)
	// Log only the COUNT of keys, never the keys themselves (T4).
	log.Info("starting fluxcascade gateway",
		"version", version,
		"addr", cfg.ListenAddr,
		"api_keys", len(cfg.APIKeys),
		"max_body_bytes", cfg.MaxBodyBytes,
		"debug", cfg.Debug,
	)

	// Serve in the background; a clean Shutdown returns ErrServerClosed.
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

	stop() // stop catching signals so a second Ctrl-C force-quits
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed", "err", err.Error())
		os.Exit(1)
	}
	log.Info("stopped")
}
