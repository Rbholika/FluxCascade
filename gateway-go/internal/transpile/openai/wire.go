// Package openai converts between the OpenAI Chat Completions wire format and
// the canonical model. This step is TEXT ONLY; tool calls/results arrive in
// STEP-12 (D14). Field names are taken from the official reference and must not
// be invented (CLAUDE.md rule 2):
//
//	Chat Completions:  https://platform.openai.com/docs/api-reference/chat
//	Streaming chunks:  object "chat.completion.chunk", choices[].delta.content,
//	                   terminator line "data: [DONE]"; a final usage chunk (when
//	                   stream_options.include_usage) has empty choices.
package openai

import "encoding/json"

// ChatRequest is the subset of POST /v1/chat/completions we send/accept.
type ChatRequest struct {
	Model      string          `json:"model"`
	Messages   []ChatMessage   `json:"messages"`
	Tools      []Tool          `json:"tools,omitempty"`
	ToolChoice json.RawMessage `json:"tool_choice,omitempty"`
	Stream     bool            `json:"stream,omitempty"`
	MaxTokens  *int            `json:"max_tokens,omitempty"`
	// Sampling temperature, carried through unchanged. VERIFY V7 (request body
	// `temperature`): https://platform.openai.com/docs/api-reference/chat
	Temperature   *float64       `json:"temperature,omitempty"`
	StreamOptions *StreamOptions `json:"stream_options,omitempty"`
}

// Tool is the OpenAI function-tool shape: {"type":"function","function":{...}}.
type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction holds the schema; Parameters is a JSON Schema object.
type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// ChatMessage carries text content plus the tool-call fields needed to replay a
// deref/search turn upstream (STEP-11): an assistant message may carry tool_calls
// and a tool message carries a tool_call_id. Full tool-call transpilation (all
// providers, golden round-trips) is STEP-12.
type ChatMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCalls  []ToolCallWire `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

// ToolCallWire is a non-streamed assistant tool call: arguments is a JSON string.
// ExtraContent is an opaque provider extension (OpenAI `extra_content`) passed
// through verbatim — e.g. Gemini 3's {"google":{"thought_signature":...}}, which
// must be echoed back on the follow-up turn (VERIFY: ai.google.dev/gemini-api/docs/openai).
type ToolCallWire struct {
	ID           string           `json:"id"`
	Type         string           `json:"type"`
	Function     ToolCallFunction `json:"function"`
	ExtraContent json.RawMessage  `json:"extra_content,omitempty"`
}

// ToolCallFunction.Arguments is a JSON-encoded string, per the OpenAI format.
type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolCallDelta is a streamed tool-call fragment. The mock emits a complete call
// in one chunk; accumulating fragments across chunks is STEP-12. ExtraContent is
// the opaque provider extension (see ToolCallWire) as it rides on a streamed call.
type ToolCallDelta struct {
	Index        int              `json:"index"`
	ID           string           `json:"id,omitempty"`
	Type         string           `json:"type,omitempty"`
	Function     ToolCallFunction `json:"function"`
	ExtraContent json.RawMessage  `json:"extra_content,omitempty"`
}

// StreamOptions.IncludeUsage asks for a final usage-bearing chunk.
type StreamOptions struct {
	IncludeUsage bool `json:"include_usage,omitempty"`
}

// Usage mirrors the OpenAI usage object. PromptTokensDetails.CachedTokens is the
// implicit prompt-cache hit count: OBSERVED from Gemini's OpenAI-compat endpoint on a
// repeated ~40k prompt (call 2 reported prompt_tokens_details.cached_tokens=29132 of
// prompt_tokens=31178; call 1 had no details) — see docs/18. Field shape per VERIFY V7
// (usage object): https://platform.openai.com/docs/api-reference/chat/object
// CachedInputTokens is the gateway's own client-facing field (the reference agent reads
// `cached_input_tokens`); it is set only when building the client response.
type Usage struct {
	PromptTokens        int                  `json:"prompt_tokens"`
	CompletionTokens    int                  `json:"completion_tokens"`
	TotalTokens         int                  `json:"total_tokens"`
	PromptTokensDetails *PromptTokensDetails `json:"prompt_tokens_details,omitempty"`
	CachedInputTokens   int                  `json:"cached_input_tokens,omitempty"`
}

// PromptTokensDetails carries the cached-prompt-token breakdown of an upstream usage.
type PromptTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
}

// Delta is the incremental content on a streaming choice.
type Delta struct {
	Role      string          `json:"role,omitempty"`
	Content   string          `json:"content,omitempty"`
	ToolCalls []ToolCallDelta `json:"tool_calls,omitempty"`
}

// ChunkChoice is one choice inside a streaming chunk.
type ChunkChoice struct {
	Index        int     `json:"index"`
	Delta        Delta   `json:"delta"`
	FinishReason *string `json:"finish_reason"`
}

// Chunk is a single "chat.completion.chunk" streamed as one SSE data line.
type Chunk struct {
	ID      string        `json:"id"`
	Object  string        `json:"object"`
	Created int64         `json:"created"`
	Model   string        `json:"model"`
	Choices []ChunkChoice `json:"choices"`
	Usage   *Usage        `json:"usage,omitempty"`
}

// RespChoice is one choice in a non-streaming response.
type RespChoice struct {
	Index        int         `json:"index"`
	Message      ChatMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

// CompletionResponse is a non-streaming "chat.completion".
type CompletionResponse struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Created int64        `json:"created"`
	Model   string       `json:"model"`
	Choices []RespChoice `json:"choices"`
	Usage   Usage        `json:"usage"`
}

// ErrorBody is the OpenAI error envelope.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail mirrors error.{message,type,param,code}.
type ErrorDetail struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param,omitempty"`
	Code    *string `json:"code,omitempty"`
}
