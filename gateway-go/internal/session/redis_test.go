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
	s := NewRedisStore(addr(), time.Minute)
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
