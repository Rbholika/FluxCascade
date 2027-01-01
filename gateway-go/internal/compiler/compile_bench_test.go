package compiler

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// BenchmarkCompile measures the real cost of Compile at a per_task-sized set (9
// tools) and a full_catalog-sized set (40), with a representative MCP-ish schema.
// It exists to back a docs/18 claim: in the loadgen -timings runs the per_task
// `compile` p50 reads 0.000 ms — not because compile is free or cached (Compile
// has no cache; it re-clones, canonicalizes every schema and hashes each call),
// but because ~0.09 ms of work is below this host's per-call time.Since floor
// (~0.5 ms on Windows). At 40 tools the cost (~0.37 ms) rises toward that floor
// and starts to register. See INCIDENTS E28.
const benchSchema = `{"type":"object","properties":{"repo":{"type":"string"},"path":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer"}},"required":["repo"]}`

func benchReq(n int) *canonical.Request {
	tools := make([]canonical.Tool, n)
	for i := range tools {
		tools[i] = canonical.Tool{
			Name:        fmt.Sprintf("svc__tool_%02d", i),
			Description: "does a representative thing with a repo and a path",
			InputSchema: json.RawMessage(benchSchema),
			Source:      "mcp",
		}
	}
	return &canonical.Request{System: "You are an assistant.", Tools: tools}
}

func BenchmarkCompile(b *testing.B) {
	c := New(nil, "")
	for _, n := range []int{9, 40} {
		req := benchReq(n)
		b.Run(fmt.Sprintf("tools=%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, _, err := c.Compile(context.Background(), req); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
