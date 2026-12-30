package anthropic_test

import (
	"reflect"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/anthropic"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/openai"
)

// Golden round-trips (req 7): OpenAI JSON → canonical C1 → Anthropic → canonical
// C2 → OpenAI → canonical C3. C1 and C3 are both produced by the OpenAI decoder,
// so they must be byte-for-byte equal: the canonical value survived a full lap
// through the other wire format. Conversations use alternating roles and compact
// JSON (the transform preserves order and verbatim argument/schema bytes, not
// whitespace). max_tokens is pinned to the Anthropic floor so it is stable.
func TestRoundTrip_OpenAIAnthropicOpenAI(t *testing.T) {
	cases := map[string]string{
		"plain": `{"model":"m","max_tokens":1024,"messages":[{"role":"user","content":"hi"}]}`,

		"system": `{"model":"m","max_tokens":1024,"messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"hello"}]}`,

		"single tool call": `{"model":"m","max_tokens":1024,"tools":[{"type":"function","function":{"name":"get_weather","description":"w","parameters":{"type":"object"}}}],"messages":[` +
			`{"role":"user","content":"weather?"},` +
			`{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"SF\"}"}}]},` +
			`{"role":"tool","tool_call_id":"call_1","content":"72F"},` +
			`{"role":"assistant","content":"It is 72F."}]}`,

		"parallel tool calls": `{"model":"m","max_tokens":1024,"messages":[` +
			`{"role":"user","content":"two cities"},` +
			`{"role":"assistant","content":"","tool_calls":[` +
			`{"id":"call_1","type":"function","function":{"name":"w","arguments":"{\"city\":\"SF\"}"}},` +
			`{"id":"call_2","type":"function","function":{"name":"w","arguments":"{\"city\":\"NY\"}"}}]},` +
			`{"role":"tool","tool_call_id":"call_1","content":"72F"},` +
			`{"role":"tool","tool_call_id":"call_2","content":"60F"}]}`,

		"tool error result": `{"model":"m","max_tokens":1024,"messages":[` +
			`{"role":"user","content":"x"},` +
			`{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{}"}}]},` +
			`{"role":"tool","tool_call_id":"call_1","content":"error: not found"}]}`,

		"multi-turn with results": `{"model":"m","max_tokens":1024,"messages":[` +
			`{"role":"user","content":"a"},` +
			`{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{\"q\":1}"}}]},` +
			`{"role":"tool","tool_call_id":"call_1","content":"r1"},` +
			`{"role":"assistant","content":"done"},` +
			`{"role":"user","content":"b"},` +
			`{"role":"assistant","content":"ok"}]}`,

		"unicode": `{"model":"m","max_tokens":1024,"messages":[{"role":"user","content":"héllo 世界 🌍"}]}`,

		"text and tool call together": `{"model":"m","max_tokens":1024,"messages":[` +
			`{"role":"user","content":"go"},` +
			`{"role":"assistant","content":"let me check","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{\"a\":true}"}}]},` +
			`{"role":"tool","tool_call_id":"call_1","content":"ok"}]}`,
	}

	for name, oaJSON := range cases {
		t.Run(name, func(t *testing.T) {
			c1, err := openai.DecodeRequest([]byte(oaJSON))
			if err != nil {
				t.Fatalf("openai decode: %v", err)
			}
			// C1 → Anthropic → C2
			anthBytes, err := anthropic.EncodeRequest(c1, "m", 1024)
			if err != nil {
				t.Fatalf("anthropic encode: %v", err)
			}
			c2, err := anthropic.DecodeRequest(anthBytes)
			if err != nil {
				t.Fatalf("anthropic decode: %v", err)
			}
			// C2 → OpenAI → C3
			oaBytes, err := openai.EncodeRequest(c2, "m")
			if err != nil {
				t.Fatalf("openai encode: %v", err)
			}
			c3, err := openai.DecodeRequest(oaBytes)
			if err != nil {
				t.Fatalf("openai decode 2: %v", err)
			}
			if !reflect.DeepEqual(c1, c3) {
				t.Fatalf("round-trip changed the canonical value:\n C1=%s\n C3=%s", dump(c1), dump(c3))
			}
			// Sanity: the Anthropic canonical (C2) preserves the conversation's
			// semantics too. Boundaries can legitimately shift (consecutive tool
			// results group into one Anthropic user message), so compare the
			// flattened part stream rather than message boundaries.
			if got, want := dumpParts(c2), dumpParts(c1); got != want {
				t.Fatalf("anthropic canonical lost content:\n C1=%s\n C2=%s", want, got)
			}
		})
	}
}

// TestSameRoleMerge is the directional property §3.11 requires: consecutive
// same-role canonical messages become one alternating message for Anthropic.
func TestSameRoleMerge(t *testing.T) {
	req := &canonical.Request{MaxTokens: 1024, Messages: []canonical.Message{
		{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "part one"}}},
		{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "part two"}}},
	}}
	b, err := anthropic.EncodeRequest(req, "m", 1024)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := anthropic.DecodeRequest(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(c2.Messages) != 1 {
		t.Fatalf("two user turns should merge into one Anthropic message, got %d", len(c2.Messages))
	}
	if len(c2.Messages[0].Parts) != 2 {
		t.Fatalf("merged message should keep both text blocks, got %d parts", len(c2.Messages[0].Parts))
	}
}

// dumpParts flattens the system + every part in order, ignoring message
// boundaries (which the alternation/merge rules may legitimately reshape).
func dumpParts(r *canonical.Request) string {
	s := "sys=" + r.System
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			switch p.Type {
			case canonical.PartText:
				s += " text(" + p.Text + ")"
			case canonical.PartToolCall:
				s += " call(" + p.ToolCall.Name + "/" + p.ToolCall.ID + "/" + string(p.ToolCall.Arguments) + ")"
			case canonical.PartToolResult:
				s += " result(" + p.ToolResult.CallID + "/" + p.ToolResult.Content + ")"
			}
		}
	}
	return s
}

func dump(r *canonical.Request) string {
	s := "sys=" + r.System
	for _, m := range r.Messages {
		s += " |" + string(m.Role) + ":"
		for _, p := range m.Parts {
			switch p.Type {
			case canonical.PartText:
				s += "text(" + p.Text + ")"
			case canonical.PartToolCall:
				s += "call(" + p.ToolCall.Name + "/" + p.ToolCall.ID + "/" + string(p.ToolCall.Arguments) + ")"
			case canonical.PartToolResult:
				s += "result(" + p.ToolResult.CallID + "/" + p.ToolResult.Content + ")"
			}
		}
	}
	return s
}
