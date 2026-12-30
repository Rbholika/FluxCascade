package deref

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/offload"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
)

// --- fakes -----------------------------------------------------------------

type fakeStream struct {
	events []canonical.Event
	i      int
}

func (f *fakeStream) Next(context.Context) (canonical.Event, error) {
	if f.i >= len(f.events) {
		return canonical.Event{}, io.EOF
	}
	ev := f.events[f.i]
	f.i++
	return ev, nil
}
func (f *fakeStream) Close() error { return nil }

// fakeRouter returns one scripted hop per Route call, in order.
type fakeRouter struct {
	hops  [][]canonical.Event
	calls int
	// seen records the request's message count at each hop, to confirm the loop
	// grows the conversation.
	seenMsgs []int
	last     string // content of the most recent tool result the loop appended
}

func (f *fakeRouter) Route(_ context.Context, req *canonical.Request) (provider.EventStream, router.Result, error) {
	f.seenMsgs = append(f.seenMsgs, len(req.Messages))
	for _, m := range req.Messages {
		for _, p := range m.Parts {
			if p.Type == canonical.PartToolResult && p.ToolResult != nil {
				f.last = p.ToolResult.Content
			}
		}
	}
	var evs []canonical.Event
	if f.calls < len(f.hops) {
		evs = f.hops[f.calls]
	}
	f.calls++
	return &fakeStream{events: evs}, router.Result{Provider: "mock", Attempts: "mock:ok"}, nil
}

type fakeRefs struct {
	m map[string]refEntry // key: session|id
}
type refEntry struct {
	content []byte
	ctype   string
}

func (f *fakeRefs) GetRef(_ context.Context, session, id string) ([]byte, string, bool, error) {
	e, ok := f.m[session+"|"+id]
	if !ok {
		return nil, "", false, nil
	}
	return e.content, e.ctype, true, nil
}

func text(s string) canonical.Event { return canonical.Event{Type: canonical.EventTextDelta, Text: s} }
func derefCall(ref string) canonical.Event {
	args, _ := json.Marshal(map[string]string{"ref": ref})
	return canonical.Event{Type: canonical.EventToolCall, ToolCall: &canonical.ToolCall{ID: "c1", Name: offload.DerefToolName, Arguments: args}}
}
func searchCall(q string) canonical.Event {
	args, _ := json.Marshal(map[string]string{"query": q})
	return canonical.Event{Type: canonical.EventToolCall, ToolCall: &canonical.ToolCall{ID: "s1", Name: searchToolName, Arguments: args}}
}
func clientCall(name string) canonical.Event {
	return canonical.Event{Type: canonical.EventToolCall, ToolCall: &canonical.ToolCall{ID: "x1", Name: name, Arguments: json.RawMessage(`{}`)}}
}

// --- tests -----------------------------------------------------------------

