package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

func TestDecodeStreamGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/stream_text.sse")
	if err != nil {
		t.Fatal(err)
	}
	es := DecodeStream(io.NopCloser(bytes.NewReader(raw)))
	defer es.Close()

	var got []canonical.EventType
	var text string
	var usage *canonical.Usage
	for {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		got = append(got, ev.Type)
		if ev.Type == canonical.EventTextDelta {
			text += ev.Text
		}
		if ev.Type == canonical.EventUsage {
			usage = ev.Usage
		}
	}

	want := []canonical.EventType{canonical.EventTextDelta, canonical.EventTextDelta, canonical.EventUsage, canonical.EventDone}
	if len(got) != len(want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if text != "Hello world" {
		t.Errorf("text = %q, want %q", text, "Hello world")
	}
	if usage == nil || usage.InputTokens != 3 || usage.OutputTokens != 2 {
		t.Errorf("usage = %+v, want input 3 output 2", usage)
	}
}

// TestDecodeStreamCachedTokens: a usage chunk carrying
// prompt_tokens_details.cached_tokens (observed from Gemini's OpenAI-compat endpoint on
// a repeated ~40k prompt — call 2 reported cached_tokens=29132; docs/18) is decoded into
// canonical.Usage.CachedInputTokens, so the gateway reports implicit prompt caching.
func TestDecodeStreamCachedTokens(t *testing.T) {
	sse := "data: {\"object\":\"chat.completion.chunk\",\"model\":\"gemini-3.5-flash-lite\"," +
		"\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"object\":\"chat.completion.chunk\",\"model\":\"gemini-3.5-flash-lite\",\"choices\":[]," +
		"\"usage\":{\"prompt_tokens\":31178,\"completion_tokens\":1,\"total_tokens\":31179," +
		"\"prompt_tokens_details\":{\"cached_tokens\":29132}}}\n\n" +
		"data: [DONE]\n\n"
	es := DecodeStream(io.NopCloser(bytes.NewReader([]byte(sse))))
	defer es.Close()
	var usage *canonical.Usage
	for {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		if ev.Type == canonical.EventUsage {
			usage = ev.Usage
		}
	}
	if usage == nil {
		t.Fatal("no usage event")
	}
	if usage.InputTokens != 31178 || usage.CachedInputTokens != 29132 {
		t.Errorf("usage = %+v, want input 31178 cached 29132", usage)
	}
}

