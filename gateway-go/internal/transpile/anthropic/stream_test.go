package anthropic_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/anthropic"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/openai"
)

// The same logical response — text "Hi" then get_weather({"city":"SF"}) — in
// each wire format's streaming shape. Tool arguments arrive in fragments.
const anthropicToolStream = `event: message_start
data: {"type":"message_start","message":{"id":"msg","type":"message","role":"assistant","content":[],"model":"m","stop_reason":null,"usage":{"input_tokens":10,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"SF\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":5}}

event: message_stop
data: {"type":"message_stop"}

`

const openaiToolStream = `data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi"}}]}

data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]}}]}

data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]}}]}

data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"SF\"}"}}]}}]}

data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}

data: [DONE]

`

func drainStream(t *testing.T, es provider.EventStream) []canonical.Event {
	t.Helper()
	defer es.Close()
	var out []canonical.Event
	for {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		out = append(out, ev)
	}
}

// sig is the comparable signature of an event sequence, ignoring provider-
// specific ids and token counts (which legitimately differ by provider).
func sig(evs []canonical.Event) string {
	var s strings.Builder
	for _, ev := range evs {
		switch ev.Type {
		case canonical.EventTextDelta:
			s.WriteString("text(" + ev.Text + ") ")
		case canonical.EventToolCall:
			s.WriteString("call(" + ev.ToolCall.Name + "/" + string(ev.ToolCall.Arguments) + ") ")
		case canonical.EventUsage:
			s.WriteString("usage ")
		case canonical.EventDone:
			s.WriteString("done ")
		case canonical.EventError:
			s.WriteString("error ")
		}
	}
	return s.String()
}

func TestStreamFixtures_BothFormatsSameCanonical(t *testing.T) {
	anth := drainStream(t, anthropic.DecodeStream(io.NopCloser(strings.NewReader(anthropicToolStream))))
	oa := drainStream(t, openai.DecodeStream(io.NopCloser(strings.NewReader(openaiToolStream))))

	want := "text(Hi) call(get_weather/{\"city\":\"SF\"}) usage done "
	if got := sig(anth); got != want {
		t.Fatalf("anthropic stream: got %q want %q", got, want)
	}
	if got := sig(oa); got != want {
		t.Fatalf("openai stream: got %q want %q", got, want)
	}
	if sig(anth) != sig(oa) {
		t.Fatal("the two wire formats decoded to different canonical sequences")
	}
}

// Thinking blocks have no canonical equivalent: dropped and counted (§3.11).
func TestAnthropicStream_DropsAndCountsThinking(t *testing.T) {
	const s = `event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"answer"}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}

event: message_stop
data: {"type":"message_stop"}

`
	evs := drainStream(t, anthropic.DecodeStream(io.NopCloser(strings.NewReader(s))))
	var sawThinkingText bool
	var dropped int
	for _, ev := range evs {
		if ev.Type == canonical.EventTextDelta && ev.Text == "hmm" {
			sawThinkingText = true
		}
		if ev.Type == canonical.EventUsage && ev.Usage != nil {
			dropped = ev.Usage.ThinkingDropped
		}
	}
	if sawThinkingText {
		t.Fatal("thinking content was emitted as text")
	}
	if dropped != 1 {
		t.Fatalf("thinking blocks dropped = %d, want 1 (failover tax)", dropped)
	}
}

// Unsupported client blocks are refused, not silently dropped (§3.11 → 400).
func TestAnthropicDecode_RejectsUnsupportedBlock(t *testing.T) {
	body := `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":[{"type":"image","source":{}}]}]}`
	if _, err := anthropic.DecodeRequest([]byte(body)); err == nil {
		t.Fatal("expected an error for an image block")
	}
}
