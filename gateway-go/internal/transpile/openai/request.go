package openai

import (
	"encoding/json"
	"fmt"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// EncodeRequest renders a canonical request as OpenAI chat JSON. model is passed
// in because the canonical request carries no model (it's a routing concern,
// D24). When streaming we ask for a usage chunk via stream_options.include_usage.
// Text-only in this step: tool parts are not emitted yet (STEP-12).
func EncodeRequest(req *canonical.Request, model string) ([]byte, error) {
	out := ChatRequest{Model: model, Stream: req.Stream, Temperature: req.Temperature}
	if req.System != "" {
		out.Messages = append(out.Messages, ChatMessage{Role: string(canonical.RoleSystem), Content: req.System})
	}
	// Tools go upstream so the model can call them (STEP-09 selection + STEP-11
	// flux tools). Schemas are already canonicalized by the compiler.
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, Tool{Type: "function", Function: ToolFunction{
			Name: t.Name, Description: t.Description, Parameters: t.InputSchema,
		}})
	}
	if tc := encodeToolChoice(req.ToolChoice); tc != nil {
		out.ToolChoice = tc
	}
	for _, m := range req.Messages {
		switch m.Role {
		case canonical.RoleTool:
			// A tool message becomes one OpenAI role:"tool" message per result.
			for _, p := range m.Parts {
				if p.Type == canonical.PartToolResult && p.ToolResult != nil {
					out.Messages = append(out.Messages, ChatMessage{
						Role: "tool", ToolCallID: p.ToolResult.CallID, Content: p.ToolResult.Content,
					})
				}
			}
		case canonical.RoleAssistant:
			msg := ChatMessage{Role: string(m.Role), Content: m.Text()}
			for _, p := range m.Parts {
				if p.Type == canonical.PartToolCall && p.ToolCall != nil {
					msg.ToolCalls = append(msg.ToolCalls, ToolCallWire{
						ID: p.ToolCall.ID, Type: "function",
						Function:     ToolCallFunction{Name: p.ToolCall.Name, Arguments: string(p.ToolCall.Arguments)},
						ExtraContent: p.ToolCall.Extra, // echo the provider signature verbatim
					})
				}
			}
			out.Messages = append(out.Messages, msg)
		default:
			out.Messages = append(out.Messages, ChatMessage{Role: string(m.Role), Content: m.Text()})
		}
	}
	if req.MaxTokens > 0 {
		mt := req.MaxTokens
		out.MaxTokens = &mt
	}
	if req.Stream {
		out.StreamOptions = &StreamOptions{IncludeUsage: true}
	}
	return json.Marshal(out)
}

