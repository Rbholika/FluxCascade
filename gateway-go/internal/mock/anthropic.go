package mock

import (
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"strconv"
)

// Anthropic Messages wire shapes (text-only). Event names and the delta shape
// are from the official streaming docs (cited in the OpenAI transpiler too):
//
//	https://docs.claude.com/en/api/messages
//	https://docs.claude.com/en/docs/build-with-claude/streaming
//
// Order for text: message_start, content_block_start, (ping), content_block_delta*,
// content_block_stop, message_delta, message_stop. tool_use (id "toolu_...")
// arrives in STEP-12.
type anthUsage struct {
	InputTokens  int `json:"input_tokens,omitempty"`
	OutputTokens int `json:"output_tokens"`
}

type anthTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type anthMessage struct {
	ID           string          `json:"id"`
	Type         string          `json:"type"`
	Role         string          `json:"role"`
	Content      []anthTextBlock `json:"content"`
	Model        string          `json:"model"`
	StopReason   *string         `json:"stop_reason"`
	StopSequence *string         `json:"stop_sequence"`
	Usage        anthUsage       `json:"usage"`
}

// AnthropicHandler serves the Anthropic Messages format (mock :8082), text path.
func AnthropicHandler(base Profile) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		prof, err := FromRequest(base, r)
		if err != nil {
			writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		body, _ := io.ReadAll(r.Body)
		prof.capture("anthropic", body) // test aid: record what the gateway forwarded
		rng := prof.rng()

		if decide(prof.P429, rng) {
			if prof.RetryAfterS > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(prof.RetryAfterS))
			}
			writeAnthropicError(w, http.StatusTooManyRequests, "rate_limit_error", "rate limited (mock)")
			return
		}

		var probe struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(body, &probe)
		inputTokens := mockInputTokens(body)

		// Multi-turn scripted mode (STEP-15), same contract as the OpenAI mock: so
		// a failover target (mock-anthropic) can continue a task's script.
		if step, ok := nextScriptStep(body, prof.ScriptDir); ok {
			if step.Tool != "" {
				tc := ScriptedToolCall{Name: step.Tool, Arguments: step.Arguments}
				if probe.Stream {
					streamAnthropicToolUse(r.Context(), w, prof, tc, inputTokens)
				} else {
					writeAnthropicToolUse(w, tc, inputTokens)
				}
				return
			}
			if probe.Stream {
				streamAnthropicText(r.Context(), w, prof, step.Text, inputTokens)
			} else {
				writeAnthropicText(w, step.Text, inputTokens)
			}
			return
		}

		// Emit the scripted tool call until a tool_result for it comes back, so
		// the gateway's deref loop terminates after one hop (same contract as the
		// OpenAI mock).
		emitTool := prof.ToolCall != nil && !hasAnthToolResultFor(body, anthMockToolUseID)

		if probe.Stream {
			if emitTool {
				streamAnthropicToolUse(r.Context(), w, prof, *prof.ToolCall, inputTokens)
				return
			}
			streamAnthropic(r.Context(), w, prof, rng, inputTokens)
			return
		}
		if emitTool {
			writeAnthropicToolUse(w, *prof.ToolCall, inputTokens)
			return
		}
		writeAnthropicMessage(w, prof, rng, inputTokens)
	}
}

// anthMockToolUseID is the id the Anthropic mock puts on its tool_use block.
const anthMockToolUseID = "toolu_mock"

