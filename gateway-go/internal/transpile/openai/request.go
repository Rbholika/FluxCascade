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
	for _, m := range req.Messages {
		out.Messages = append(out.Messages, ChatMessage{Role: string(m.Role), Content: m.Text()})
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
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Type     string `json:"type"`
			Function struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				Parameters  json.RawMessage `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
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

	for _, m := range in.Messages {
		text, err := contentToText(m.Content)
		if err != nil {
			return nil, err
		}
		if m.Role == string(canonical.RoleSystem) {
			if req.System != "" {
				req.System += "\n"
			}
			req.System += text
			continue
		}
		req.Messages = append(req.Messages, canonical.Message{
			Role:  canonical.Role(m.Role),
			Parts: []canonical.Part{{Type: canonical.PartText, Text: text}},
		})
	}
	return req, nil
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
		if p.Type == "text" {
			out += p.Text
		}
	}
	return out, nil
}
