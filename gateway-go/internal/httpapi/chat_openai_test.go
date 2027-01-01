package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	noopotel "go.opentelemetry.io/otel/trace/noop"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
)

// fakeProvider is a scripted upstream for handler tests.
type fakeProvider struct {
	name      string
	events    []canonical.Event
	block     bool  // after scripted events, block until ctx is cancelled
	streamErr error // if set, Stream returns this before any event (a failover candidate / rejection)
}

func (f *fakeProvider) Name() string               { return f.name }
func (f *fakeProvider) Wire() canonical.WireFormat { return canonical.WireOpenAI }
func (f *fakeProvider) Stream(context.Context, *canonical.Request) (provider.EventStream, error) {
	if f.streamErr != nil {
		return nil, f.streamErr
	}
	return &fakeStream{events: f.events, block: f.block}, nil
}

type fakeStream struct {
	events []canonical.Event
	i      int
	block  bool
}

func (s *fakeStream) Next(ctx context.Context) (canonical.Event, error) {
	if s.i < len(s.events) {
		ev := s.events[s.i]
		s.i++
		return ev, nil
	}
	if s.block {
		<-ctx.Done()
		return canonical.Event{}, ctx.Err()
	}
	return canonical.Event{}, io.EOF
}
func (s *fakeStream) Close() error { return nil }

func chatServer(t *testing.T, p provider.Provider) *Server {
	t.Helper()
	cfg := &config.Config{ListenAddr: ":0", APIKeys: []config.APIKey{{Key: "devkey", Mask: 1}}, MaxBodyBytes: 1 << 20}
	return New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{Router: router.New(p)})
}

func chatRequest(stream bool) *http.Request {
	body := `{"model":"flux-auto","stream":` + boolStr(stream) + `,"messages":[{"role":"user","content":"hello"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	return req
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func TestChatStreamHeadersAndBody(t *testing.T) {
	p := &fakeProvider{name: "fake", events: []canonical.Event{
		{Type: canonical.EventTextDelta, Text: "hi"},
		{Type: canonical.EventUsage, Usage: &canonical.Usage{InputTokens: 2, OutputTokens: 1}},
		{Type: canonical.EventDone},
	}}
	s := chatServer(t, p)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, chatRequest(true))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	h := rec.Header()
	if h.Get("X-Flux-Provider") != "fake" {
		t.Errorf("X-Flux-Provider = %q, want fake", h.Get("X-Flux-Provider"))
	}
	if h.Get("X-Flux-Failover") != "0" {
		t.Errorf("X-Flux-Failover = %q, want 0", h.Get("X-Flux-Failover"))
	}
	if h.Get("X-Flux-Session-Id") == "" {
		t.Error("X-Flux-Session-Id not set")
	}
	if h.Get("X-Flux-Attempts") != "fake:ok" {
		t.Errorf("X-Flux-Attempts = %q, want fake:ok", h.Get("X-Flux-Attempts"))
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"content":"hi"`) || !strings.Contains(body, "[DONE]") {
		t.Errorf("stream body missing token or [DONE]:\n%s", body)
	}
}

func TestChatUpstream4xxReachesClientAsThat4xx(t *testing.T) {
	// The single provider rejects the request with a 400 + a reason (e.g. Gemini's
	// missing-thought_signature). The client must see that 400 and the reason, NOT
	// a blanket 503 all_providers_failed (STEP-13: a 4xx is not a failover case).
	p := &fakeProvider{name: "gemini",
		streamErr: provider.NewRejected(http.StatusBadRequest, "Function call is missing a thought_signature")}
	s := chatServer(t, p)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, chatRequest(false))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (got body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "thought_signature") {
		t.Errorf("client response missing the upstream reason:\n%s", body)
	}
	if strings.Contains(body, "all_providers_failed") {
		t.Errorf("a 4xx was masked as all_providers_failed:\n%s", body)
	}
	if !strings.Contains(body, "upstream_rejected") {
		t.Errorf("expected flux_code upstream_rejected:\n%s", body)
	}
}

func TestChatAll429ReturnsRateLimitNot503(t *testing.T) {
	// The single provider is rate-limited and there is no backup (the select
	// scenario). The client must see a 429 + Retry-After so it can pace and retry,
	// NOT a 503 all_providers_failed (STEP-17). This is the row the third run hit.
	p := &fakeProvider{name: "gemini", streamErr: provider.NewRateLimited(7 * time.Second)}
	s := chatServer(t, p)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, chatRequest(false))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (body: %s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "7" {
		t.Errorf("Retry-After = %q, want 7", got)
	}
	body := rec.Body.String()
	if strings.Contains(body, "all_providers_failed") {
		t.Errorf("a 429 was masked as all_providers_failed:\n%s", body)
	}
	if !strings.Contains(body, "rate_limited") {
		t.Errorf("expected flux_code rate_limited:\n%s", body)
	}
}

