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
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/chaos"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/compiler"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/deref"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/httpapi"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/offload"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider/anthropiccompat"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider/openaicompat"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/session"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/toolsel"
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

	// The session store is created before the router so the D28 warmth oracle
	// (which reads served-prefix metadata from Redis) can be wired into it.
	store := session.NewRedisStore(cfg.RedisAddr, cfg.TaskTTL, cfg.RefTTL)
	defer store.Close()

	rtr, err := buildRouter(cfg, warmOracle{store: store})
	if err != nil {
		log.Error("router build failed", "err", err.Error())
		os.Exit(1)
	}

	// Tool selection + working set (STEP-09). rootCtx bounds the catalog
	// refresher's lifetime; it is cancelled on shutdown.
	rootCtx, rootCancel := context.WithCancel(context.Background())
	defer rootCancel()

	otelClient := &http.Client{Transport: otelTransport()}
	retriever := toolsel.NewHTTPRetriever(cfg.RetrievalURL, otelClient, cfg.RetrieveTimeout)
	catalog := toolsel.NewHTTPCatalog(cfg.RetrievalURL, &http.Client{Transport: otelTransport(), Timeout: 10 * time.Second}, log)
	// Load the catalog once so full_catalog / core_plus_search work immediately;
	// a failure is non-fatal (those two strategies serve empty until a refresh
	// succeeds; per_turn / per_task don't need the catalog to retrieve).
	if err := catalog.Refresh(rootCtx); err != nil {
		log.Warn("initial catalog load failed; retrying on the refresh timer", "err", err.Error())
	}
	catalog.StartRefresher(rootCtx, cfg.CatalogRefresh)

	selector := toolsel.NewSelector(toolsel.Config{
		DefaultStrategy: cfg.DefaultStrategy, AllowOverrides: cfg.AllowOverrides,
		K: cfg.RetrieveK, Mode: cfg.RetrieveMode,
	}, catalog, retriever, store, log)

	comp := compiler.New(nil, "") // default volatile patterns, system-suffix placement
	off := offload.New(store, cfg.OffloadThreshold, cfg.OffloadPreviewChars, cfg.OffloadPreviewKeys)
	loop := deref.New(cfg.DerefMaxHops, store, log)
	srv := httpapi.New(cfg, log, httpapi.Deps{
		Router: rtr, Selector: selector, Compiler: comp, Offloader: off, DerefLoop: loop,
		ServeStore: store, // D28: record which provider served each prefix (warmth)
	})
	srv.AddReadyCheck(httpapi.ReadyCheck{Name: "redis", Check: store.Ping})
	srv.AddReadyCheck(httpapi.ReadyCheck{Name: "retrieval", Check: retrievalHealth(otelClient, cfg.RetrievalURL)})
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

// buildRouter constructs providers from config. The openai wire goes through
// openaicompat (mock/Groq); the anthropic wire through anthropiccompat (mock
// now, Ollama in STEP-14). A single canonical pipeline feeds either, so an
// OpenAI-format client can be served by an Anthropic upstream just by config.
func buildRouter(cfg *config.Config, oracle router.WarmOracle) (*router.Router, error) {
	// Trace replay (Part C): load the recorded TTFT trace once, up front, if any
	// chaos profile asks for it. File I/O stays out of config; a bad file fails fast
	// here rather than silently falling back to the synthetic model.
	var chaosTrace *chaos.Trace
	if cfg.ChaosTraceFile != "" {
		t, err := chaos.LoadTrace(cfg.ChaosTraceFile)
		if err != nil {
			return nil, fmt.Errorf("FLUX_CHAOS_TRACE_FILE: %w", err)
		}
		chaosTrace = t
	}
	var ps []provider.Provider
	for _, spec := range cfg.Providers {
		// Resolve the API key from its env var NAME. A routed provider that
		// declares a key env but has it unset is a fatal misconfiguration — fail
		// fast so we never silently send keyless requests to a real provider.
		var key string
		if spec.KeyEnv != "" {
			key = os.Getenv(spec.KeyEnv)
			if key == "" {
				return nil, fmt.Errorf("provider %q: %s is not set", spec.Name, spec.KeyEnv)
			}
		}

		var p provider.Provider
		switch spec.Wire {
		case "openai":
			// spec.Path lets Gemini use /chat/completions (V2); Groq/mock use the default.
			p = openaicompat.NewWithPath(spec.Name, spec.URL, spec.Model, key, spec.Path, &http.Client{Transport: otelTransport()})
		case "anthropic":
			p = anthropiccompat.New(spec.Name, spec.URL, spec.Model, key, 0, &http.Client{Transport: otelTransport()})
		default:
			return nil, fmt.Errorf("provider %q: wire %q not supported", spec.Name, spec.Wire)
		}

		// Chaos is a decorator: wrap the provider so faults ride the exact same
		// request path (D11). Seeded for reproducibility.
		if prof, ok := cfg.Chaos[spec.Name]; ok {
			p = chaos.New(p, chaos.Profile{
				P429:          prof.P429,
				RetryAfterS:   prof.RetryAfterS,
				ExtraTTFTMs:   prof.ExtraTTFTMs,
				PMidstreamCut: prof.PMidstreamCut,
				Window:        prof.Window,
				PTTFTTail:     prof.PTTFTTail,
				TailTTFTMs:    prof.TailTTFTMs,
				JitterTTFTMs:  prof.JitterTTFTMs,
				CacheAware:    prof.CacheAware,
				TraceReplay:   prof.TraceReplay,
				Trace:         chaosTrace, // nil unless FLUX_CHAOS_TRACE_FILE is set
			}, cfg.ChaosSeed)
		}
		ps = append(ps, p)
	}
	if len(ps) == 0 {
		return nil, fmt.Errorf("no providers configured")
	}
	return router.NewWithOptions(router.Options{
		TTFTSLA:         cfg.TTFTSLA,
		BreakerFailures: cfg.BreakerFailures,
		BreakerCooldown: cfg.BreakerCooldown,
		// D28 hedging: off unless FLUX_HEDGE_ENABLED. Mock-only in v1 (quota).
		Hedge: router.HedgeOptions{
			Enabled:       cfg.HedgeEnabled,
			Budget:        cfg.HedgeBudget,
			MinSamples:    cfg.HedgeMinSamples,
			StaticDelay:   cfg.HedgeStaticDelay,
			SkipWarm:      cfg.HedgeSkipWarm,
			Oracle:        oracle,
			DelayRule:     cfg.HedgeDelayRule,
			GapRatio:      cfg.HedgeGapRatio,
			GapMinSamples: cfg.HedgeGapMinSamp,
		},
	}, ps...), nil
}

// warmOracle adapts the session store's ServedBy to router.WarmOracle: a prefix
// is warm for a provider if that same provider served it within the warm TTL
// (D28). The read is best-effort — a Redis miss or error reads as cold.
type warmOracle struct{ store *session.RedisStore }

func (o warmOracle) Warm(ctx context.Context, prefixHash, provider string) bool {
	p, ok := o.store.ServedBy(ctx, prefixHash)
	return ok && p == provider
}

// otelTransport instruments the outbound HTTP client so upstream calls appear
// as child spans and carry the W3C traceparent header.
func otelTransport() http.RoundTripper {
	return telemetry.NewTransport(http.DefaultTransport)
}

// retrievalHealth returns a /readyz probe that GETs retrieval-py's /healthz.
func retrievalHealth(client *http.Client, baseURL string) func(context.Context) error {
	return func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/healthz", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("retrieval healthz status %d", resp.StatusCode)
		}
		return nil
	}
}
