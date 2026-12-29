package openai

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

func TestDecodeStreamGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/stream_text.sse")
	if err != nil {
		t.Fatal(err)
	}
	es := DecodeStream(io.NopCloser(bytes.NewReader(raw)))
	defer es.Close()

	var got []canonical.EventType
	var text string
	var usage *canonical.Usage
	for {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		got = append(got, ev.Type)
		if ev.Type == canonical.EventTextDelta {
			text += ev.Text
		}
		if ev.Type == canonical.EventUsage {
			usage = ev.Usage
		}
	}

	want := []canonical.EventType{canonical.EventTextDelta, canonical.EventTextDelta, canonical.EventUsage, canonical.EventDone}
	if len(got) != len(want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if text != "Hello world" {
		t.Errorf("text = %q, want %q", text, "Hello world")
	}
	if usage == nil || usage.InputTokens != 3 || usage.OutputTokens != 2 {
		t.Errorf("usage = %+v, want input 3 output 2", usage)
	}
}

func TestEncodeEventRoundTrip(t *testing.T) {
	events := []canonical.Event{
		{Type: canonical.EventTextDelta, Text: "Hello"},
		{Type: canonical.EventUsage, Usage: &canonical.Usage{InputTokens: 3, OutputTokens: 2}},
		{Type: canonical.EventDone},
	}
	var buf bytes.Buffer
	for _, ev := range events {
		b, err := EncodeEvent(ev, "id", "m")
		if err != nil {
			t.Fatalf("EncodeEvent(%v): %v", ev.Type, err)
		}
		buf.Write(b)
	}

	es := DecodeStream(io.NopCloser(&buf))
	defer es.Close()
	for i := 0; ; i++ {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			if i != len(events) {
				t.Fatalf("decoded %d events, want %d", i, len(events))
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type != events[i].Type {
			t.Errorf("event[%d] = %q, want %q", i, ev.Type, events[i].Type)
		}
	}
}

func TestRequestRoundTrip(t *testing.T) {
	temp := 0.3
	mt := 256
	orig := &canonical.Request{
		System:      "be terse",
		Temperature: &temp,
		MaxTokens:   mt,
		Stream:      true,
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hi"}}},
			{Role: canonical.RoleAssistant, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hello"}}},
		},
	}
	body, err := EncodeRequest(orig, "mock")
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.System != orig.System {
		t.Errorf("System = %q, want %q", got.System, orig.System)
	}
	if got.MaxTokens != orig.MaxTokens || got.Stream != orig.Stream {
		t.Errorf("MaxTokens/Stream = %d/%v", got.MaxTokens, got.Stream)
	}
	if got.Temperature == nil || *got.Temperature != temp {
		t.Errorf("Temperature = %v, want %v", got.Temperature, temp)
	}
	if len(got.Messages) != 2 || got.Messages[0].Text() != "hi" || got.Messages[1].Text() != "hello" {
		t.Errorf("messages round-trip wrong: %+v", got.Messages)
	}
}

func TestDecodeRequestArrayContent(t *testing.T) {
	body := []byte(`{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]}`)
	got, err := DecodeRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Text() != "ab" {
		t.Errorf("array content not concatenated: %+v", got.Messages)
	}
}
