package mock

import (
	"net/http"
	"strings"
	"testing"
)

// TestRequireSignature pins the Gemini-3-like mock mode (STEP-17) in isolation:
// a tool call it emits carries extra_content, a follow-up that echoes it is
// accepted, and a follow-up that drops it is rejected with a 400.
func TestRequireSignature(t *testing.T) {
	base := DefaultProfile()
	base.RequireSignature = true
	base.ToolCall = &ScriptedToolCall{Name: "get_commit", Arguments: `{"sha":"abc"}`}
	h := OpenAIHandler(base)

	// Turn 1 (non-streamed): the emitted tool call carries the signature.
	turn1 := doMock(h, "", `{"model":"mock","stream":false,"messages":[{"role":"user","content":"go"}]}`)
	if turn1.Code != http.StatusOK {
		t.Fatalf("turn 1 status %d", turn1.Code)
	}
	if !strings.Contains(turn1.Body.String(), "thought_signature") {
		t.Fatalf("turn 1 tool call lacks extra_content signature: %s", turn1.Body.String())
	}

	// Turn 2 WITH the signature echoed on the assistant tool_call + a tool result:
	// accepted (no assistant tool_call is missing its signature).
	ok := doMock(h, "", `{"model":"mock","stream":false,"messages":[`+
		`{"role":"user","content":"go"},`+
		`{"role":"assistant","content":null,"tool_calls":[{"id":"call_mock","type":"function",`+
		`"function":{"name":"get_commit","arguments":"{}"},"extra_content":`+MockThoughtSignature+`}]},`+
		`{"role":"tool","tool_call_id":"call_mock","content":"{}"}]}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("turn 2 with signature should be 200; got %d: %s", ok.Code, ok.Body.String())
	}

	// Turn 2 WITHOUT the signature: rejected with a Gemini-like 400.
	bad := doMock(h, "", `{"model":"mock","stream":false,"messages":[`+
		`{"role":"user","content":"go"},`+
		`{"role":"assistant","content":null,"tool_calls":[{"id":"call_mock","type":"function",`+
		`"function":{"name":"get_commit","arguments":"{}"}}]},`+
		`{"role":"tool","tool_call_id":"call_mock","content":"{}"}]}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("turn 2 without signature should be 400; got %d: %s", bad.Code, bad.Body.String())
	}
	if !strings.Contains(bad.Body.String(), "thought_signature") {
		t.Fatalf("400 should name the missing thought_signature: %s", bad.Body.String())
	}
}
