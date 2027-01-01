package mock

import (
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"strconv"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/openai"
)

// OpenAIHandler serves the OpenAI chat format (mock :8081). base is overridable
// per request via X-Mock-Profile.
func OpenAIHandler(base Profile) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		prof, err := FromRequest(base, r)
		if err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		body, _ := io.ReadAll(r.Body)
		prof.capture("openai", body) // test aid: record what the gateway forwarded
		rng := prof.rng()

		// Signature enforcement (STEP-17): like Gemini 3, reject a follow-up whose
		// assistant tool_call does not echo the opaque thought signature. Turn 1
		// (no assistant tool_call yet) is unaffected.
		if prof.RequireSignature && assistantToolCallMissingSignature(body) {
			// Message mirrors Gemini's real 400 so a test/log reads the same.
			writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error",
				"Function call is missing a thought_signature in functionCall parts. "+
					"Please refer to https://aistudio.google.com/docs/thought-signatures")
			return
		}

		// Chaos first: a 429 short-circuits everything (a real rate limit).
		if decide(prof.P429, rng) {
			if prof.RetryAfterS > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(prof.RetryAfterS))
			}
			writeOpenAIError(w, http.StatusTooManyRequests, "rate_limit_error", "rate limited (mock)")
			return
		}

		var probe struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(body, &probe)
		inputTokens := mockInputTokens(body)

		// Multi-turn scripted mode (STEP-15): replay the task's step for this turn.
		// Takes priority over the single-ToolCall path when a script matches.
		if step, ok := nextScriptStep(body, prof.ScriptDir); ok {
			if step.Tool != "" {
				tc := ScriptedToolCall{Name: step.Tool, Arguments: step.Arguments}
				if probe.Stream {
					streamOpenAIToolCall(r.Context(), w, prof, tc, inputTokens)
				} else {
					writeOpenAIToolCall(w, prof, tc, inputTokens)
				}
				return
			}
			if probe.Stream {
				streamOpenAIText(r.Context(), w, prof, step.Text, inputTokens)
			} else {
				writeOpenAIText(w, step.Text, inputTokens)
			}
			return
		}

		// Emit the scripted tool call only until the gateway feeds back a result
		// for THIS call (matched by tool_call_id), so the deref loop terminates
		// after one hop. Other tool results in the history (e.g. an offloaded one)
		// must not suppress it.
		emitTool := prof.ToolCall != nil && !hasToolResultFor(body, mockToolCallID)

		if probe.Stream {
			if emitTool {
				streamOpenAIToolCall(r.Context(), w, prof, *prof.ToolCall, inputTokens)
				return
			}
			streamOpenAI(r.Context(), w, prof, rng, inputTokens)
			return
		}
		if emitTool {
			writeOpenAIToolCall(w, prof, *prof.ToolCall, inputTokens)
			return
		}
		writeOpenAICompletion(w, prof, rng, inputTokens)
	}
}

// mockToolCallID is the id the mock puts on the tool call it emits, so it can
// recognise the gateway's result for that specific call.
const mockToolCallID = "call_mock"

