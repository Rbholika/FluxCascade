package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	noopotel "go.opentelemetry.io/otel/trace/noop"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/deref"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/offload"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
)

// memStore implements both offload.RefStore and deref.RefResolver in memory.
type memStore struct {
	m  map[string][]byte
	ct map[string]string
}

func newMemStore() *memStore { return &memStore{m: map[string][]byte{}, ct: map[string]string{}} }

func (s *memStore) PutRef(_ context.Context, session, id string, content []byte, ctype string) error {
	s.m[session+"|"+id] = append([]byte(nil), content...)
	s.ct[session+"|"+id] = ctype
	return nil
}
func (s *memStore) GetRef(_ context.Context, session, id string) ([]byte, string, bool, error) {
	c, ok := s.m[session+"|"+id]
	return c, s.ct[session+"|"+id], ok, nil
}

// failingStore makes every ref operation fail, standing in for a Redis outage.
type failingStore struct{}

func (failingStore) PutRef(context.Context, string, string, []byte, string) error {
	return errFailStore
}
func (failingStore) GetRef(context.Context, string, string) ([]byte, string, bool, error) {
	return nil, "", false, errFailStore
}

var errFailStore = errorString("ref store down")

type errorString string

func (e errorString) Error() string { return string(e) }

// scriptProvider returns one scripted hop of events per Stream call.
type scriptProvider struct {
	hops [][]canonical.Event
	n    int
}

func (p *scriptProvider) Name() string               { return "mock" }
func (p *scriptProvider) Wire() canonical.WireFormat { return canonical.WireOpenAI }
func (p *scriptProvider) Stream(context.Context, *canonical.Request) (provider.EventStream, error) {
	var evs []canonical.Event
	if p.n < len(p.hops) {
		evs = p.hops[p.n]
	}
	p.n++
	return &fakeStream{events: evs}, nil
}

func loopServer(p provider.Provider, store *memStore) *Server {
	cfg := &config.Config{ListenAddr: ":0", APIKeys: []config.APIKey{{Key: "devkey", Mask: 1}}, MaxBodyBytes: 1 << 20}
	return New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{
		Router:    router.New(p),
		Offloader: offload.New(store, 100, 0, 0),
		DerefLoop: deref.New(2, store, nil),
	})
}

func derefEvent(ref string) canonical.Event {
	args, _ := json.Marshal(map[string]string{"ref": ref})
	return canonical.Event{Type: canonical.EventToolCall, ToolCall: &canonical.ToolCall{ID: "c1", Name: offload.DerefToolName, Arguments: args}}
}
func textEvent(s string) canonical.Event {
	return canonical.Event{Type: canonical.EventTextDelta, Text: s}
}

func TestChat_OffloadsLargeToolResult(t *testing.T) {
	store := newMemStore()
	p := &scriptProvider{hops: [][]canonical.Event{{textEvent("ok")}}}
	srv := loopServer(p, store)

	big := strings.Repeat("Z", 50000) // ~50 KB, matching the acceptance smoke
	body := `{"model":"flux","stream":false,"messages":[` +
		`{"role":"user","content":"summarize"},` +
		`{"role":"tool","tool_call_id":"call_1","content":"` + big + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Flux-Offloaded-Bytes"); got != "50000" {
		t.Fatalf("X-Flux-Offloaded-Bytes = %q, want 50000", got)
	}
	if len(store.m) != 1 {
		t.Fatalf("want 1 ref stored, got %d", len(store.m))
	}
	// The stored bytes are the original, and X-Flux-Tools-Sent counted flux_deref.
	for _, c := range store.m {
		if string(c) != big {
			t.Fatal("stored ref content != original")
		}
	}
}