func TestEncodeEventRoundTrip(t *testing.T) {
	events := []canonical.Event{
		{Type: canonical.EventTextDelta, Text: "Hello"},
		{Type: canonical.EventUsage, Usage: &canonical.Usage{InputTokens: 3, OutputTokens: 2}},
		{Type: canonical.EventDone},
	}
	var buf bytes.Buffer
	for _, ev := range events {
		b, err := EncodeEvent(ev, "id", "m")
		if err != nil {
			t.Fatalf("EncodeEvent(%v): %v", ev.Type, err)
		}
		buf.Write(b)
	}

	es := DecodeStream(io.NopCloser(&buf))
	defer es.Close()
	for i := 0; ; i++ {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			if i != len(events) {
				t.Fatalf("decoded %d events, want %d", i, len(events))
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type != events[i].Type {
			t.Errorf("event[%d] = %q, want %q", i, ev.Type, events[i].Type)
		}
	}
}

func TestRequestRoundTrip(t *testing.T) {
	temp := 0.3
	mt := 256
	orig := &canonical.Request{
		System:      "be terse",
		Temperature: &temp,
		MaxTokens:   mt,
		Stream:      true,
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hi"}}},
			{Role: canonical.RoleAssistant, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hello"}}},
		},
	}
	body, err := EncodeRequest(orig, "mock")
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.System != orig.System {
		t.Errorf("System = %q, want %q", got.System, orig.System)
	}
	if got.MaxTokens != orig.MaxTokens || got.Stream != orig.Stream {
		t.Errorf("MaxTokens/Stream = %d/%v", got.MaxTokens, got.Stream)
	}
	if got.Temperature == nil || *got.Temperature != temp {
		t.Errorf("Temperature = %v, want %v", got.Temperature, temp)
	}
	if len(got.Messages) != 2 || got.Messages[0].Text() != "hi" || got.Messages[1].Text() != "hello" {
		t.Errorf("messages round-trip wrong: %+v", got.Messages)
	}
}

// TestThoughtSignaturePassthrough is the golden for the Gemini thought-signature
// carry (STEP-17): a tool call that arrives with an opaque `extra_content` object
// must survive BOTH transpile directions unchanged, so a signature returned on one
// turn is echoed on the next request. The field shape is exactly what the repro
// observed (evals/scripts/gemini_multiturn_repro.py): a Gemini-scoped object we
// never parse. We assert the bytes are carried verbatim.
func TestThoughtSignaturePassthrough(t *testing.T) {
	const sig = `{"google":{"thought_signature":"EqQBCqEBAVjVB3v6"}}`

	// 1. Response: a streamed tool call carrying extra_content decodes into a
	//    canonical tool call whose Extra holds the object verbatim.
	chunk := `data: {"id":"x","object":"chat.completion.chunk","model":"g","choices":` +
		`[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function",` +
		`"function":{"name":"get_commit","arguments":"{\"sha\":\"abc\"}"},"extra_content":` + sig +
		`}]},"finish_reason":"tool_calls"}]}` + "\n\n" + "data: [DONE]\n\n"
	es := DecodeStream(io.NopCloser(bytes.NewReader([]byte(chunk))))
	defer es.Close()
	var call *canonical.ToolCall
	for {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type == canonical.EventToolCall {
			call = ev.ToolCall
		}
	}
	if call == nil {
		t.Fatal("no tool_call decoded")
	}
	if !jsonEqual(t, call.Extra, sig) {
		t.Fatalf("decoded Extra = %s, want %s", call.Extra, sig)
	}

	// 2. Request: a canonical assistant tool-call message carrying that Extra
	//    re-encodes with extra_content echoed verbatim on the tool_call.
	req := &canonical.Request{Messages: []canonical.Message{
		{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hi"}}},
		{Role: canonical.RoleAssistant, Parts: []canonical.Part{{Type: canonical.PartToolCall, ToolCall: call}}},
		{Role: canonical.RoleTool, Parts: []canonical.Part{{Type: canonical.PartToolResult,
			ToolResult: &canonical.ToolResult{CallID: "call_1", Content: `{"author":"alice"}`}}}},
	}}
	body, err := EncodeRequest(req, "g")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(body, []byte(`"extra_content":`)) ||
		!bytes.Contains(body, []byte(`"thought_signature":"EqQBCqEBAVjVB3v6"`)) {
		t.Fatalf("encoded request did not echo the signature:\n%s", body)
	}

	// 3. Request decode recovers the same Extra (full request round-trip).
	got, err := DecodeRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	var echoed *canonical.ToolCall
	for _, m := range got.Messages {
		for _, p := range m.Parts {
			if p.Type == canonical.PartToolCall {
				echoed = p.ToolCall
			}
		}
	}
	if echoed == nil || !jsonEqual(t, echoed.Extra, sig) {
		t.Fatalf("request round-trip lost the signature: %+v", echoed)
	}
}

// jsonEqual reports whether raw and want are the same JSON value (key order and
// whitespace ignored) — the passthrough must preserve the value, not the bytes.
func jsonEqual(t *testing.T, raw json.RawMessage, want string) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(raw, &a); err != nil {
		return false
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatalf("bad want json: %v", err)
	}
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return bytes.Equal(ab, bb)
}

func TestDecodeRequestArrayContent(t *testing.T) {
	body := []byte(`{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]}`)
	got, err := DecodeRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Text() != "ab" {
		t.Errorf("array content not concatenated: %+v", got.Messages)
	}
}
