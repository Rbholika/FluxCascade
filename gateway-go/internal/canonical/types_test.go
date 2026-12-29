package canonical

import (
	"encoding/json"
	"testing"
)

func TestCloneIsDeep(t *testing.T) {
	temp := 0.7
	orig := &Request{
		SessionID:    "s1",
		System:       "be helpful",
		Temperature:  &temp,
		Tools:        []Tool{{Name: "t", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		ClientFormat: WireOpenAI,
		Messages: []Message{
			{Role: RoleUser, Parts: []Part{{Type: PartText, Text: "hi"}}},
			{Role: RoleAssistant, Parts: []Part{{
				Type:     PartToolCall,
				ToolCall: &ToolCall{ID: "c1", Name: "t", Arguments: json.RawMessage(`{"a":1}`)},
			}}},
		},
	}

	cp := orig.Clone()

	// Mutating the copy must not touch the original.
	*cp.Temperature = 0.1
	cp.Tools[0].Name = "changed"
	cp.Tools[0].InputSchema[0] = 'X'
	cp.Messages[0].Parts[0].Text = "changed"
	cp.Messages[1].Parts[0].ToolCall.Name = "changed"
	cp.Messages[1].Parts[0].ToolCall.Arguments[0] = 'X'

	if *orig.Temperature != 0.7 {
		t.Error("Temperature aliased")
	}
	if orig.Tools[0].Name != "t" || string(orig.Tools[0].InputSchema) != `{"type":"object"}` {
		t.Error("Tool aliased")
	}
	if orig.Messages[0].Parts[0].Text != "hi" {
		t.Error("message text aliased")
	}
	if orig.Messages[1].Parts[0].ToolCall.Name != "t" || string(orig.Messages[1].Parts[0].ToolCall.Arguments) != `{"a":1}` {
		t.Error("tool call aliased")
	}
}

func TestCloneNil(t *testing.T) {
	var r *Request
	if r.Clone() != nil {
		t.Error("Clone(nil) should be nil")
	}
}

func TestMessageText(t *testing.T) {
	m := Message{Parts: []Part{
		{Type: PartText, Text: "a"},
		{Type: PartToolCall, ToolCall: &ToolCall{Name: "x"}},
		{Type: PartText, Text: "b"},
	}}
	if got := m.Text(); got != "ab" {
		t.Errorf("Text() = %q, want %q", got, "ab")
	}
}
