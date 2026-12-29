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

		if probe.Stream {
			streamAnthropic(r.Context(), w, prof, rng, inputTokens)
			return
		}
		writeAnthropicMessage(w, prof, rng, inputTokens)
	}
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
