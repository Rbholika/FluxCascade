package compiler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

func tool(name, desc, schema string) canonical.Tool {
	return canonical.Tool{Name: name, Description: desc, InputSchema: json.RawMessage(schema), Source: "mcp"}
}

func hashOf(t *testing.T, c *Compiler, req *canonical.Request) string {
	t.Helper()
	_, info, err := c.Compile(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return info.Hash
}

// Shuffled tool order → same hash (we sort by name before hashing).
func TestShuffledToolOrderSameHash(t *testing.T) {
	c := New(nil, "")
	a := &canonical.Request{Tools: []canonical.Tool{tool("a", "da", `{}`), tool("b", "db", `{}`), tool("c", "dc", `{}`)}}
	b := &canonical.Request{Tools: []canonical.Tool{tool("c", "dc", `{}`), tool("a", "da", `{}`), tool("b", "db", `{}`)}}
	if hashOf(t, c, a) != hashOf(t, c, b) {
		t.Fatal("tool order must not change the prefix hash")
	}
}

// Schema key reorder (semantically equal) → same hash (canonical JSON).
func TestSchemaKeyReorderSameHash(t *testing.T) {
	c := New(nil, "")
	a := &canonical.Request{Tools: []canonical.Tool{tool("t", "d", `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"integer"}}}`)}}
	b := &canonical.Request{Tools: []canonical.Tool{tool("t", "d", `{"properties":{"b":{"type":"integer"},"a":{"type":"string"}},"type":"object"}`)}}
	if hashOf(t, c, a) != hashOf(t, c, b) {
		t.Fatal("key order must not change the prefix hash")
	}
}

// A changed tool description → different hash (it's part of the cached prefix;
// V9: tool definition changes invalidate the cache).
func TestChangedDescriptionDifferentHash(t *testing.T) {
	c := New(nil, "")
	a := &canonical.Request{Tools: []canonical.Tool{tool("t", "old desc", `{}`)}}
	b := &canonical.Request{Tools: []canonical.Tool{tool("t", "new desc", `{}`)}}
	if hashOf(t, c, a) == hashOf(t, c, b) {
		t.Fatal("a changed description must change the prefix hash")
	}
}

// A volatile value in the system prompt does not change the hash (it's moved to
// the tail) and still reaches the model. Two turns differing only in the
// timestamp value hash the same.
func TestVolatileSystemStableHashAndStillDelivered(t *testing.T) {
	c := New(nil, "")
	mk := func(ts string) *canonical.Request {
		return &canonical.Request{
			System:   "You are a helpful SRE assistant. Current time: " + ts + ". Be concise.",
			Tools:    []canonical.Tool{tool("t", "d", `{}`)},
			Messages: []canonical.Message{{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hi"}}}},
		}
	}
	r1 := mk("2026-12-30T10:00:00Z")
	r2 := mk("2026-12-30T11:30:00Z")
	if hashOf(t, c, r1) != hashOf(t, c, r2) {
		t.Fatal("a changing timestamp in system must not change the prefix hash")
	}
	// The timestamp still reaches the model (moved to the system tail).
	out, _, err := c.Compile(context.Background(), r1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.System, "2026-12-30T10:00:00Z") {
		t.Fatalf("timestamp must still be in the compiled system; got %q", out.System)
	}
}

// Placement on the user turn keeps the system fully static and still delivers
// the volatile value on the latest user message.
func TestPlacementUserTurn(t *testing.T) {
	c := New(nil, PlaceUserTurn)
	req := &canonical.Request{
		System:   "Fixed system. ts 550e8400-e29b-41d4-a716-446655440000 end.",
		Messages: []canonical.Message{{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "do it"}}}},
	}
	out, _, err := c.Compile(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.System, "550e8400") {
		t.Fatalf("UUID should be moved off the system; got %q", out.System)
	}
	if !strings.Contains(out.Messages[0].Text(), "550e8400") {
		t.Fatalf("UUID should land on the user turn; got %q", out.Messages[0].Text())
	}
}

// Benchmark-style: 5 simulated turns of one task (same tool set + system, growing
// history) all produce one distinct prefix hash.
func TestFiveTurnsOneTaskOneHash(t *testing.T) {
	c := New(nil, "")
	tools := []canonical.Tool{tool("b", "db", `{"type":"object"}`), tool("a", "da", `{}`)}
	hashes := map[string]bool{}
	var msgs []canonical.Message
	for turn := 1; turn <= 5; turn++ {
		msgs = append(msgs, canonical.Message{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "turn"}}})
		req := &canonical.Request{System: "static system", Tools: tools, Messages: msgs}
		hashes[hashOf(t, c, req)] = true
	}
	if len(hashes) != 1 {
		t.Fatalf("one task should yield one prefix hash across turns; got %d", len(hashes))
	}
}

// Input request is not mutated by Compile (it clones).
func TestCompileDoesNotMutateInput(t *testing.T) {
	c := New(nil, "")
	req := &canonical.Request{
		System: "sys at 2026-12-30T10:00:00Z",
		Tools:  []canonical.Tool{tool("z", "d", `{"b":1,"a":2}`), tool("a", "d", `{}`)},
	}
	_, _, err := c.Compile(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if req.Tools[0].Name != "z" || req.System != "sys at 2026-12-30T10:00:00Z" {
		t.Fatal("Compile must not mutate the caller's request")
	}
}