// TestChat_OffloadDegradesWhenStoreDown proves the accepted degradation: when
// the ref store is down, the request is served without offloading (200, no
// X-Flux-Offloaded-Bytes, no flux_deref) instead of failing (docs/03 §3.7).
func TestChat_OffloadDegradesWhenStoreDown(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(exp)))
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(noopotel.NewTracerProvider()) })

	cfg := &config.Config{ListenAddr: ":0", APIKeys: []config.APIKey{{Key: "devkey", Mask: 1}}, MaxBodyBytes: 1 << 20}
	store := failingStore{}
	p := &scriptProvider{hops: [][]canonical.Event{{textEvent("ok")}}}
	srv := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{
		Router:    router.New(p),
		Offloader: offload.New(store, 100, 0, 0),
		DerefLoop: deref.New(2, store, nil),
	})

	big := strings.Repeat("Z", 5000)
	body := `{"model":"flux","stream":false,"messages":[` +
		`{"role":"user","content":"summarize"},` +
		`{"role":"tool","tool_call_id":"call_1","content":"` + big + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("store down should degrade, not fail; got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Flux-Offloaded-Bytes"); got != "" {
		t.Fatalf("degraded request must not report offloaded bytes, got %q", got)
	}
	if got := rec.Header().Get("X-Flux-Tools-Sent"); got != "0" {
		t.Fatalf("flux_deref must not be added when degraded; X-Flux-Tools-Sent=%q", got)
	}
	var degraded bool
	for _, sp := range exp.GetSpans() {
		for _, a := range sp.Attributes {
			if a.Key == attribute.Key("flux.degraded") && a.Value.AsBool() {
				degraded = true
			}
		}
	}
	if !degraded {
		t.Fatal("expected a span with flux.degraded=true")
	}
}

func TestChat_DerefLoopResolvesOneHop(t *testing.T) {
	store := newMemStore()
	// A ref the model will ask to read, owned by this session.
	_ = store.PutRef(context.Background(), "s1", "abc", []byte("the full report body"), "text")
	p := &scriptProvider{hops: [][]canonical.Event{
		{derefEvent("ref://abc")}, // hop 0
		{textEvent("resolved!")},  // hop 1
	}}
	srv := loopServer(p, store)

	body := `{"model":"flux","stream":true,"messages":[{"role":"user","content":"read the report"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Flux-Session-Id", "s1")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	out := rec.Body.String()
	if !strings.Contains(out, "resolved!") {
		t.Fatalf("final text missing: %q", out)
	}
	if !strings.Contains(out, "deref_hops=1") {
		t.Fatalf("hop-count comment missing: %q", out)
	}
	if p.n != 2 {
		t.Fatalf("want 2 upstream calls, got %d", p.n)
	}
}

// TestChat_DerefLoopEmitsSpan proves the trace carries a deref.loop span with
// the hop count (the STEP-11 acceptance "trace with a deref.loop span and 1 hop").
func TestChat_DerefLoopEmitsSpan(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(exp)))
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(noopotel.NewTracerProvider()) })

	store := newMemStore()
	_ = store.PutRef(context.Background(), "s1", "abc", []byte("the full report body"), "text")
	p := &scriptProvider{hops: [][]canonical.Event{{derefEvent("ref://abc")}, {textEvent("resolved!")}}}
	srv := loopServer(p, store)

	body := `{"model":"flux","stream":true,"messages":[{"role":"user","content":"read it"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Flux-Session-Id", "s1")
	srv.Handler().ServeHTTP(httptest.NewRecorder(), req)

	var found bool
	for _, sp := range exp.GetSpans() {
		if sp.Name != "deref.loop" {
			continue
		}
		found = true
		var hops int64 = -1
		for _, a := range sp.Attributes {
			if a.Key == attribute.Key("flux.deref_hops") {
				hops = a.Value.AsInt64()
			}
		}
		if hops != 1 {
			t.Fatalf("deref.loop span flux.deref_hops = %d, want 1", hops)
		}
	}
	if !found {
		t.Fatal("no deref.loop span recorded")
	}
}
