package mock

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
)

// Scripted multi-turn mode (STEP-15). The gateway forwards no client headers to
// the upstream, so the reference agent can't drive the mock with X-Mock-Profile
// through the gateway. Instead the agent (in mock mode only) puts a benign marker
// "[fluxbench:<task_id>]" in a user turn; that text IS forwarded. When
// FLUX_MOCK_SCRIPT_DIR is set, the mock loads <dir>/<task_id>.json, reads its
// "mock_script.steps", and picks the step by how many tool results the request
// already carries — a deterministic turn index that matches the history-stateless
// design (the agent resends the whole history each turn). Each step is either a
// tool call or the final text answer. No marker / no dir → the mock behaves as
// before (STEP-11 single-tool or plain text).

// scriptStep is one scripted turn: a tool call (Tool set) or a final text answer.
type scriptStep struct {
	Tool      string `json:"tool"`
	Arguments string `json:"arguments"` // JSON string, OpenAI tool-call shape
	Text      string `json:"text"`
}

// taskScriptFile is the slice of an evals task file the mock reads; every other
// field (intent, turns, role, expected_tool_calls, assertions) is ignored here.
type taskScriptFile struct {
	MockScript struct {
		Steps []scriptStep `json:"steps"`
	} `json:"mock_script"`
}

var markerRe = regexp.MustCompile(`\[fluxbench:([A-Za-z0-9_]+)\]`)

// nextScriptStep returns the step the mock should emit for this request, or
// ok=false when scripting does not apply (no dir, no marker, no script, or the
// script is exhausted — in which case the caller falls back to plain text).
func nextScriptStep(body []byte, scriptDir string) (scriptStep, bool) {
	if scriptDir == "" {
		return scriptStep{}, false
	}
	m := markerRe.FindSubmatch(body)
	if m == nil {
		return scriptStep{}, false
	}
	id := string(m[1])
	// filepath.Base guards against path traversal from a marker in request text.
	path := filepath.Join(scriptDir, filepath.Base(id)+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return scriptStep{}, false
	}
	var tf taskScriptFile
	if json.Unmarshal(raw, &tf) != nil || len(tf.MockScript.Steps) == 0 {
		return scriptStep{}, false
	}
	i := countToolResults(body)
	if i >= len(tf.MockScript.Steps) {
		return scriptStep{}, false // exhausted → let the caller emit plain text
	}
	return tf.MockScript.Steps[i], true
}

// countToolResults counts tool results already in the request, across both wire
// formats: an OpenAI role:"tool" message, or an Anthropic content block of
// type "tool_result". That count is the scripted turn index.
func countToolResults(body []byte) int {
	var in struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &in) != nil {
		return 0
	}
	n := 0
	for _, msg := range in.Messages {
		if msg.Role == "tool" { // OpenAI tool result message
			n++
			continue
		}
		// Anthropic: content may be an array of blocks; count tool_result blocks.
		var blocks []struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(msg.Content, &blocks) == nil {
			for _, b := range blocks {
				if b.Type == "tool_result" {
					n++
				}
			}
		}
	}
	return n
}
