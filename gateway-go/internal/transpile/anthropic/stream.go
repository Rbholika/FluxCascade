package anthropic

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

// DecodeStream turns an Anthropic SSE body into a canonical EventStream. Each SSE
// "data:" line carries a JSON object whose "type" names the event, so the
// "event:" lines are ignored (VERIFY V8 streaming). Tool input arrives as
// input_json_delta fragments and is assembled, then emitted as one complete
// tool_call at content_block_stop (no partial JSON ever leaves the gateway).
func DecodeStream(rc io.ReadCloser) provider.EventStream {
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	return &stream{rc: rc, sc: sc, blocks: map[int]*blockState{}}
}

type blockState struct {
	kind string // "text" | "tool" | "thinking"
	id   string
	name string
	args strings.Builder
}

type stream struct {
	rc     io.ReadCloser
	sc     *bufio.Scanner
	blocks map[int]*blockState
	ready  []canonical.Event

	inputTokens     int
	thinkingDropped int
}

func (s *stream) Next(ctx context.Context) (canonical.Event, error) {
	if err := ctx.Err(); err != nil {
		return canonical.Event{}, err
	}
	if ev, ok := s.pop(); ok {
		return ev, nil
	}
	for s.sc.Scan() {
		line := strings.TrimRight(s.sc.Text(), "\r")
		if !strings.HasPrefix(line, "data:") {
			continue // "event:" lines and blanks carry no payload we need
		}
		data := strings.TrimSpace(line[len("data:"):])
		if data == "" {
			continue
		}
		if err := s.handle([]byte(data)); err != nil {
			return canonical.Event{}, err
		}
		if ev, ok := s.pop(); ok {
			return ev, nil
		}
	}
	if err := s.sc.Err(); err != nil {
		return canonical.Event{}, err
	}
	return canonical.Event{}, io.EOF
}

// handle decodes one SSE data object and queues the canonical events it yields.
func (s *stream) handle(data []byte) error {
	var ev struct {
		Type         string          `json:"type"`
		Index        int             `json:"index"`
		Message      json.RawMessage `json:"message"`       // message_start
		ContentBlock json.RawMessage `json:"content_block"` // content_block_start
		Delta        json.RawMessage `json:"delta"`         // content_block_delta / message_delta
		Usage        *Usage          `json:"usage"`         // message_delta
		Error        *ErrorDetail    `json:"error"`         // error
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return fmt.Errorf("decode anthropic event: %w", err)
	}

	switch ev.Type {
	case "message_start":
		var m struct {
			Message struct {
				Usage Usage `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(data, &m) == nil {
			s.inputTokens = m.Message.Usage.InputTokens
		}
	case "content_block_start":
		var cb struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		_ = json.Unmarshal(ev.ContentBlock, &cb)
		switch cb.Type {
		case "tool_use":
			s.blocks[ev.Index] = &blockState{kind: "tool", id: cb.ID, name: cb.Name}
		case "thinking", "redacted_thinking":
			s.blocks[ev.Index] = &blockState{kind: "thinking"}
			s.thinkingDropped++ // dropped and counted as failover tax (§3.11)
		default:
			s.blocks[ev.Index] = &blockState{kind: "text"}
		}
	case "content_block_delta":
		var d struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			PartialJSON string `json:"partial_json"`
		}
		_ = json.Unmarshal(ev.Delta, &d)
		switch d.Type {
		case "text_delta":
			if d.Text != "" {
				s.ready = append(s.ready, canonical.Event{Type: canonical.EventTextDelta, Text: d.Text})
			}
		case "input_json_delta":
			if b := s.blocks[ev.Index]; b != nil {
				b.args.WriteString(d.PartialJSON)
			}
			// thinking_delta / signature_delta: dropped.
		}
	case "content_block_stop":
		if b := s.blocks[ev.Index]; b != nil && b.kind == "tool" {
			args := b.args.String()
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			s.ready = append(s.ready, canonical.Event{Type: canonical.EventToolCall, ToolCall: &canonical.ToolCall{
				ID: b.id, OrigID: b.id, Name: b.name, Arguments: json.RawMessage(args),
			}})
		}
		delete(s.blocks, ev.Index)
	case "message_delta":
		out := 0
		if ev.Usage != nil {
			out = ev.Usage.OutputTokens
		}
		s.ready = append(s.ready, canonical.Event{Type: canonical.EventUsage, Usage: &canonical.Usage{
			InputTokens: s.inputTokens, OutputTokens: out, ThinkingDropped: s.thinkingDropped,
		}})
	case "message_stop":
		s.ready = append(s.ready, canonical.Event{Type: canonical.EventDone})
	case "error":
		msg := "upstream error"
		if ev.Error != nil {
			msg = ev.Error.Message
		}
		s.ready = append(s.ready, canonical.Event{Type: canonical.EventError, Err: fmt.Errorf("%s", msg)})
	case "ping":
		// nothing
	}
	return nil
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
