// Command mockupstream runs two deterministic mock providers: OpenAI chat on
// :8081 and Anthropic messages on :8082 (docs/05 §5.3). Per-request behavior is
// set with the X-Mock-Profile header; env vars give the base profile. These
// mocks are the default upstream for tests and most benchmarks, so runs are
// free and reproducible.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/mock"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	base := baseProfileFromEnv()

	openaiAddr := getenv("FLUX_MOCK_OPENAI_ADDR", "127.0.0.1:8081")
	anthropicAddr := getenv("FLUX_MOCK_ANTHROPIC_ADDR", "127.0.0.1:8082")

	openaiMux := http.NewServeMux()
	openaiMux.HandleFunc("POST /v1/chat/completions", mock.OpenAIHandler(base))
	anthropicMux := http.NewServeMux()
	anthropicMux.HandleFunc("POST /v1/messages", mock.AnthropicHandler(base))

	srvs := []*http.Server{
		{Addr: openaiAddr, Handler: openaiMux},
		{Addr: anthropicAddr, Handler: anthropicMux},
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, len(srvs))
	for _, s := range srvs {
		s := s
		go func() {
			log.Info("mock listening", "addr", s.Addr)
			if err := s.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				errc <- err
			}
		}()
	}

	select {
	case err := <-errc:
		log.Error("mock server failed", "err", err.Error())
		os.Exit(1)
	case <-ctx.Done():
		log.Info("shutdown signal received")
	}

	shctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range srvs {
		_ = s.Shutdown(shctx)
	}
	log.Info("stopped")
}

// baseProfileFromEnv reads FLUX_MOCK_* overrides over the default profile.
func baseProfileFromEnv() mock.Profile {
	p := mock.DefaultProfile()
	if v, ok := atoi(os.Getenv("FLUX_MOCK_TTFT_MS")); ok {
		p.TTFTms = v
	}
	if v, ok := atoi(os.Getenv("FLUX_MOCK_INTER_TOKEN_MS")); ok {
		p.InterTokenMs = v
	}
	if v, ok := atoi(os.Getenv("FLUX_MOCK_TOKENS")); ok {
		p.Tokens = v
	}
	if v, ok := atoi(os.Getenv("FLUX_MOCK_SEED")); ok {
		p.Seed = int64(v)
	}
	// Script a tool call for the base profile (STEP-11): used to exercise the
	// gateway's deref loop end-to-end, since the gateway does not forward the
	// per-request X-Mock-Profile header to its upstream.
	if name := os.Getenv("FLUX_MOCK_TOOL_CALL_NAME"); name != "" {
		p.ToolCall = &mock.ScriptedToolCall{
			Name:      name,
			Arguments: getenv("FLUX_MOCK_TOOL_CALL_ARGS", "{}"),
		}
	}
	// Multi-turn scripted mode (STEP-15): a directory of task files the mock
	// replays, keyed by a "[fluxbench:<id>]" marker in the forwarded request.
	p.ScriptDir = os.Getenv("FLUX_MOCK_SCRIPT_DIR")
	p.CaptureDir = os.Getenv("FLUX_MOCK_CAPTURE_DIR") // test aid: dump forwarded bodies
	// Gemini-3-like thought-signature enforcement (STEP-17): emit an opaque
	// signature on every tool call and 400 a follow-up that fails to echo it.
	p.RequireSignature = os.Getenv("FLUX_MOCK_REQUIRE_SIGNATURE") != ""
	return p
}

func atoi(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
