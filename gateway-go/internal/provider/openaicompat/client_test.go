package openaicompat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/mock"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
)

func userReq() *canonical.Request {
	return &canonical.Request{Messages: []canonical.Message{
		{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hi"}}},
	}}
}

func drain(t *testing.T, es provider.EventStream) (text string, sawDone bool) {
	t.Helper()
	defer es.Close()
	for {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		switch ev.Type {
		case canonical.EventTextDelta:
			text += ev.Text
		case canonical.EventDone:
			sawDone = true
		}
	}
}

// TestThoughtSignatureEchoedOnFollowup is the repro (evals/scripts/
// gemini_multiturn_repro.py) as a mock test: a Gemini-like upstream returns a tool
// call carrying `extra_content` (the thought signature) on turn 1; the client
// decodes it onto the canonical tool call; we build turn 2 by echoing that tool
// call + a tool result; and we assert the signature reaches the upstream verbatim
// on turn 2 — the exact behaviour Gemini 3 requires (else a 4xx). Mirrors the real
// run where dropping it produced "gemini:rejected".
func TestThoughtSignatureEchoedOnFollowup(t *testing.T) {
	const sig = `{"google":{"thought_signature":"EqQBsig123"}}`
	var turn2Body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(string(body), "thought_signature") {
			// Turn 2: the request echoed the signature. Record it and answer.
			turn2Body = string(body)
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"done"},"finish_reason":"stop"}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		// Turn 1: return a tool call carrying the signature in extra_content.
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,`+
			`"id":"call_1","type":"function","function":{"name":"get_commit","arguments":"{\"sha\":\"abc\"}"},`+
			`"extra_content":`+sig+`}]},"finish_reason":"tool_calls"}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	c := New("gemini", srv.URL, "m", "", srv.Client())

	// Turn 1: get the tool call + its signature.
	es, err := c.Stream(context.Background(), userReq())
	if err != nil {
		t.Fatal(err)
	}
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
			c := *ev.ToolCall
			call = &c
		}
	}
	_ = es.Close()
	if call == nil || len(call.Extra) == 0 {
		t.Fatalf("turn 1 did not carry a signature: %+v", call)
	}

	// Turn 2: echo the assistant tool call (with its signature) + the tool result.
	req2 := &canonical.Request{Messages: []canonical.Message{
		{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hi"}}},
		{Role: canonical.RoleAssistant, Parts: []canonical.Part{{Type: canonical.PartToolCall, ToolCall: call}}},
		{Role: canonical.RoleTool, Parts: []canonical.Part{{Type: canonical.PartToolResult,
			ToolResult: &canonical.ToolResult{CallID: call.ID, Content: `{"author":"alice"}`}}}},
	}}
	es2, err := c.Stream(context.Background(), req2)
	if err != nil {
		t.Fatal(err)
	}
	text, done := drain(t, es2)
	if !strings.Contains(turn2Body, "thought_signature") {
		t.Fatalf("turn 2 request did NOT echo the signature to the upstream:\n%s", turn2Body)
	}
	if text != "done" || !done {
		t.Errorf("turn 2 response = %q done=%v, want \"done\" true", text, done)
	}
}

