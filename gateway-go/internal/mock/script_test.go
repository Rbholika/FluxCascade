package mock

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeScript drops a task file with a mock_script into dir and returns the id.
func writeScript(t *testing.T, dir string) string {
	t.Helper()
	const id = "triage_5xx"
	body := `{
      "id": "triage_5xx",
      "intent": "ignored by the mock",
      "mock_script": {"steps": [
        {"tool": "query_logs", "arguments": "{\"service\":\"api\"}"},
        {"tool": "create_incident_note", "arguments": "{\"title\":\"5xx spike\"}"},
        {"text": "Root cause: a bad deploy. Note filed."}
      ]}
    }`
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCountToolResults(t *testing.T) {
	cases := []struct {
		name, body string
		want       int
	}{
		{"none", `{"messages":[{"role":"user","content":"hi"}]}`, 0},
		{"openai one", `{"messages":[{"role":"user","content":"hi"},{"role":"assistant"},{"role":"tool","content":"r"}]}`, 1},
		{"openai two", `{"messages":[{"role":"tool","content":"a"},{"role":"tool","content":"b"}]}`, 2},
		{"anthropic one", `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t"}]}]}`, 1},
		{"anthropic text content ignored", `{"messages":[{"role":"user","content":[{"type":"text","text":"x"}]}]}`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := countToolResults([]byte(c.body)); got != c.want {
				t.Fatalf("countToolResults=%d, want %d", got, c.want)
			}
		})
	}
}

func TestNextScriptStep(t *testing.T) {
	dir := t.TempDir()
	id := writeScript(t, dir)
	marker := "[fluxbench:" + id + "]"

	// No dir / no marker / unknown id → not scripted.
	if _, ok := nextScriptStep([]byte(marker), ""); ok {
		t.Fatal("no dir should disable scripting")
	}
	if _, ok := nextScriptStep([]byte(`{"messages":[]}`), dir); ok {
		t.Fatal("no marker should disable scripting")
	}
	if _, ok := nextScriptStep([]byte("[fluxbench:missing]"), dir); ok {
		t.Fatal("unknown id should not match a script")
	}

	// Turn index follows the tool-result count.
	step0Body := `{"messages":[{"role":"user","content":"triage ` + marker + `"}]}`
	s0, ok := nextScriptStep([]byte(step0Body), dir)
	if !ok || s0.Tool != "query_logs" {
		t.Fatalf("step 0 = %+v ok=%v, want query_logs", s0, ok)
	}
	step1Body := `{"messages":[{"role":"user","content":"` + marker + `"},{"role":"tool","content":"logs"}]}`
	s1, ok := nextScriptStep([]byte(step1Body), dir)
	if !ok || s1.Tool != "create_incident_note" {
		t.Fatalf("step 1 = %+v, want create_incident_note", s1)
	}
	step2Body := `{"messages":[{"role":"user","content":"` + marker + `"},{"role":"tool"},{"role":"tool"}]}`
	s2, ok := nextScriptStep([]byte(step2Body), dir)
	if !ok || s2.Tool != "" || !strings.Contains(s2.Text, "Root cause") {
		t.Fatalf("step 2 = %+v, want final text", s2)
	}
	// Past the last step → exhausted (caller emits plain text).
	step3Body := `{"messages":[{"role":"user","content":"` + marker + `"},{"role":"tool"},{"role":"tool"},{"role":"tool"}]}`
	if _, ok := nextScriptStep([]byte(step3Body), dir); ok {
		t.Fatal("exhausted script should return ok=false")
	}
}

// TestOpenAIHandlerScripted drives the OpenAI mock through its full scripted run.
func TestOpenAIHandlerScripted(t *testing.T) {
	dir := t.TempDir()
	id := writeScript(t, dir)
	marker := "[fluxbench:" + id + "]"
	base := DefaultProfile()
	base.ScriptDir = dir
	srv := httptest.NewServer(OpenAIHandler(base))
	defer srv.Close()

	post := func(body string) map[string]any {
		resp, err := http.Post(srv.URL, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatalf("bad json: %s", b)
		}
		return out
	}
	firstToolName := func(out map[string]any) string {
		ch := out["choices"].([]any)[0].(map[string]any)
		tc := ch["message"].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
		return tc["function"].(map[string]any)["name"].(string)
	}

	// Turn 0 (non-stream): a tool call for query_logs.
	t0 := post(`{"stream":false,"messages":[{"role":"user","content":"` + marker + `"}]}`)
	if got := firstToolName(t0); got != "query_logs" {
		t.Fatalf("turn 0 tool = %q, want query_logs", got)
	}
	// Turn 1: one tool result present → create_incident_note.
	t1 := post(`{"stream":false,"messages":[{"role":"user","content":"` + marker + `"},{"role":"tool","content":"logs"}]}`)
	if got := firstToolName(t1); got != "create_incident_note" {
		t.Fatalf("turn 1 tool = %q, want create_incident_note", got)
	}
	// Turn 2: two tool results → final text answer, no tool calls.
	t2 := post(`{"stream":false,"messages":[{"role":"user","content":"` + marker + `"},{"role":"tool"},{"role":"tool"}]}`)
	ch := t2["choices"].([]any)[0].(map[string]any)
	msg := ch["message"].(map[string]any)
	if _, hasTool := msg["tool_calls"]; hasTool {
		t.Fatal("turn 2 should be a text answer, got tool_calls")
	}
	if !strings.Contains(msg["content"].(string), "Root cause") {
		t.Fatalf("turn 2 content = %q, want final answer", msg["content"])
	}
	if ch["finish_reason"] != "stop" {
		t.Fatalf("turn 2 finish_reason = %v, want stop", ch["finish_reason"])
	}
}