func TestLoop_ZeroHops(t *testing.T) {
	rtr := &fakeRouter{hops: [][]canonical.Event{{text("hello")}}}
	l := New(2, &fakeRefs{}, nil)
	var out string
	res, err := l.Run(context.Background(), &canonical.Request{SessionID: "s1"}, rtr, nil,
		func(ev canonical.Event) {
			if ev.Type == canonical.EventTextDelta {
				out += ev.Text
			}
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Hops != 0 || res.LimitHit {
		t.Fatalf("want 0 hops, no limit, got %+v", res)
	}
	if out != "hello" {
		t.Fatalf("text not forwarded: %q", out)
	}
	if rtr.calls != 1 {
		t.Fatalf("want 1 upstream call, got %d", rtr.calls)
	}
}

func TestLoop_OneHop(t *testing.T) {
	refs := &fakeRefs{m: map[string]refEntry{"s1|abc": {content: []byte("the full answer"), ctype: "text"}}}
	rtr := &fakeRouter{hops: [][]canonical.Event{
		{derefCall("ref://abc")}, // hop 0: ask to read
		{text("answer is 42")},   // hop 1: final text
	}}
	l := New(2, refs, nil)
	var out string
	res, err := l.Run(context.Background(), &canonical.Request{SessionID: "s1"}, rtr, nil,
		func(ev canonical.Event) {
			if ev.Type == canonical.EventTextDelta {
				out += ev.Text
			}
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Hops != 1 || res.LimitHit {
		t.Fatalf("want 1 hop, got %+v", res)
	}
	if out != "answer is 42" {
		t.Fatalf("final text wrong: %q", out)
	}
	if rtr.calls != 2 {
		t.Fatalf("want 2 upstream calls, got %d", rtr.calls)
	}
	// The conversation grew: hop 1 saw more messages than hop 0 (assistant turn + tool result).
	if rtr.seenMsgs[1] <= rtr.seenMsgs[0] {
		t.Fatalf("loop did not append the deref turn: %v", rtr.seenMsgs)
	}
}

func TestLoop_LimitHit(t *testing.T) {
	refs := &fakeRefs{m: map[string]refEntry{"s1|abc": {content: []byte("x"), ctype: "text"}}}
	// The model keeps asking to deref forever.
	rtr := &fakeRouter{hops: [][]canonical.Event{
		{derefCall("ref://abc")},
		{derefCall("ref://abc")},
		{derefCall("ref://abc")},
		{derefCall("ref://abc")},
	}}
	l := New(2, refs, nil) // cap at 2 hops
	res, err := l.Run(context.Background(), &canonical.Request{SessionID: "s1"}, rtr, nil, func(canonical.Event) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.LimitHit {
		t.Fatal("expected LimitHit")
	}
	if res.Hops != 2 {
		t.Fatalf("want 2 hops at the cap, got %d", res.Hops)
	}
	// hops 0,1,2 routed (3 calls); the 3rd still asked but the cap stopped the loop.
	if rtr.calls != 3 {
		t.Fatalf("want 3 upstream calls, got %d", rtr.calls)
	}
}

func TestLoop_CrossSessionRefNotFound(t *testing.T) {
	// Ref exists only under session "other", so s1 cannot read it (T2).
	refs := &fakeRefs{m: map[string]refEntry{"other|abc": {content: []byte("secret"), ctype: "text"}}}
	rtr := &fakeRouter{hops: [][]canonical.Event{
		{derefCall("ref://abc")},
		{text("done")},
	}}
	l := New(2, refs, nil)
	res, err := l.Run(context.Background(), &canonical.Request{SessionID: "s1"}, rtr, nil, func(canonical.Event) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Hops != 1 {
		t.Fatalf("want 1 hop, got %d", res.Hops)
	}
	// The tool result fed to hop 1 must be "ref not found", never the secret.
	if rtr.last != "ref not found" {
		t.Fatalf("cross-session deref should be 'ref not found', got %q", rtr.last)
	}
}

func TestLoop_DerefNeverAddsTools(t *testing.T) {
	refs := &fakeRefs{m: map[string]refEntry{"s1|abc": {content: []byte("data"), ctype: "text"}}}
	rtr := &fakeRouter{hops: [][]canonical.Event{{derefCall("ref://abc")}, {text("ok")}}}
	l := New(2, refs, nil)
	req := &canonical.Request{SessionID: "s1", Tools: []canonical.Tool{{Name: "a"}, {Name: "b"}}}
	before := len(req.Tools)
	if _, err := l.Run(context.Background(), req, rtr, nil, func(canonical.Event) {}, nil); err != nil {
		t.Fatal(err)
	}
	if len(req.Tools) != before {
		t.Fatalf("deref changed the tool set (T3): %d -> %d", before, len(req.Tools))
	}
}

func TestLoop_SearchAddsTools(t *testing.T) {
	rtr := &fakeRouter{hops: [][]canonical.Event{{searchCall("need csv")}, {text("done")}}}
	l := New(2, &fakeRefs{}, nil)
	req := &canonical.Request{SessionID: "s1", Tools: []canonical.Tool{{Name: "core"}}}
	search := func(_ context.Context, query string, _ int) ([]canonical.Tool, error) {
		return []canonical.Tool{{Name: "core"}, {Name: "csv_reader"}}, nil
	}
	res, err := l.Run(context.Background(), req, rtr, nil, func(canonical.Event) {}, search)
	if err != nil {
		t.Fatal(err)
	}
	if res.Hops != 1 {
		t.Fatalf("want 1 hop, got %d", res.Hops)
	}
	if len(req.Tools) != 2 || req.Tools[1].Name != "csv_reader" {
		t.Fatalf("search did not add tools for the next hop: %+v", req.Tools)
	}
}

func TestLoop_MixedDerefAndClientCalls(t *testing.T) {
	refs := &fakeRefs{m: map[string]refEntry{"s1|abc": {content: []byte("d"), ctype: "text"}}}
	// Hop 0 mixes a deref with a client call; the loop resolves the deref and
	// continues. The client call surfaces only from the final hop.
	rtr := &fakeRouter{hops: [][]canonical.Event{
		{derefCall("ref://abc"), clientCall("get_weather")},
		{clientCall("send_email")},
	}}
	l := New(2, refs, nil)
	res, err := l.Run(context.Background(), &canonical.Request{SessionID: "s1"}, rtr, nil, func(canonical.Event) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Hops != 1 {
		t.Fatalf("want 1 hop, got %d", res.Hops)
	}
	if len(res.ClientToolCalls) != 1 || res.ClientToolCalls[0].Name != "send_email" {
		t.Fatalf("only the final-hop client call should surface, got %+v", res.ClientToolCalls)
	}
}
