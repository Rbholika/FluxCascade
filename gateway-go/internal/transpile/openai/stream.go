package openai

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
)

// sseDataPrefix and doneSentinel are the OpenAI stream framing (verified in the
// API reference; see wire.go).
const (
	sseDataPrefix = "data:"
	doneSentinel  = "[DONE]"
)

// DecodeStream turns an OpenAI SSE body into a canonical EventStream. Closing it
// closes the underlying body, which is how the router cancels an attempt.
func DecodeStream(rc io.ReadCloser) provider.EventStream {
	sc := bufio.NewScanner(rc)
	// Allow long data lines (big chunks); default is 64 KiB.
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	return &stream{rc: rc, sc: sc}
}

type stream struct {
	rc io.ReadCloser
	sc *bufio.Scanner
}

// Next returns the next canonical event, or io.EOF at the end. It honors ctx
// cancellation between lines; a blocked read is unblocked by Close (the client
// cancels by closing the body).
func (s *stream) Next(ctx context.Context) (canonical.Event, error) {
	if err := ctx.Err(); err != nil {
		return canonical.Event{}, err
	}
	for s.sc.Scan() {
		line := strings.TrimRight(s.sc.Text(), "\r")
		if !strings.HasPrefix(line, sseDataPrefix) {
			continue // skip blank lines, comments, and event: lines
		}
		data := strings.TrimSpace(line[len(sseDataPrefix):])
		if data == "" {
			continue
		}
		if data == doneSentinel {
			return canonical.Event{Type: canonical.EventDone}, nil
		}
		var chunk Chunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return canonical.Event{}, fmt.Errorf("decode chunk: %w", err)
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			return canonical.Event{Type: canonical.EventTextDelta, Text: chunk.Choices[0].Delta.Content}, nil
		}
		// A tool call in the delta. The mock sends a whole call in one chunk;
		// accumulating argument fragments across chunks is STEP-12.
		if len(chunk.Choices) > 0 && len(chunk.Choices[0].Delta.ToolCalls) > 0 {
			tc := chunk.Choices[0].Delta.ToolCalls[0]
			if tc.Function.Name != "" {
				return canonical.Event{Type: canonical.EventToolCall, ToolCall: &canonical.ToolCall{
					ID: tc.ID, OrigID: tc.ID, Name: tc.Function.Name,
					Arguments: json.RawMessage(tc.Function.Arguments), // OpenAI arguments is a JSON string = object text
				}}, nil
			}
		}
		// A final usage chunk has empty choices and a populated usage object.
		if chunk.Usage != nil {
			return canonical.Event{Type: canonical.EventUsage, Usage: &canonical.Usage{
				InputTokens:  chunk.Usage.PromptTokens,
				OutputTokens: chunk.Usage.CompletionTokens,
				Model:        chunk.Model,
			}}, nil
		}
		// Role-only first delta or finish-reason-only chunk: nothing to emit.
	}
	if err := s.sc.Err(); err != nil {
		return canonical.Event{}, err
	}
	return canonical.Event{}, io.EOF
}

func (s *stream) Close() error { return s.rc.Close() }

// EncodeEvent renders a canonical event as the OpenAI SSE bytes a client
// expects. id/model fill the chunk envelope. This is how the gateway streams
// back to OpenAI clients (used from STEP-04 on); here it also gives us a
// round-trip test against DecodeStream.
func EncodeEvent(ev canonical.Event, id, model string) ([]byte, error) {
	switch ev.Type {
	case canonical.EventDone:
		return []byte("data: " + doneSentinel + "\n\n"), nil
	case canonical.EventTextDelta:
		return sseData(Chunk{
			ID: id, Object: "chat.completion.chunk", Model: model,
			Choices: []ChunkChoice{{Index: 0, Delta: Delta{Content: ev.Text}}},
		})
	case canonical.EventUsage:
		u := &Usage{}
		if ev.Usage != nil {
			u.PromptTokens = ev.Usage.InputTokens
			u.CompletionTokens = ev.Usage.OutputTokens
			u.TotalTokens = ev.Usage.InputTokens + ev.Usage.OutputTokens
		}
		return sseData(Chunk{
			ID: id, Object: "chat.completion.chunk", Model: model,
			Choices: []ChunkChoice{}, Usage: u,
		})
	case canonical.EventToolCall:
		tc := ev.ToolCall
		if tc == nil {
			return nil, fmt.Errorf("tool_call event without a tool call")
		}
		return sseData(Chunk{
			ID: id, Object: "chat.completion.chunk", Model: model,
			Choices: []ChunkChoice{{Index: 0, Delta: Delta{ToolCalls: []ToolCallDelta{{
				Index: 0, ID: tc.ID, Type: "function",
				Function: ToolCallFunction{Name: tc.Name, Arguments: string(tc.Arguments)},
			}}}}},
		})
	case canonical.EventError:
		msg := "upstream error"
		if ev.Err != nil {
			msg = ev.Err.Error()
		}
		return sseData(ErrorBody{Error: ErrorDetail{Message: msg, Type: "flux_error"}})
	default:
		return nil, fmt.Errorf("cannot encode event type %q", ev.Type)
	}
}

func sseData(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := append([]byte("data: "), b...)
	return append(out, '\n', '\n'), nil
}