func TestChatNonStreamJSON(t *testing.T) {
	p := &fakeProvider{name: "fake", events: []canonical.Event{
		{Type: canonical.EventTextDelta, Text: "hel"},
		{Type: canonical.EventTextDelta, Text: "lo"},
		{Type: canonical.EventUsage, Usage: &canonical.Usage{InputTokens: 2, OutputTokens: 2}},
		{Type: canonical.EventDone},
	}}
	s := chatServer(t, p)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, chatRequest(false))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"content":"hello"`) || !strings.Contains(body, `"chat.completion"`) {
		t.Errorf("non-stream body wrong:\n%s", body)
	}
}

// chatServerDebugTiming is chatServer with FLUX_DEBUG_TIMING on.
func chatServerDebugTiming(t *testing.T, p provider.Provider) *Server {
	t.Helper()
	cfg := &config.Config{ListenAddr: ":0", APIKeys: []config.APIKey{{Key: "devkey", Mask: 1}}, MaxBodyBytes: 1 << 20, DebugTiming: true}
	return New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{Router: router.New(p)})
}

// TestChatDebugTimingHeaders checks the E28 instrumentation contract: the
// X-Flux-T-*-Ms per-component timing headers are echoed only when BOTH the server
// is configured for it (FLUX_DEBUG_TIMING) and the request opts in with
// X-Flux-Debug-Timing: 1 — and each then parses as a millisecond float. With the
// config off the request header is ignored (no leak on the production path). (The
// values are ~0 here because this server wires no selector/compiler/offload; the
// live breakdown is measured by `loadgen -timings`, docs/18.)
func TestChatDebugTimingHeaders(t *testing.T) {
	timingHdrs := []string{
		"X-Flux-T-Sel-Ms", "X-Flux-T-Store-Get-Ms", "X-Flux-T-Offload-Ms",
		"X-Flux-T-Compile-Ms", "X-Flux-T-Prep-Ms",
	}
	newEvents := func() []canonical.Event {
		return []canonical.Event{{Type: canonical.EventTextDelta, Text: "hi"}, {Type: canonical.EventDone}}
	}
	absent := func(t *testing.T, h http.Header, why string) {
		t.Helper()
		for _, k := range timingHdrs {
			if got := h.Get(k); got != "" {
				t.Errorf("%s: %s = %q, want absent", why, k, got)
			}
		}
	}

	// Config off + opt-in header: ignored (no headers).
	s := chatServer(t, &fakeProvider{name: "fake", events: newEvents()})
	req := chatRequest(false)
	req.Header.Set("X-Flux-Debug-Timing", "1")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	absent(t, rec.Header(), "config off + opt-in")

	// Config on but no opt-in header: still absent (request must ask).
	s = chatServerDebugTiming(t, &fakeProvider{name: "fake", events: newEvents()})
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, chatRequest(false))
	absent(t, rec.Header(), "config on + no opt-in")

	// Config on + opt-in: every timing header present and parses as a float (ms).
	s = chatServerDebugTiming(t, &fakeProvider{name: "fake", events: newEvents()})
	req = chatRequest(false)
	req.Header.Set("X-Flux-Debug-Timing", "1")
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	for _, h := range timingHdrs {
		got := rec.Header().Get(h)
		if got == "" {
			t.Errorf("config on + opt-in: %s missing", h)
			continue
		}
		if v, err := strconv.ParseFloat(got, 64); err != nil || v < 0 {
			t.Errorf("%s = %q, want a non-negative ms float", h, got)
		}
	}
}

func TestChatTraceIDMatchesSpan(t *testing.T) {
	// Install a real SDK tracer provider with an in-memory exporter so spans
	// get trace IDs; restore a no-op provider afterward.
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(exp)))
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(noopotel.NewTracerProvider()) })

	p := &fakeProvider{name: "fake", events: []canonical.Event{{Type: canonical.EventTextDelta, Text: "hi"}, {Type: canonical.EventDone}}}
	s := chatServer(t, p)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, chatRequest(true))

	hdr := rec.Header().Get("X-Flux-Trace-Id")
	if len(hdr) != 32 {
		t.Fatalf("X-Flux-Trace-Id = %q, want 32 hex chars", hdr)
	}

	spans := exp.GetSpans()
	var gotRequest, gotAttempt bool
	for _, sp := range spans {
		if sp.Name == "gateway.request" {
			gotRequest = true
			if sp.SpanContext.TraceID().String() != hdr {
				t.Errorf("header trace id %q != span trace id %q", hdr, sp.SpanContext.TraceID())
			}
		}
		if sp.Name == "router.attempt" {
			gotAttempt = true
		}
	}
	if !gotRequest || !gotAttempt {
		t.Errorf("missing spans: gateway.request=%v router.attempt=%v", gotRequest, gotAttempt)
	}
}

func TestChatClientCancelPropagates(t *testing.T) {
	p := &fakeProvider{name: "fake", block: true, events: []canonical.Event{{Type: canonical.EventTextDelta, Text: "hi"}}}
	s := chatServer(t, p)

	ctx, cancel := context.WithCancel(context.Background())
	req := chatRequest(true).WithContext(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		s.Handler().ServeHTTP(rec, req)
		close(done)
	}()

	time.Sleep(40 * time.Millisecond) // let the first event stream
	cancel()                          // simulate client disconnect

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return after client cancel (upstream not cancelled)")
	}
}
