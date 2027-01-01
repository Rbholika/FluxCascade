package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/mock"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider/openaicompat"
)

// TestSignatureE2E_AgentGatewayMock proves the whole chain carries an opaque
// provider thought-signature through a multi-turn tool call (STEP-17). The mock
// upstream runs in RequireSignature mode, exactly like Gemini 3: it attaches an
// `extra_content` signature to the tool call it emits, and rejects a follow-up
// whose assistant tool_call drops it with a 400.
//
// The test drives the real gateway (/v1/chat/completions, non-streamed, with the
// deref loop) through a live openaicompat provider pointed at a live mock, and
// plays the two turns the reference agent plays: turn 1 gets the tool call +
// signature; turn 2 echoes the assistant tool_call (with the signature) + a tool
// result. Turn 2 succeeding is the proof. A second run that drops the signature
// must surface the upstream 400 to the client, not a blanket 503.
func TestSignatureE2E_AgentGatewayMock(t *testing.T) {
	base := mock.DefaultProfile()
	base.RequireSignature = true
	base.ToolCall = &mock.ScriptedToolCall{Name: "get_commit", Arguments: `{"sha":"abc123"}`}
	upstream := httptest.NewServer(mock.OpenAIHandler(base))
	defer upstream.Close()

	prov := openaicompat.New("mock", upstream.URL, "mock-model", "", upstream.Client())
	srv := loopServer(prov, newMemStore())

	post := func(t *testing.T, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer devkey")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	tools := `"tools":[{"type":"function","function":{"name":"get_commit",` +
		`"parameters":{"type":"object","properties":{"sha":{"type":"string"}}}}}]`
	user := `{"role":"user","content":"get the commit"}`

	// Turn 1: the gateway returns the mock's tool call. Its extra_content must be
	// the signature the mock attached (carried canonical -> client unchanged).
	turn1 := post(t, `{"model":"flux","stream":false,"messages":[`+user+`],`+tools+`}`)
	if turn1.Code != http.StatusOK {
		t.Fatalf("turn 1 status %d: %s", turn1.Code, turn1.Body.String())
	}
	var r1 struct {
		Choices []struct {
			Message struct {
				ToolCalls []struct {
					ID           string          `json:"id"`
					Function     json.RawMessage `json:"function"`
					ExtraContent json.RawMessage `json:"extra_content"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(turn1.Body.Bytes(), &r1); err != nil {
		t.Fatalf("turn 1 body: %v\n%s", err, turn1.Body.String())
	}
	if len(r1.Choices) == 0 || len(r1.Choices[0].Message.ToolCalls) == 0 {
		t.Fatalf("turn 1 has no tool call: %s", turn1.Body.String())
	}
	tc := r1.Choices[0].Message.ToolCalls[0]
	if len(tc.ExtraContent) == 0 || !strings.Contains(string(tc.ExtraContent), "thought_signature") {
		t.Fatalf("turn 1 tool call missing signature, extra_content=%q", string(tc.ExtraContent))
	}

	// Turn 2 (positive): echo the assistant tool_call WITH its extra_content, plus
	// a tool result. This is exactly what the reference agent now replays.
	assistantWithSig := `{"role":"assistant","content":null,"tool_calls":[{"id":"` + tc.ID +
		`","type":"function","function":` + string(tc.Function) +
		`,"extra_content":` + string(tc.ExtraContent) + `}]}`
	toolResult := `{"role":"tool","tool_call_id":"` + tc.ID + `","content":"{\"ok\":true}"}`
	turn2 := post(t, `{"model":"flux","stream":false,"messages":[`+
		user+`,`+assistantWithSig+`,`+toolResult+`],`+tools+`}`)
	if turn2.Code != http.StatusOK {
		t.Fatalf("turn 2 (with signature) should succeed; got %d: %s", turn2.Code, turn2.Body.String())
	}

	// Turn 2 (negative): drop extra_content. The mock 400s (like Gemini), and the
	// gateway must surface that as a 400, never a blanket 503 (STEP-17 / D13).
	assistantNoSig := `{"role":"assistant","content":null,"tool_calls":[{"id":"` + tc.ID +
		`","type":"function","function":` + string(tc.Function) + `}]}`
	turn2bad := post(t, `{"model":"flux","stream":false,"messages":[`+
		user+`,`+assistantNoSig+`,`+toolResult+`],`+tools+`}`)
	if turn2bad.Code != http.StatusBadRequest {
		t.Fatalf("dropping the signature should surface the upstream 400; got %d: %s",
			turn2bad.Code, turn2bad.Body.String())
	}
	if !strings.Contains(turn2bad.Body.String(), "thought_signature") {
		t.Fatalf("400 body should carry the upstream message, got: %s", turn2bad.Body.String())
	}
}
