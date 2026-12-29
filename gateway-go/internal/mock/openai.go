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
		rng := prof.rng()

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

		if probe.Stream {
			streamOpenAI(r.Context(), w, prof, rng, inputTokens)
			return
		}
		writeOpenAICompletion(w, prof, rng, inputTokens)
	}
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