// hasAnthToolResultFor reports whether any user message carries a tool_result
// block answering the given tool_use_id.
func hasAnthToolResultFor(body []byte, toolUseID string) bool {
	var in struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &in) != nil {
		return false
	}
	for _, m := range in.Messages {
		var blocks []struct {
			Type      string `json:"type"`
			ToolUseID string `json:"tool_use_id"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "tool_result" && b.ToolUseID == toolUseID {
				return true
			}
		}
	}
	return false
}

func streamAnthropicToolUse(ctx context.Context, w http.ResponseWriter, prof Profile, tc ScriptedToolCall, inputTokens int) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush(flusher)

	writeSSEEvent(w, flusher, "message_start", map[string]any{
		"type": "message_start",
		"message": anthMessage{
			ID: "msg_mock", Type: "message", Role: "assistant",
			Content: []anthTextBlock{}, Model: mockModel,
			Usage: anthUsage{InputTokens: inputTokens, OutputTokens: 0},
		},
	})
	if !sleepCtx(ctx, msDur(prof.TTFTms)) {
		return
	}
	writeSSEEvent(w, flusher, "content_block_start", map[string]any{
		"type": "content_block_start", "index": 0,
		"content_block": map[string]any{"type": "tool_use", "id": anthMockToolUseID, "name": tc.Name, "input": map[string]any{}},
	})
	// Arguments (a JSON string) go out as one input_json_delta fragment.
	writeSSEEvent(w, flusher, "content_block_delta", map[string]any{
		"type": "content_block_delta", "index": 0,
		"delta": map[string]any{"type": "input_json_delta", "partial_json": tc.Arguments},
	})
	writeSSEEvent(w, flusher, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	writeSSEEvent(w, flusher, "message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": "tool_use", "stop_sequence": nil},
		"usage": anthUsage{OutputTokens: 1},
	})
	writeSSEEvent(w, flusher, "message_stop", map[string]any{"type": "message_stop"})
}

func writeAnthropicToolUse(w http.ResponseWriter, tc ScriptedToolCall, inputTokens int) {
	stop := "tool_use"
	input := json.RawMessage(tc.Arguments)
	if len(input) == 0 {
		input = json.RawMessage(`{}`)
	}
	resp := map[string]any{
		"id": "msg_mock", "type": "message", "role": "assistant", "model": mockModel,
		"content":     []any{map[string]any{"type": "tool_use", "id": anthMockToolUseID, "name": tc.Name, "input": input}},
		"stop_reason": stop, "stop_sequence": nil,
		"usage": anthUsage{InputTokens: inputTokens, OutputTokens: 1},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// streamAnthropicText streams a fixed text answer (scripted final turn, STEP-15):
// one text block with the whole answer, then the usual stop/delta/stop events.
func streamAnthropicText(ctx context.Context, w http.ResponseWriter, prof Profile, text string, inputTokens int) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush(flusher)
	writeSSEEvent(w, flusher, "message_start", map[string]any{
		"type": "message_start",
		"message": anthMessage{
			ID: "msg_mock", Type: "message", Role: "assistant",
			Content: []anthTextBlock{}, Model: mockModel,
			Usage: anthUsage{InputTokens: inputTokens, OutputTokens: 0},
		},
	})
	writeSSEEvent(w, flusher, "content_block_start", map[string]any{
		"type": "content_block_start", "index": 0,
		"content_block": anthTextBlock{Type: "text", Text: ""},
	})
	if !sleepCtx(ctx, msDur(prof.TTFTms)) {
		return
	}
	writeSSEEvent(w, flusher, "content_block_delta", map[string]any{
		"type": "content_block_delta", "index": 0,
		"delta": map[string]any{"type": "text_delta", "text": text},
	})
	writeSSEEvent(w, flusher, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	writeSSEEvent(w, flusher, "message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil},
		"usage": anthUsage{OutputTokens: textTokens(text)},
	})
	writeSSEEvent(w, flusher, "message_stop", map[string]any{"type": "message_stop"})
}

// writeAnthropicText is the non-streamed fixed-text answer.
func writeAnthropicText(w http.ResponseWriter, text string, inputTokens int) {
	stop := "end_turn"
	msg := anthMessage{
		ID: "msg_mock", Type: "message", Role: "assistant",
		Content: []anthTextBlock{{Type: "text", Text: text}}, Model: mockModel,
		StopReason: &stop, Usage: anthUsage{InputTokens: inputTokens, OutputTokens: textTokens(text)},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(msg)
}

func streamAnthropic(ctx context.Context, w http.ResponseWriter, prof Profile, rng *rand.Rand, inputTokens int) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush(flusher)

	cut := decide(prof.PMidstreamCut, rng)
	cutAt := prof.Tokens
	if cut {
		if cutAt = prof.Tokens / 2; cutAt == 0 {
			cutAt = 1
		}
	}

	writeSSEEvent(w, flusher, "message_start", map[string]any{
		"type": "message_start",
		"message": anthMessage{
			ID: "msg_mock", Type: "message", Role: "assistant",
			Content: []anthTextBlock{}, Model: mockModel,
			Usage: anthUsage{InputTokens: inputTokens, OutputTokens: 0},
		},
	})
	writeSSEEvent(w, flusher, "content_block_start", map[string]any{
		"type": "content_block_start", "index": 0,
		"content_block": anthTextBlock{Type: "text", Text: ""},
	})
	writeSSEEvent(w, flusher, "ping", map[string]any{"type": "ping"})

	if !sleepCtx(ctx, msDur(prof.TTFTms)) {
		return
	}

	emitted := 0
	for i := 0; i < prof.Tokens; i++ {
		if ctx.Err() != nil {
			return
		}
		if cut && i >= cutAt {
			// Mid-stream cut: stop without content_block_stop/message_stop.
			return
		}
		writeSSEEvent(w, flusher, "content_block_delta", map[string]any{
			"type": "content_block_delta", "index": 0,
			"delta": map[string]any{"type": "text_delta", "text": token(rng)},
		})
		emitted++
		if !sleepCtx(ctx, msDur(prof.InterTokenMs)) {
			return
		}
	}

	writeSSEEvent(w, flusher, "content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	writeSSEEvent(w, flusher, "message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil},
		"usage": anthUsage{OutputTokens: emitted},
	})
	writeSSEEvent(w, flusher, "message_stop", map[string]any{"type": "message_stop"})
}

func writeAnthropicMessage(w http.ResponseWriter, prof Profile, rng *rand.Rand, inputTokens int) {
	var content string
	for i := 0; i < prof.Tokens; i++ {
		content += token(rng)
	}
	stop := "end_turn"
	msg := anthMessage{
		ID: "msg_mock", Type: "message", Role: "assistant",
		Content: []anthTextBlock{{Type: "text", Text: content}}, Model: mockModel,
		StopReason: &stop,
		Usage:      anthUsage{InputTokens: inputTokens, OutputTokens: prof.Tokens},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(msg)
}

func writeAnthropicError(w http.ResponseWriter, status int, typ, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":  "error",
		"error": map[string]string{"type": typ, "message": msg},
	})
}

// writeSSEEvent writes an Anthropic-style named SSE event: "event: <name>" then
// a "data: <json>" line.
func writeSSEEvent(w io.Writer, flusher http.Flusher, name string, payload any) {
	b, _ := json.Marshal(payload)
	_, _ = io.WriteString(w, "event: "+name+"\n")
	_, _ = io.WriteString(w, "data: ")
	_, _ = w.Write(b)
	_, _ = io.WriteString(w, "\n\n")
	flush(flusher)
}
