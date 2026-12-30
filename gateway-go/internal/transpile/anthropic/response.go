package anthropic

import (
	"encoding/json"
	"io"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

const (
	respMsgID = "msg_flux"
	respModel = "flux"
)

// EncodeMessage assembles a canonical event stream into one non-streaming
// Anthropic Message (for a non-streaming /v1/messages client). Text parts
// concatenate into a text block; tool calls become tool_use blocks; stop_reason
// is "tool_use" when the turn ended on a tool call (VERIFY V8).
func EncodeMessage(events []canonical.Event) ResponseMessage {
	var text string
	var toolBlocks []Block
	var usage Usage
	for _, ev := range events {
		switch ev.Type {
		case canonical.EventTextDelta:
			text += ev.Text
		case canonical.EventToolCall:
			if ev.ToolCall == nil {
				continue
			}
			toolBlocks = append(toolBlocks, Block{
				Type: "tool_use", ID: ev.ToolCall.ID, Name: ev.ToolCall.Name,
				Input: nonEmptyInput(ev.ToolCall.Arguments),
			})
		case canonical.EventUsage:
			if ev.Usage != nil {
				usage = Usage{InputTokens: ev.Usage.InputTokens, OutputTokens: ev.Usage.OutputTokens}
			}
		}
	}
	var content []Block
	if text != "" {
		content = append(content, Block{Type: "text", Text: text})
	}
	content = append(content, toolBlocks...)
	if content == nil {
		content = []Block{}
	}
	stop := "end_turn"
	if len(toolBlocks) > 0 {
		stop = "tool_use"
	}
	return ResponseMessage{
		ID: respMsgID, Type: "message", Role: "assistant",
		Content: content, Model: respModel, StopReason: stop, Usage: usage,
	}
}

// StreamEncoder writes the Anthropic SSE event sequence for a response built
// from canonical events. It is stateful because Anthropic framing is: one
// message_start, then per content block a start/delta(s)/stop, then message_delta
// and message_stop (VERIFY V8 streaming). The gateway drives it one canonical
// event at a time, then calls Finish.
type StreamEncoder struct {
	w     io.Writer
	flush func()

	started  bool
	openKind string // "", "text", "tool"
	index    int

	inputTokens  int
	outputTokens int
	sawToolCall  bool
}

// NewStreamEncoder builds an encoder writing to w; flush may be nil.
func NewStreamEncoder(w io.Writer, flush func()) *StreamEncoder {
	return &StreamEncoder{w: w, flush: flush}
}

func (e *StreamEncoder) event(name string, payload any) {
	b, _ := json.Marshal(payload)
	_, _ = io.WriteString(e.w, "event: "+name+"\n")
	_, _ = io.WriteString(e.w, "data: ")
	_, _ = e.w.Write(b)
	_, _ = io.WriteString(e.w, "\n\n")
	if e.flush != nil {
		e.flush()
	}
}

func (e *StreamEncoder) ensureStarted() {
	if e.started {
		return
	}
	e.started = true
	e.event("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id": respMsgID, "type": "message", "role": "assistant",
			"content": []any{}, "model": respModel, "stop_reason": nil,
			"stop_sequence": nil, "usage": Usage{InputTokens: e.inputTokens, OutputTokens: 0},
		},
	})
}

func (e *StreamEncoder) closeBlock() {
	if e.openKind == "" {
		return
	}
	e.event("content_block_stop", map[string]any{"type": "content_block_stop", "index": e.index})
	e.index++
	e.openKind = ""
}

// Forward encodes one canonical event into the Anthropic stream.
func (e *StreamEncoder) Forward(ev canonical.Event) {
	switch ev.Type {
	case canonical.EventTextDelta:
		e.ensureStarted()
		if e.openKind != "text" {
			e.closeBlock()
			e.event("content_block_start", map[string]any{
				"type": "content_block_start", "index": e.index,
				"content_block": map[string]any{"type": "text", "text": ""},
			})
			e.openKind = "text"
		}
		e.event("content_block_delta", map[string]any{
			"type": "content_block_delta", "index": e.index,
			"delta": map[string]any{"type": "text_delta", "text": ev.Text},
		})
	case canonical.EventToolCall:
		if ev.ToolCall == nil {
			return
		}
		e.ensureStarted()
		e.closeBlock()
		e.sawToolCall = true
		e.event("content_block_start", map[string]any{
			"type": "content_block_start", "index": e.index,
			"content_block": map[string]any{"type": "tool_use", "id": ev.ToolCall.ID, "name": ev.ToolCall.Name, "input": map[string]any{}},
		})
		e.openKind = "tool"
		// The whole call is known, so the assembled arguments go in one delta.
		e.event("content_block_delta", map[string]any{
			"type": "content_block_delta", "index": e.index,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": string(nonEmptyInput(ev.ToolCall.Arguments))},
		})
		e.closeBlock() // emits content_block_stop and advances the index
	case canonical.EventUsage:
		if ev.Usage != nil {
			e.inputTokens = ev.Usage.InputTokens
			e.outputTokens = ev.Usage.OutputTokens
		}
	case canonical.EventError:
		msg := "upstream error"
		if ev.Err != nil {
			msg = ev.Err.Error()
		}
		e.event("error", ErrorBody{Type: "error", Error: ErrorDetail{Type: "api_error", Message: msg}})
	}
}

// Finish closes any open block and writes message_delta + message_stop.
func (e *StreamEncoder) Finish() {
	e.ensureStarted()
	e.closeBlock()
	stop := "end_turn"
	if e.sawToolCall {
		stop = "tool_use"
	}
	e.event("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stop, "stop_sequence": nil},
		"usage": Usage{OutputTokens: e.outputTokens},
	})
	e.event("message_stop", map[string]any{"type": "message_stop"})
}

// EncodeErrorBody renders the Anthropic error envelope (for a non-streaming
// error response). The HTTP status is set by the caller.
func EncodeErrorBody(errType, message string) []byte {
	b, _ := json.Marshal(ErrorBody{Type: "error", Error: ErrorDetail{Type: errType, Message: message}})
	return b
}
