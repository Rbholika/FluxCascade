package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/deref"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
)

// TestFailoverHeadersOnTTFTSpike: a primary that never produces a first event
// within the SLA fails over to the backup, and the response reports it.
func TestFailoverHeadersOnTTFTSpike(t *testing.T) {
	primary := &fakeProvider{name: "primary", block: true}
	backup := &fakeProvider{name: "backup", events: []canonical.Event{{Type: canonical.EventTextDelta, Text: "hi"}, {Type: canonical.EventDone}}}
	rtr := router.NewWithOptions(router.Options{TTFTSLA: 50 * time.Millisecond}, primary, backup)

	srv := New(testCfg(), slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{
		Router: rtr, DerefLoop: deref.New(2, newMemStore(), nil),
	})
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, chatRequest(true))

	if got := rec.Header().Get("X-Flux-Provider"); got != "backup" {
		t.Fatalf("X-Flux-Provider = %q, want backup", got)
	}
	if got := rec.Header().Get("X-Flux-Failover"); got != "1" {
		t.Fatalf("X-Flux-Failover = %q, want 1", got)
	}
	if got := rec.Header().Get("X-Flux-Attempts"); !strings.Contains(got, "ttft_timeout") {
		t.Fatalf("X-Flux-Attempts = %q, want it to list ttft_timeout", got)
	}
}

func TestDebugBreakersEndpoint(t *testing.T) {
	cfg := testCfg()
	cfg.Debug = true
	p := &fakeProvider{name: "primary", events: []canonical.Event{{Type: canonical.EventDone}}}
	srv := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{
		Router: router.NewWithOptions(router.Options{}, p),
	})

	req := httptest.NewRequest(http.MethodGet, "/debug/breakers", nil)
	req.Header.Set("Authorization", "Bearer devkey")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var snaps map[string]struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snaps); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if snaps["primary"].State != "closed" {
		t.Fatalf("primary breaker state = %q, want closed", snaps["primary"].State)
	}
}

// Debug endpoint is off without FLUX_DEBUG.
func TestDebugBreakersHiddenByDefault(t *testing.T) {
	p := &fakeProvider{name: "primary", events: []canonical.Event{{Type: canonical.EventDone}}}
	srv := New(testCfg(), slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{Router: router.NewWithOptions(router.Options{}, p)})

	req := httptest.NewRequest(http.MethodGet, "/debug/breakers", nil)
	req.Header.Set("Authorization", "Bearer devkey")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("debug endpoint should be hidden without FLUX_DEBUG")
	}
}
