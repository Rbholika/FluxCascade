//go:build integration

// Integration test: needs a real Redis (make up). Run with `make test-int`
// (go test -tags=integration). FLUX_REDIS_ADDR overrides the default address.
package session

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

func addr() string {
	if a := os.Getenv("FLUX_REDIS_ADDR"); a != "" {
		return a
	}
	return "127.0.0.1:6379"
}

func TestRedisTaskToolsRoundTrip(t *testing.T) {
	s := NewRedisStore(addr(), time.Minute, time.Minute)
	defer s.Close()
	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		t.Skipf("no Redis at %s: %v", addr(), err)
	}

	want := []canonical.Tool{
		{Name: "github__list_issues", Description: "list", InputSchema: json.RawMessage(`{"type":"object"}`), Source: "mcp"},
		{Name: "search_tools", Description: "meta", InputSchema: json.RawMessage(`{}`), Source: "flux"},
	}
	session, task := "s_itest", "t_itest"

	// Miss before write.
	if _, ok, err := s.GetTaskTools(ctx, session, task); err != nil || ok {
		t.Fatalf("expected clean miss; ok=%v err=%v", ok, err)
	}
	if err := s.PutTaskTools(ctx, session, task, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetTaskTools(ctx, session, task)
	if err != nil || !ok {
		t.Fatalf("expected hit; ok=%v err=%v", ok, err)
	}
	if len(got) != len(want) || got[0].Name != want[0].Name || got[1].Source != "flux" {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
}

func TestRedisRefRoundTripAndSessionScope(t *testing.T) {
	s := NewRedisStore(addr(), time.Minute, time.Minute)
	defer s.Close()
	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		t.Skipf("no Redis at %s: %v", addr(), err)
	}

	content := []byte(`{"rows":[1,2,3]}`)
	id := "deadbeefdeadbeef"

	// Miss before write.
	if _, _, found, err := s.GetRef(ctx, "s_a", id); err != nil || found {
		t.Fatalf("expected clean ref miss; found=%v err=%v", found, err)
	}
	if err := s.PutRef(ctx, "s_a", id, content, "json"); err != nil {
		t.Fatal(err)
	}
	got, ctype, found, err := s.GetRef(ctx, "s_a", id)
	if err != nil || !found {
		t.Fatalf("expected ref hit; found=%v err=%v", found, err)
	}
	if string(got) != string(content) || ctype != "json" {
		t.Fatalf("ref round-trip mismatch: %q / %q", got, ctype)
	}
	// Another session cannot read it (T2): the key names s_a, not s_b.
	if _, _, found, err := s.GetRef(ctx, "s_b", id); err != nil || found {
		t.Fatalf("cross-session ref must be a miss; found=%v err=%v", found, err)
	}
}

func TestRedisServedByRoundTripAndExpiry(t *testing.T) {
	s := NewRedisStore(addr(), time.Minute, time.Minute)
	defer s.Close()
	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		t.Skipf("no Redis at %s: %v", addr(), err)
	}

	const prefix = "abc123def456"

	// Miss before any serve is a cold read (D28).
	if p, ok := s.ServedBy(ctx, prefix); ok {
		t.Fatalf("expected cold miss, got provider=%q", p)
	}
	if err := s.RecordServe(ctx, prefix, "groq", time.Minute); err != nil {
		t.Fatal(err)
	}
	if p, ok := s.ServedBy(ctx, prefix); !ok || p != "groq" {
		t.Fatalf("ServedBy = %q,%v, want groq,true", p, ok)
	}
	// A short TTL expires to a cold read (warm window is the provider cache TTL).
	if err := s.RecordServe(ctx, prefix, "groq", 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(120 * time.Millisecond)
	if p, ok := s.ServedBy(ctx, prefix); ok {
		t.Fatalf("expected expiry to read cold, got provider=%q", p)
	}
	// A zero/empty record is a no-op (never hedge-records an empty prefix).
	if err := s.RecordServe(ctx, "", "groq", time.Minute); err != nil {
		t.Fatalf("empty-prefix record should be a no-op, got %v", err)
	}
}

// BenchmarkServedBy measures the warmth lookup latency. This is the call that
// (in the D28 pilot) ran synchronously BEFORE launch(primary) on every hedged
// route, so its per-call cost landed on the critical-path p50 (INCIDENTS E32).
func BenchmarkServedBy(b *testing.B) {
	s := NewRedisStore(addr(), time.Minute, time.Minute)
	defer s.Close()
	ctx := context.Background()
	if err := s.Ping(ctx); err != nil {
		b.Skipf("no Redis at %s: %v", addr(), err)
	}
	_ = s.RecordServe(ctx, "benchprefix", "primary", time.Minute)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = s.ServedBy(ctx, "benchprefix")
	}
}