// TestToolCallRoundTrip exercises the real EncodeRequest → mock → DecodeStream
// path for tool calls (STEP-11): the mock emits a scripted flux_deref call until
// the request carries the result for that call, then returns text. This is the
// plumbing the gateway's deref loop rides on.
func TestToolCallRoundTrip(t *testing.T) {
	prof := mock.DefaultProfile()
	prof.ToolCall = &mock.ScriptedToolCall{Name: "flux_deref", Arguments: `{"ref":"ref://abc"}`}
	srv := httptest.NewServer(http.HandlerFunc(mock.OpenAIHandler(prof)))
	defer srv.Close()
	c := New("mock", srv.URL, "m", "", nil)

	// Turn 1: no tool result yet → the mock emits the tool call.
	es, err := c.Stream(context.Background(), userReq())
	if err != nil {
		t.Fatal(err)
	}
	var gotCall *canonical.ToolCall
	for {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		if ev.Type == canonical.EventToolCall {
			gotCall = ev.ToolCall
		}
	}
	es.Close()
	if gotCall == nil || gotCall.Name != "flux_deref" {
		t.Fatalf("expected a flux_deref tool call, got %+v", gotCall)
	}
	if string(gotCall.Arguments) != `{"ref":"ref://abc"}` {
		t.Fatalf("arguments not decoded as object text: %s", gotCall.Arguments)
	}

	// Turn 2: feed back a tool result for the mock's call id → it returns text.
	req2 := userReq()
	req2.Messages = append(req2.Messages,
		canonical.Message{Role: canonical.RoleAssistant, Parts: []canonical.Part{{Type: canonical.PartToolCall, ToolCall: &canonical.ToolCall{ID: "call_mock", Name: "flux_deref", Arguments: gotCall.Arguments}}}},
		canonical.Message{Role: canonical.RoleTool, Parts: []canonical.Part{{Type: canonical.PartToolResult, ToolResult: &canonical.ToolResult{CallID: "call_mock", Content: "resolved body"}}}},
	)
	es2, err := c.Stream(context.Background(), req2)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := drain(t, es2)
	if text == "" {
		t.Fatal("expected text on the second turn once the result was fed back")
	}
}

func TestStreamHTTPTest(t *testing.T) {
	const canned = `data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"Hi"}}]}

data: [DONE]

`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, canned)
	}))
	defer srv.Close()

	c := New("test", srv.URL, "m", "", srv.Client())
	es, err := c.Stream(context.Background(), userReq())
	if err != nil {
		t.Fatal(err)
	}
	text, done := drain(t, es)
	if text != "Hi" || !done {
		t.Errorf("text=%q done=%v, want Hi/true", text, done)
	}
}

func TestStreamRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := New("test", srv.URL, "m", "", srv.Client())
	_, err := c.Stream(context.Background(), userReq())
	if !errors.Is(err, provider.ErrRateLimited) {
		t.Fatalf("err = %v, want ErrRateLimited", err)
	}
	var rl *provider.RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 3*time.Second {
		t.Errorf("RetryAfter = %v, want 3s", err)
	}
}

func TestStreamUpstream5xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	c := New("test", srv.URL, "m", "", srv.Client())
	_, err := c.Stream(context.Background(), userReq())
	if !errors.Is(err, provider.ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
}

func TestStream4xxNotFailover(t *testing.T) {
	// Upstream returns an OpenAI/Gemini-shaped error body on a 400.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Function call is missing a thought_signature","code":400}}`))
	}))
	defer srv.Close()

	c := New("test", srv.URL, "m", "", srv.Client())
	_, err := c.Stream(context.Background(), userReq())
	if err == nil {
		t.Fatal("expected an error for 400")
	}
	// A 4xx is the request's fault: it must NOT look like a failover case.
	if errors.Is(err, provider.ErrUpstream) || errors.Is(err, provider.ErrRateLimited) {
		t.Errorf("4xx misclassified as a provider failure: %v", err)
	}
	// It is a RejectedError carrying the upstream status + message, so the gateway
	// can return the real 4xx and the provider's reason (not a blanket 503).
	if !errors.Is(err, provider.ErrRejected) {
		t.Errorf("err = %v, want ErrRejected", err)
	}
	var rej *provider.RejectedError
	if !errors.As(err, &rej) {
		t.Fatalf("err = %v, want *RejectedError", err)
	}
	if rej.Status != http.StatusBadRequest {
		t.Errorf("Status = %d, want 400", rej.Status)
	}
	if rej.Message != "Function call is missing a thought_signature" {
		t.Errorf("Message = %q, want the upstream error message", rej.Message)
	}
}

// TestStreamAgainstMock wires the client to the real OpenAI mock handler.
func TestStreamAgainstMock(t *testing.T) {
	srv := httptest.NewServer(mock.OpenAIHandler(mock.DefaultProfile()))
	defer srv.Close()

	c := New("mock", srv.URL, "mock", "", srv.Client())
	es, err := c.Stream(context.Background(), userReq())
	if err != nil {
		t.Fatal(err)
	}
	text, done := drain(t, es)
	if text == "" || !done {
		t.Errorf("expected streamed text and a done event, got text=%q done=%v", text, done)
	}
}
