// Package anthropic converts between the Anthropic Messages wire format and the
// canonical model (D14). Field names and shapes are taken from the official
// reference and must not be invented:
//
//	Messages:   https://docs.claude.com/en/api/messages
//	Streaming:  https://docs.claude.com/en/docs/build-with-claude/streaming
//	Errors:     https://docs.claude.com/en/api/errors
//
// The hard parts of cross-format failover live here: tool_use/tool_result blocks
// sit inside messages (not as a separate role), tool results go in a *user*
// message, the target requires user/assistant alternation, and streamed tool
// input arrives as partial JSON that must be assembled before a canonical
// tool_call is emitted.
package anthropic

import "encoding/json"

// Request is the subset of POST /v1/messages we send and accept.
type Request struct {
	Model       string          `json:"model"`
	System      string          `json:"system,omitempty"`
	Messages    []Message       `json:"messages"`
	Tools       []Tool          `json:"tools,omitempty"`
	ToolChoice  json.RawMessage `json:"tool_choice,omitempty"`
	MaxTokens   int             `json:"max_tokens"` // required by the API
	// Sampling temperature, carried through unchanged. VERIFY V8 (request body
	// `temperature`): https://docs.claude.com/en/api/messages
	Temperature *float64        `json:"temperature,omitempty"`
	Stream      bool            `json:"stream,omitempty"`
}

// Message is one turn; role is "user" or "assistant", content is a block array.
type Message struct {
	Role    string  `json:"role"`
	Content []Block `json:"content"`
}

// Block is a content block. One struct covers text / tool_use / tool_result;
// only the fields for its Type are set (omitempty keeps the JSON clean). Input
// (tool_use) and Content (tool_result) are raw so we neither lose nor reshape
// the model's JSON.
type Block struct {
	Type string `json:"type"`
	// text
	Text string `json:"text,omitempty"`
	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// tool_result
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"` // string or block array
	IsError   bool            `json:"is_error,omitempty"`
}

// Tool is an Anthropic tool definition (name, description, input_schema).
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Usage mirrors the Messages usage object (input_tokens, output_tokens).
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// ResponseMessage is the non-streaming Message object (and what /v1/messages
// returns to a non-streaming client).
type ResponseMessage struct {
	ID           string  `json:"id"`
	Type         string  `json:"type"` // "message"
	Role         string  `json:"role"` // "assistant"
	Content      []Block `json:"content"`
	Model        string  `json:"model"`
	StopReason   string  `json:"stop_reason,omitempty"`
	StopSequence *string `json:"stop_sequence"`
	Usage        Usage   `json:"usage"`
}

// ErrorBody is the Anthropic error envelope: {"type":"error","error":{...}}.
type ErrorBody struct {
	Type  string      `json:"type"`
	Error ErrorDetail `json:"error"`
}

// ErrorDetail is the inner error (type + message).
type ErrorDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}