// assistantToolCallMissingSignature reports whether the request carries an
// assistant message with a tool_call that lacks `extra_content`. Used only in
// RequireSignature mode to reject a follow-up that dropped the signature — the
// failure the real Gemini run hit before the gateway+agent carried it through.
func assistantToolCallMissingSignature(body []byte) bool {
	var in struct {
		Messages []struct {
			Role      string `json:"role"`
			ToolCalls []struct {
				ExtraContent json.RawMessage `json:"extra_content"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &in) != nil {
		return false
	}
	for _, m := range in.Messages {
		if m.Role != "assistant" {
			continue
		}
		for _, tc := range m.ToolCalls {
			if len(tc.ExtraContent) == 0 {
				return true
			}
		}
	}
	return false
}

// hasToolResultFor reports whether the request carries a tool result answering
// the given tool_call_id (an OpenAI role:"tool" message with that id).
func hasToolResultFor(body []byte, callID string) bool {
	var in struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &in) != nil {
		return false
	}
	for _, m := range in.Messages {
		if m.Role == "tool" && m.ToolCallID == callID {
			return true
		}
	}
	return false
}

// streamOpenAIToolCall emits one streamed tool call then a usage chunk + [DONE].
func streamOpenAIToolCall(ctx context.Context, w http.ResponseWriter, prof Profile, tc ScriptedToolCall, inputTokens int) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush(flusher)
	if !sleepCtx(ctx, msDur(prof.TTFTms)) {
		return
	}
	writeSSEData(w, flusher, openai.Chunk{
		ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
		Choices: []openai.ChunkChoice{{Index: 0, Delta: openai.Delta{Role: "assistant", ToolCalls: []openai.ToolCallDelta{{
			Index: 0, ID: mockToolCallID, Type: "function",
			Function:     openai.ToolCallFunction{Name: tc.Name, Arguments: tc.Arguments},
			ExtraContent: prof.sig(), // opaque signature in RequireSignature mode (STEP-17), else nil
		}}}}},
	})
	tcr := "tool_calls"
	writeSSEData(w, flusher, openai.Chunk{
		ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
		Choices: []openai.ChunkChoice{{Index: 0, FinishReason: &tcr}},
	})
	writeSSEData(w, flusher, openai.Chunk{
		ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
		Choices: []openai.ChunkChoice{},
		Usage:   &openai.Usage{PromptTokens: inputTokens, CompletionTokens: 1, TotalTokens: inputTokens + 1},
	})
	io.WriteString(w, "data: [DONE]\n\n")
	flush(flusher)
}

// writeOpenAIToolCall is the non-streamed tool-call response.
func writeOpenAIToolCall(w http.ResponseWriter, prof Profile, tc ScriptedToolCall, inputTokens int) {
	resp := openai.CompletionResponse{
		ID: mockID, Object: "chat.completion", Model: mockModel,
		Choices: []openai.RespChoice{{Index: 0, FinishReason: "tool_calls", Message: openai.ChatMessage{
			Role: "assistant", ToolCalls: []openai.ToolCallWire{{ID: mockToolCallID, Type: "function",
				Function:     openai.ToolCallFunction{Name: tc.Name, Arguments: tc.Arguments},
				ExtraContent: prof.sig()}}, // opaque signature in RequireSignature mode (STEP-17)
		}}},
		Usage: openai.Usage{PromptTokens: inputTokens, CompletionTokens: 1, TotalTokens: inputTokens + 1},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// streamOpenAIText streams a fixed text answer (scripted final turn, STEP-15):
// one content delta, a stop chunk, a usage chunk, then [DONE]. Output tokens are
// estimated chars/4 (the mock's token convention) so a scripted answer still
// reports a plausible, deterministic count.
func streamOpenAIText(ctx context.Context, w http.ResponseWriter, prof Profile, text string, inputTokens int) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush(flusher)
	if !sleepCtx(ctx, msDur(prof.TTFTms)) {
		return
	}
	writeSSEData(w, flusher, openai.Chunk{
		ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
		Choices: []openai.ChunkChoice{{Index: 0, Delta: openai.Delta{Role: "assistant", Content: text}}},
	})
	out := textTokens(text)
	stop := "stop"
	writeSSEData(w, flusher, openai.Chunk{
		ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
		Choices: []openai.ChunkChoice{{Index: 0, FinishReason: &stop}},
	})
	writeSSEData(w, flusher, openai.Chunk{
		ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
		Choices: []openai.ChunkChoice{},
		Usage:   &openai.Usage{PromptTokens: inputTokens, CompletionTokens: out, TotalTokens: inputTokens + out},
	})
	io.WriteString(w, "data: [DONE]\n\n")
	flush(flusher)
}

// writeOpenAIText is the non-streamed fixed-text answer.
func writeOpenAIText(w http.ResponseWriter, text string, inputTokens int) {
	out := textTokens(text)
	resp := openai.CompletionResponse{
		ID: mockID, Object: "chat.completion", Model: mockModel,
		Choices: []openai.RespChoice{{Index: 0, Message: openai.ChatMessage{Role: "assistant", Content: text}, FinishReason: "stop"}},
		Usage:   openai.Usage{PromptTokens: inputTokens, CompletionTokens: out, TotalTokens: inputTokens + out},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// streamOpenAI emits a deterministic OpenAI SSE stream. It returns as soon as
// ctx is cancelled (client disconnect), so no producer goroutine leaks — the
// property the cancellation test asserts.
func streamOpenAI(ctx context.Context, w http.ResponseWriter, prof Profile, rng *rand.Rand, inputTokens int) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush(flusher)

	// Decide a mid-stream cut up front (seeded) so it's reproducible.
	cut := decide(prof.PMidstreamCut, rng)
	cutAt := prof.Tokens
	if cut {
		if cutAt = prof.Tokens / 2; cutAt == 0 {
			cutAt = 1
		}
	}

	if !sleepCtx(ctx, msDur(prof.TTFTms)) {
		return
	}

	emitted := 0
	for i := 0; i < prof.Tokens; i++ {
		if ctx.Err() != nil {
			return
		}
		if cut && i >= cutAt {
			// Simulate the upstream dying mid-stream: stop WITHOUT a [DONE].
			return
		}
		ch := openai.Chunk{
			ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
			Choices: []openai.ChunkChoice{{Index: 0, Delta: openai.Delta{Content: token(rng)}}},
		}
		if i == 0 {
			ch.Choices[0].Delta.Role = "assistant"
		}
		writeSSEData(w, flusher, ch)
		emitted++
		if !sleepCtx(ctx, msDur(prof.InterTokenMs)) {
			return
		}
	}

	stop := "stop"
	writeSSEData(w, flusher, openai.Chunk{
		ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
		Choices: []openai.ChunkChoice{{Index: 0, FinishReason: &stop}},
	})
	// include_usage: the final chunk has empty choices and a usage object.
	writeSSEData(w, flusher, openai.Chunk{
		ID: mockID, Object: "chat.completion.chunk", Model: mockModel,
		Choices: []openai.ChunkChoice{},
		Usage:   &openai.Usage{PromptTokens: inputTokens, CompletionTokens: emitted, TotalTokens: inputTokens + emitted},
	})
	io.WriteString(w, "data: [DONE]\n\n")
	flush(flusher)
}

func writeOpenAICompletion(w http.ResponseWriter, prof Profile, rng *rand.Rand, inputTokens int) {
	var content string
	for i := 0; i < prof.Tokens; i++ {
		content += token(rng)
	}
	resp := openai.CompletionResponse{
		ID: mockID, Object: "chat.completion", Model: mockModel,
		Choices: []openai.RespChoice{{Index: 0, Message: openai.ChatMessage{Role: "assistant", Content: content}, FinishReason: "stop"}},
		Usage:   openai.Usage{PromptTokens: inputTokens, CompletionTokens: prof.Tokens, TotalTokens: inputTokens + prof.Tokens},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func writeOpenAIError(w http.ResponseWriter, status int, typ, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(openai.ErrorBody{Error: openai.ErrorDetail{Message: msg, Type: typ}})
}

func writeSSEData(w io.Writer, flusher http.Flusher, v any) {
	b, _ := json.Marshal(v)
	_, _ = io.WriteString(w, "data: ")
	_, _ = w.Write(b)
	_, _ = io.WriteString(w, "\n\n")
	flush(flusher)
}

func flush(f http.Flusher) {
	if f != nil {
		f.Flush()
	}
}
