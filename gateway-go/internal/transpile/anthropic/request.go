package anthropic

import (
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// anthIDRe is the documented id constraint for tool_use.id and
// tool_result.tool_use_id (VERIFY V8: pattern ^[a-zA-Z0-9_-]+$). An OpenAI
// "call_abc123" already satisfies it, so ids are usually kept; anything else is
// remapped to fc_<n> (§3.11).
var anthIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// EncodeRequest renders a canonical request as Anthropic Messages JSON. Anthropic
// requires max_tokens, so a floor is applied when the canonical request omits it.
func EncodeRequest(req *canonical.Request, model string, maxTokensFloor int) ([]byte, error) {
	out := Request{
		Model:       model,
		System:      req.System,
		Temperature: req.Temperature,
		Stream:      req.Stream,
		MaxTokens:   req.MaxTokens,
	}
	if out.MaxTokens <= 0 {
		out.MaxTokens = maxTokensFloor
	}
	for _, t := range req.Tools {
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		out.Tools = append(out.Tools, Tool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}
	if tc := encodeToolChoice(req.ToolChoice); tc != nil {
		out.ToolChoice = tc
	}

	// Per-request id remap, shared between a tool_use and its later tool_result
	// (both key off the same canonical id).
	ids := newIDMapper()

	for _, m := range req.Messages {
		role, blocks, err := encodeMessage(m, ids)
		if err != nil {
			return nil, err
		}
		if len(blocks) == 0 {
			continue
		}
		// Merge into the previous message when the target role repeats, so the
		// conversation alternates user/assistant as Anthropic requires (§3.11).
		if n := len(out.Messages); n > 0 && out.Messages[n-1].Role == role {
			out.Messages[n-1].Content = append(out.Messages[n-1].Content, blocks...)
			continue
		}
		out.Messages = append(out.Messages, Message{Role: role, Content: blocks})
	}
	return json.Marshal(out)
}

// encodeMessage maps one canonical message to an Anthropic (role, blocks). A
// tool message becomes tool_result blocks that live in a user message (§3.11).
func encodeMessage(m canonical.Message, ids *idMapper) (string, []Block, error) {
	switch m.Role {
	case canonical.RoleTool:
		var blocks []Block
		for _, p := range m.Parts {
			if p.Type != canonical.PartToolResult || p.ToolResult == nil {
				continue
			}
			content, _ := json.Marshal(p.ToolResult.Content) // string content
			blocks = append(blocks, Block{
				Type: "tool_result", ToolUseID: ids.mapID(p.ToolResult.CallID),
				Content: content, IsError: p.ToolResult.IsError,
			})
		}
		return "user", blocks, nil
	case canonical.RoleAssistant:
		var blocks []Block
		for _, p := range m.Parts {
			switch p.Type {
			case canonical.PartText:
				if p.Text != "" {
					blocks = append(blocks, Block{Type: "text", Text: p.Text})
				}
			case canonical.PartToolCall:
				if p.ToolCall == nil {
					continue
				}
				input := p.ToolCall.Arguments
				if len(input) == 0 {
					input = json.RawMessage(`{}`)
				}
				blocks = append(blocks, Block{
					Type: "tool_use", ID: ids.mapID(idOf(p.ToolCall)), Name: p.ToolCall.Name, Input: input,
				})
			}
		}
		return "assistant", blocks, nil
	default: // user (and any other) → a user text block
		if t := m.Text(); t != "" {
			return "user", []Block{{Type: "text", Text: t}}, nil
		}
		return "user", nil, nil
	}
}

func idOf(tc *canonical.ToolCall) string {
	if tc.ID != "" {
		return tc.ID
	}
	return tc.OrigID
}

// idMapper keeps a canonical-id → Anthropic-id map, assigning fc_<n> to any id
// that doesn't meet the target format, so a tool_use and its tool_result agree.
type idMapper struct {
	m map[string]string
	n int
}

func newIDMapper() *idMapper { return &idMapper{m: map[string]string{}} }

func (im *idMapper) mapID(id string) string {
	if mapped, ok := im.m[id]; ok {
		return mapped
	}
	out := id
	if id == "" || !anthIDRe.MatchString(id) {
		out = fmt.Sprintf("fc_%d", im.n)
		im.n++
	}
	im.m[id] = out
	return out
}

// encodeToolChoice maps canonical ToolChoice to the Anthropic shape (VERIFY V8,
// tool_choice): {"type":"auto"|"any"|"none"} or {"type":"tool","name":...}.
// Canonical "any" (must call some tool) is Anthropic "any".
func encodeToolChoice(tc *canonical.ToolChoice) json.RawMessage {
	if tc == nil {
		return nil
	}
	switch tc.Mode {
	case canonical.ToolChoiceAuto:
		return json.RawMessage(`{"type":"auto"}`)
	case canonical.ToolChoiceAny:
		return json.RawMessage(`{"type":"any"}`)
	case canonical.ToolChoiceNone:
		return json.RawMessage(`{"type":"none"}`)
	case canonical.ToolChoiceTool:
		b, _ := json.Marshal(map[string]string{"type": "tool", "name": tc.Name})
		return b
	}
	return nil
}

// DecodeRequest parses an Anthropic Messages request into canonical form (for
// the /v1/messages endpoint). Unsupported blocks (image, document, thinking) are
// refused so they can't silently corrupt the answer (§3.11 → 400).
func DecodeRequest(body []byte) (*canonical.Request, error) {
	var in struct {
		Model       string          `json:"model"`
		System      json.RawMessage `json:"system"`
		Stream      bool            `json:"stream"`
		MaxTokens   int             `json:"max_tokens"`
		Temperature *float64        `json:"temperature"`
		ToolChoice  json.RawMessage `json:"tool_choice"`
		Messages    []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("decode anthropic request: %w", err)
	}

	req := &canonical.Request{
		Stream:       in.Stream,
		Temperature:  in.Temperature,
		MaxTokens:    in.MaxTokens,
		ClientFormat: canonical.WireAnthropic,
	}
	sys, err := systemToText(in.System)
	if err != nil {
		return nil, err
	}
	req.System = sys
	for _, t := range in.Tools {
		if t.Name == "" {
			continue
		}
		req.Tools = append(req.Tools, canonical.Tool{
			Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, Source: "mcp",
		})
	}
	req.ToolChoice = decodeToolChoice(in.ToolChoice)

	for _, m := range in.Messages {
		blocks, err := parseBlocks(m.Content)
		if err != nil {
			return nil, err
		}
		if err := appendDecodedMessage(req, m.Role, blocks); err != nil {
			return nil, err
		}
	}
	return req, nil
}

// appendDecodedMessage turns one Anthropic message's blocks into canonical
// messages: tool_result blocks become a tool message (they rode in a user
// message), text/tool_use become a message of the given role.
func appendDecodedMessage(req *canonical.Request, role string, blocks []Block) error {
	var mainParts []canonical.Part
	var toolParts []canonical.Part
	for _, b := range blocks {
		switch b.Type {
		case "text":
			mainParts = append(mainParts, canonical.Part{Type: canonical.PartText, Text: b.Text})
		case "tool_use":
			mainParts = append(mainParts, canonical.Part{Type: canonical.PartToolCall, ToolCall: &canonical.ToolCall{
				ID: b.ID, OrigID: b.ID, Name: b.Name, Arguments: nonEmptyInput(b.Input),
			}})
		case "tool_result":
			content, err := blockContentToText(b.Content)
			if err != nil {
				return err
			}
			toolParts = append(toolParts, canonical.Part{Type: canonical.PartToolResult, ToolResult: &canonical.ToolResult{
				CallID: b.ToolUseID, Content: content, IsError: b.IsError,
			}})
		default:
			return fmt.Errorf("unsupported content block %q", b.Type)
		}
	}
	// Tool results first (they precede any trailing user text in the same block
	// array), then the role's own content.
	if len(toolParts) > 0 {
		req.Messages = append(req.Messages, canonical.Message{Role: canonical.RoleTool, Parts: toolParts})
	}
	if len(mainParts) > 0 {
		req.Messages = append(req.Messages, canonical.Message{Role: canonical.Role(role), Parts: mainParts})
	}
	return nil
}

func nonEmptyInput(in json.RawMessage) json.RawMessage {
	if len(in) == 0 {
		return json.RawMessage(`{}`)
	}
	return in
}

// decodeToolChoice parses the Anthropic tool_choice object into canonical form.
func decodeToolChoice(raw json.RawMessage) *canonical.ToolChoice {
	if len(raw) == 0 {
		return nil
	}
	var obj struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	switch obj.Type {
	case "auto":
		return &canonical.ToolChoice{Mode: canonical.ToolChoiceAuto}
	case "any":
		return &canonical.ToolChoice{Mode: canonical.ToolChoiceAny}
	case "none":
		return &canonical.ToolChoice{Mode: canonical.ToolChoiceNone}
	case "tool":
		return &canonical.ToolChoice{Mode: canonical.ToolChoiceTool, Name: obj.Name}
	}
	return nil
}

// systemToText accepts the top-level system as a string or an array of text
// blocks (VERIFY V8).
func systemToText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	blocks, err := parseBlocks(raw)
	if err != nil {
		return "", err
	}
	var out string
	for _, b := range blocks {
		if b.Type != "text" {
			return "", fmt.Errorf("unsupported system block %q", b.Type)
		}
		out += b.Text
	}
	return out, nil
}

func parseBlocks(raw json.RawMessage) ([]Block, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	// content may be a bare string (shorthand for one text block).
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []Block{{Type: "text", Text: s}}, nil
	}
	var blocks []Block
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, fmt.Errorf("decode content blocks: %w", err)
	}
	return blocks, nil
}

// blockContentToText reads a tool_result's content, which may be a string or an
// array of text blocks. Non-text blocks are refused (§3.11).
func blockContentToText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	blocks, err := parseBlocks(raw)
	if err != nil {
		return "", err
	}
	var out string
	for _, b := range blocks {
		if b.Type != "text" {
			return "", fmt.Errorf("unsupported tool_result content block %q", b.Type)
		}
		out += b.Text
	}
	return out, nil
}
