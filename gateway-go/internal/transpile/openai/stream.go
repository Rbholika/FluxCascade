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

	// Tool-call fragments are assembled here: OpenAI streams id/name in the first
	// fragment for an index and the arguments string in pieces across later
	// chunks (VERIFY V7, chat.completion.chunk: delta.tool_calls[].index). A
	// complete canonical tool_call is only emitted once the call is done, so the
	// event always carries parseable arguments (Defend-it: no partial JSON out).
	pending map[int]*toolAccum
	order   []int             // indices in first-seen order (parallel calls keep order)
	ready   []canonical.Event // assembled events waiting to be returned
}

type toolAccum struct {
	id, name string
	args     strings.Builder
	extra    json.RawMessage // opaque provider extension (extra_content), first non-empty kept
}

// Next returns the next canonical event, or io.EOF at the end. It honors ctx
// cancellation between lines; a blocked read is unblocked by Close (the client
// cancels by closing the body).
func (s *stream) Next(ctx context.Context) (canonical.Event, error) {
	if err := ctx.Err(); err != nil {
		return canonical.Event{}, err
	}
	if ev, ok := s.pop(); ok {
		return ev, nil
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
			s.flush() // emit any assembled calls before the terminator
			s.ready = append(s.ready, canonical.Event{Type: canonical.EventDone})
			if ev, ok := s.pop(); ok {
				return ev, nil
			}
			continue
		}
		var chunk Chunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return canonical.Event{}, fmt.Errorf("decode chunk: %w", err)
		}
		if len(chunk.Choices) > 0 {
			ch := chunk.Choices[0]
			if ch.Delta.Content != "" {
				return canonical.Event{Type: canonical.EventTextDelta, Text: ch.Delta.Content}, nil
			}
			for _, tc := range ch.Delta.ToolCalls {
				s.accumulate(tc)
			}
			// finish_reason marks the model's turn complete → the calls are whole.
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				s.flush()
			}
		}
		// A final usage chunk has empty choices and a populated usage object.
		if chunk.Usage != nil {
			s.flush() // in case finish_reason never arrived before usage
			s.ready = append(s.ready, canonical.Event{Type: canonical.EventUsage, Usage: &canonical.Usage{
				InputTokens:       chunk.Usage.PromptTokens,
				OutputTokens:      chunk.Usage.CompletionTokens,
				CachedInputTokens: cachedTokens(chunk.Usage),
				Model:             chunk.Model,
			}})
		}
		if ev, ok := s.pop(); ok {
			return ev, nil
		}
		// Otherwise role-only / argument-fragment / finish chunk with nothing ready yet.
	}
	if err := s.sc.Err(); err != nil {
		return canonical.Event{}, err
	}
	s.flush() // a stream that ends without [DONE] still yields its calls
	if ev, ok := s.pop(); ok {
		return ev, nil
	}
	return canonical.Event{}, io.EOF
}

// accumulate folds one streamed tool-call fragment into the pending call at its
// index. id and name arrive first; arguments arrive in pieces.
func (s *stream) accumulate(tc ToolCallDelta) {
	if s.pending == nil {
		s.pending = map[int]*toolAccum{}
	}
	a := s.pending[tc.Index]
	if a == nil {
		a = &toolAccum{}
		s.pending[tc.Index] = a
		s.order = append(s.order, tc.Index)
	}
	if tc.ID != "" {
		a.id = tc.ID
	}
	if tc.Function.Name != "" {
		a.name = tc.Function.Name
	}
	if len(tc.ExtraContent) > 0 && a.extra == nil {
		a.extra = tc.ExtraContent // carry the provider signature through (opaque)
	}
	a.args.WriteString(tc.Function.Arguments)
}

// flush turns every assembled call into a canonical tool_call event, in
// first-seen index order, and clears the buffer.
func (s *stream) flush() {
	for _, idx := range s.order {
		a := s.pending[idx]
		if a == nil || a.name == "" {
			continue
		}
		args := a.args.String()
		if strings.TrimSpace(args) == "" {
			args = "{}" // a no-argument call still has a valid JSON object
		}
		s.ready = append(s.ready, canonical.Event{Type: canonical.EventToolCall, ToolCall: &canonical.ToolCall{
			ID: a.id, OrigID: a.id, Name: a.name, Arguments: json.RawMessage(args), Extra: a.extra,
		}})
	}
	s.pending = nil
	s.order = nil
}

func (s *stream) pop() (canonical.Event, bool) {
	if len(s.ready) == 0 {
		return canonical.Event{}, false
	}
	ev := s.ready[0]
	s.ready = s.ready[1:]
	return ev, true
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
			u.CachedInputTokens = ev.Usage.CachedInputTokens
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
				Function:     ToolCallFunction{Name: tc.Name, Arguments: string(tc.Arguments)},
				ExtraContent: tc.Extra, // re-emit the provider signature to the client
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

// cachedTokens reads the implicit prompt-cache hit count from an upstream usage
// (usage.prompt_tokens_details.cached_tokens), 0 when the provider omits it. Observed
// populated by Gemini's OpenAI-compat endpoint on a repeated prompt (docs/18, V7).
func cachedTokens(u *Usage) int {
	if u != nil && u.PromptTokensDetails != nil {
		return u.PromptTokensDetails.CachedTokens
	}
	return 0
}