// DecodeRequest parses an OpenAI chat request into the canonical model. System
// messages fold into Request.System; other roles become text messages. The
// model is intentionally dropped (routing concern, D24). The client's `tools`
// are the candidate universe for the full_catalog strategy (docs/05 §5.1), so we
// decode them here into canonical.Tool; tool CALLS inside messages still wait for
// STEP-12. Content may be a string or an array of text parts. Tool shape per
// VERIFY V7: https://platform.openai.com/docs/api-reference/chat
func DecodeRequest(body []byte) (*canonical.Request, error) {
	var in struct {
		Model               string   `json:"model"`
		Stream              bool     `json:"stream"`
		MaxTokens           *int     `json:"max_tokens"`
		MaxCompletionTokens *int     `json:"max_completion_tokens"`
		Temperature         *float64 `json:"temperature"`
		Messages            []struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
			ToolCalls  []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
				ExtraContent json.RawMessage `json:"extra_content"`
			} `json:"tool_calls"`
		} `json:"messages"`
		Tools []struct {
			Type     string `json:"type"`
			Function struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
		ToolChoice json.RawMessage `json:"tool_choice"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, fmt.Errorf("decode openai request: %w", err)
	}

	req := &canonical.Request{
		Stream:       in.Stream,
		Temperature:  in.Temperature,
		ClientFormat: canonical.WireOpenAI,
	}
	for _, t := range in.Tools {
		if t.Function.Name == "" {
			continue
		}
		req.Tools = append(req.Tools, canonical.Tool{
			Name: t.Function.Name, Description: t.Function.Description,
			InputSchema: t.Function.Parameters, Source: "mcp",
		})
	}
	// max_tokens is deprecated in favor of max_completion_tokens; accept either.
	if in.MaxTokens != nil {
		req.MaxTokens = *in.MaxTokens
	} else if in.MaxCompletionTokens != nil {
		req.MaxTokens = *in.MaxCompletionTokens
	}
	req.ToolChoice = decodeToolChoice(in.ToolChoice)

	for _, m := range in.Messages {
		text, err := contentToText(m.Content)
		if err != nil {
			return nil, err
		}
		switch m.Role {
		case string(canonical.RoleSystem):
			if req.System != "" {
				req.System += "\n"
			}
			req.System += text
		case string(canonical.RoleTool):
			// A tool result in the history — this is what the offloader rewrites
			// into a ref when it is large (STEP-11).
			req.Messages = append(req.Messages, canonical.Message{
				Role:  canonical.RoleTool,
				Parts: []canonical.Part{{Type: canonical.PartToolResult, ToolResult: &canonical.ToolResult{CallID: m.ToolCallID, Content: text}}},
			})
		case string(canonical.RoleAssistant):
			parts := []canonical.Part{}
			if text != "" {
				parts = append(parts, canonical.Part{Type: canonical.PartText, Text: text})
			}
			for _, tc := range m.ToolCalls {
				parts = append(parts, canonical.Part{Type: canonical.PartToolCall, ToolCall: &canonical.ToolCall{
					ID: tc.ID, OrigID: tc.ID, Name: tc.Function.Name, Arguments: json.RawMessage(tc.Function.Arguments),
					Extra: tc.ExtraContent, // opaque provider signature, carried through
				}})
			}
			req.Messages = append(req.Messages, canonical.Message{Role: canonical.RoleAssistant, Parts: parts})
		default:
			req.Messages = append(req.Messages, canonical.Message{
				Role:  canonical.Role(m.Role),
				Parts: []canonical.Part{{Type: canonical.PartText, Text: text}},
			})
		}
	}
	return req, nil
}

// encodeToolChoice maps canonical ToolChoice to the OpenAI shape (VERIFY V7,
// tool_choice): "none"/"auto"/"required" strings, or {"type":"function",
// "function":{"name":...}} to force one tool. Canonical "any" is OpenAI
// "required". Returns nil for the provider default.
func encodeToolChoice(tc *canonical.ToolChoice) json.RawMessage {
	if tc == nil {
		return nil
	}
	switch tc.Mode {
	case canonical.ToolChoiceAuto:
		return json.RawMessage(`"auto"`)
	case canonical.ToolChoiceAny:
		return json.RawMessage(`"required"`)
	case canonical.ToolChoiceNone:
		return json.RawMessage(`"none"`)
	case canonical.ToolChoiceTool:
		b, _ := json.Marshal(map[string]any{"type": "function", "function": map[string]string{"name": tc.Name}})
		return b
	}
	return nil
}

// decodeToolChoice parses the OpenAI tool_choice (string or object) into the
// canonical model.
func decodeToolChoice(raw json.RawMessage) *canonical.ToolChoice {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch s {
		case "auto":
			return &canonical.ToolChoice{Mode: canonical.ToolChoiceAuto}
		case "required":
			return &canonical.ToolChoice{Mode: canonical.ToolChoiceAny}
		case "none":
			return &canonical.ToolChoice{Mode: canonical.ToolChoiceNone}
		}
		return nil
	}
	var obj struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Function.Name != "" {
		return &canonical.ToolChoice{Mode: canonical.ToolChoiceTool, Name: obj.Function.Name}
	}
	return nil
}

// contentToText accepts either a JSON string or an array of {type:"text",text}
// parts and returns the concatenated text. Other part types are ignored (text
// only this step).
func contentToText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", fmt.Errorf("decode message content: %w", err)
	}
	var out string
	for _, p := range parts {
		if p.Type != "text" {
			// Images, audio, files, etc. have no canonical equivalent. Refusing
			// is deliberate (§3.11): a silent drop produces a wrong answer that
			// looks right. The handler maps this to 400 unsupported_field.
			return "", fmt.Errorf("unsupported content block %q", p.Type)
		}
		out += p.Text
	}
	return out, nil
}
