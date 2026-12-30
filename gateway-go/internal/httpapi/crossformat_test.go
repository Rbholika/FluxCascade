package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/deref"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/mock"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider/anthropiccompat"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/openai"
)

func testCfg() *config.Config {
	return &config.Config{ListenAddr: ":0", APIKeys: []config.APIKey{{Key: "devkey", Mask: 1}}, MaxBodyBytes: 1 << 20}
}

func clientToolCall(name, args string) canonical.Event {
	return canonical.Event{Type: canonical.EventToolCall, ToolCall: &canonical.ToolCall{
		ID: "call_x", Name: name, Arguments: json.RawMessage(args),
	}}
}

// TestCrossFormat_OpenAIClientServedByAnthropicMock is the STEP-12 acceptance:
// an OpenAI-format client is served by an Anthropic upstream (the mock), and the
// gateway hands the tool call back in OpenAI format with valid JSON arguments.
func TestCrossFormat_OpenAIClientServedByAnthropicMock(t *testing.T) {
	prof := mock.DefaultProfile()
	prof.ToolCall = &mock.ScriptedToolCall{Name: "get_weather", Arguments: `{"city":"SF"}`}
	upstream := httptest.NewServer(http.HandlerFunc(mock.AnthropicHandler(prof)))
	defer upstream.Close()

	client := anthropiccompat.New("mock-anth", upstream.URL, "m", "", 0, nil)
	store := newMemStore()
	srv := New(testCfg(), slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{
		Router: router.New(client), DerefLoop: deref.New(2, store, nil),
	})

	body := `{"model":"flux","stream":false,"messages":[{"role":"user","content":"weather in SF?"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp openai.CompletionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode openai response: %v", err)
	}
	if len(resp.Choices) != 1 || resp.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("want finish_reason tool_calls, got %+v", resp.Choices)
	}
	tcs := resp.Choices[0].Message.ToolCalls
	if len(tcs) != 1 || tcs[0].Function.Name != "get_weather" {
		t.Fatalf("want one get_weather tool call, got %+v", tcs)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(tcs[0].Function.Arguments), &args); err != nil {
		t.Fatalf("tool arguments not valid JSON: %q (%v)", tcs[0].Function.Arguments, err)
	}
	if args["city"] != "SF" {
		t.Fatalf("arguments lost in translation: %v", args)
	}
}

// TestNonStreamToolCallFidelity: a final-hop client tool call reaches an
// OpenAI-format client in a NON-streamed response (assistant tool_calls +
// finish_reason "tool_calls").
func TestNonStreamToolCallFidelity(t *testing.T) {
	store := newMemStore()
	p := &scriptProvider{hops: [][]canonical.Event{{clientToolCall("do_thing", `{"x":1}`)}}}
	srv := New(testCfg(), slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{
		Router: router.New(p), DerefLoop: deref.New(2, store, nil),
	})

	body := `{"model":"flux","stream":false,"messages":[{"role":"user","content":"do it"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	var resp openai.CompletionResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Choices[0].FinishReason != "tool_calls" || len(resp.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("non-streamed tool call not forwarded: %s", rec.Body.String())
	}
}

// TestMessagesEndpoint_NonStreamText: an Anthropic-format client on /v1/messages
// gets an Anthropic Message back, built from the canonical stream.
func TestMessagesEndpoint_NonStreamText(t *testing.T) {
	store := newMemStore()
	p := &scriptProvider{hops: [][]canonical.Event{{textEvent("hello there")}}}
	srv := New(testCfg(), slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{
		Router: router.New(p), DerefLoop: deref.New(2, store, nil),
	})

	body := `{"model":"m","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var msg struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &msg); err != nil {
		t.Fatalf("decode anthropic response: %v", err)
	}
	if msg.Type != "message" || msg.Role != "assistant" || msg.StopReason != "end_turn" {
		t.Fatalf("bad message envelope: %+v", msg)
	}
	if len(msg.Content) != 1 || msg.Content[0].Type != "text" || msg.Content[0].Text != "hello there" {
		t.Fatalf("bad content: %+v", msg.Content)
	}
}

// TestMessagesEndpoint_StreamToolUse: a streamed /v1/messages response carries
// the Anthropic SSE tool_use sequence for a final-hop client tool call.
func TestMessagesEndpoint_StreamToolUse(t *testing.T) {
	store := newMemStore()
	p := &scriptProvider{hops: [][]canonical.Event{{clientToolCall("get_weather", `{"city":"SF"}`)}}}
	srv := New(testCfg(), slog.New(slog.NewTextHandler(io.Discard, nil)), Deps{
		Router: router.New(p), DerefLoop: deref.New(2, store, nil),
	})

	body := `{"model":"m","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"weather?"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer devkey")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	out := rec.Body.String()
	for _, want := range []string{
		"event: message_start", `"type":"tool_use"`, `"name":"get_weather"`,
		"event: content_block_stop", "event: message_delta", `"stop_reason":"tool_use"`, "event: message_stop",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("stream missing %q:\n%s", want, out)
		}
	}
}
