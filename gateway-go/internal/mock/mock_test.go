package mock

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func doMock(h http.HandlerFunc, profileHeader, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	if profileHeader != "" {
		req.Header.Set("X-Mock-Profile", profileHeader)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestOpenAIDeterminism(t *testing.T) {
	h := OpenAIHandler(DefaultProfile())
	body := `{"model":"mock","messages":[{"role":"user","content":"hi"}]}`
	first := doMock(h, `{"seed":7,"tokens":5}`, body).Body.String()
	second := doMock(h, `{"seed":7,"tokens":5}`, body).Body.String()
	if first != second {
		t.Fatalf("same seed produced different output:\n%q\n%q", first, second)
	}
	// A different seed should (very likely) differ, proving the seed matters.
	other := doMock(h, `{"seed":99,"tokens":5}`, body).Body.String()
	if first == other {
		t.Errorf("different seeds produced identical output; seed appears ignored")
	}
}

func TestOpenAI429(t *testing.T) {
	h := OpenAIHandler(DefaultProfile())
	rec := doMock(h, `{"p429":1,"retry_after_s":2}`, `{"model":"mock","messages":[]}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("code = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q, want 2", got)
	}
}

func TestOpenAIMidstreamCut(t *testing.T) {
	h := OpenAIHandler(DefaultProfile())
	rec := doMock(h, `{"seed":1,"tokens":6,"p_midstream_cut":1}`, `{"model":"mock","stream":true,"messages":[]}`)
	b := rec.Body.String()
	if strings.Contains(b, "[DONE]") {
		t.Error("a cut stream must not contain the [DONE] terminator")
	}
	if !strings.Contains(b, "chat.completion.chunk") {
		t.Error("expected at least one chunk before the cut")
	}
}

func TestOpenAIStreamHasDoneWhenNotCut(t *testing.T) {
	h := OpenAIHandler(DefaultProfile())
	rec := doMock(h, `{"seed":1,"tokens":3}`, `{"model":"mock","stream":true,"messages":[]}`)
	b := rec.Body.String()
	if !strings.Contains(b, "[DONE]") {
		t.Error("a complete stream should end with [DONE]")
	}
}

// TestStreamOpenAICancellation proves the producing loop stops when the client
// disconnects (ctx cancelled), so no goroutine leaks — the §3.3 requirement.
func TestStreamOpenAICancellation(t *testing.T) {
	prof := Profile{Tokens: 100000, InterTokenMs: 20, Seed: 1}
	ctx, cancel := context.WithCancel(context.Background())
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		streamOpenAI(ctx, rec, prof, prof.rng(), 10)
		close(done)
	}()

	time.Sleep(40 * time.Millisecond) // let a few tokens stream
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("streamOpenAI did not return after ctx cancellation (goroutine leak)")
	}
}

func TestAnthropicStreamShape(t *testing.T) {
	h := AnthropicHandler(DefaultProfile())
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"mock","stream":true,"max_tokens":16,"messages":[]}`))
	req.Header.Set("X-Mock-Profile", `{"seed":1,"tokens":3}`)
	rec := httptest.NewRecorder()
	h(rec, req)
	b := rec.Body.String()
	for _, want := range []string{"event: message_start", "event: content_block_delta", "text_delta", "event: message_stop"} {
		if !strings.Contains(b, want) {
			t.Errorf("anthropic stream missing %q\n---\n%s", want, b)
		}
	}
}
