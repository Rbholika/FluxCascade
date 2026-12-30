package deref

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/offload"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// searchToolName is the core_plus_search meta-tool handled inside this loop
// (kept as a local constant to avoid importing toolsel just for the string).
const searchToolName = "search_tools"

// RefResolver resolves a ref within a session (satisfied by session.RedisStore).
type RefResolver interface {
	GetRef(ctx context.Context, sessionID, id string) (content []byte, ctype string, found bool, err error)
}

// Router is the subset of *router.Router the loop drives (so each hop is a fresh
// upstream call that can fail over on its own, D11).
type Router interface {
	Route(ctx context.Context, req *canonical.Request) (provider.EventStream, router.Result, error)
}

// SearchFunc runs retrieval for a search_tools call and returns the new full
// task tool set (nil disables search_tools, i.e. non-core_plus_search strategies).
type SearchFunc func(ctx context.Context, query string, k int) ([]canonical.Tool, error)

// Loop is the bounded flux_deref / search_tools loop.
type Loop struct {
	maxHops int
	refs    RefResolver
	log     *slog.Logger
}

func New(maxHops int, refs RefResolver, log *slog.Logger) *Loop {
	if maxHops < 0 {
		maxHops = 0
	}
	return &Loop{maxHops: maxHops, refs: refs, log: log}
}

// Result is what the HTTP layer needs after the loop finishes.
type Result struct {
	First           router.Result        // first hop's routing outcome (for X-Flux-* headers)
	Hops            int                  // number of deref/search resolution hops performed
	LimitHit        bool                 // the hop cap was reached with work still pending
	ClientToolCalls []canonical.ToolCall // non-flux tool calls from the final hop, for the client
}

// Run drives the request through the router, resolving gateway tool calls
// (flux_deref, search_tools) in a bounded loop. Text/usage events are forwarded
// immediately via forward (they stream through); tool calls are buffered per hop
// (D11/§3.10). onFirst fires once, right after the first hop's upstream call
// succeeds and before any event is forwarded, so the caller can set headers
// before the body starts (D11 failover-before-first-byte). search may be nil.
// req is mutated as the conversation grows.
func (l *Loop) Run(ctx context.Context, req *canonical.Request, rtr Router,
	onFirst func(router.Result), forward func(canonical.Event), search SearchFunc) (Result, error) {
	ctx, span := telemetry.Tracer().Start(ctx, "deref.loop")
	defer span.End()

	var res Result
	for hop := 0; ; hop++ {
		es, rr, err := rtr.Route(ctx, req)
		if hop == 0 {
			res.First = rr
			if err == nil && onFirst != nil {
				onFirst(rr)
			}
		}
		if err != nil {
			// Hop 0 error → the caller maps it to 503. A later hop is a new
			// upstream call that already failed over internally; surface it.
			return res, err
		}
		calls, ferr := drain(ctx, es, forward)
		_ = es.Close()
		if ferr != nil {
			return res, ferr
		}

		derefCalls, searchCalls, clientCalls := classify(calls)
		if len(derefCalls) == 0 && len(searchCalls) == 0 {
			res.ClientToolCalls = clientCalls // terminal hop: client's calls go out
			span.SetAttributes(attribute.Int("flux.deref_hops", res.Hops))
			return res, nil
		}
		if hop >= l.maxHops {
			res.LimitHit = true
			res.ClientToolCalls = clientCalls
			// A short note so the client sees why the answer stops here.
			forward(canonical.Event{Type: canonical.EventTextDelta, Text: "\n[flux: deref hop limit reached]"})
			span.SetAttributes(attribute.Int("flux.deref_hops", res.Hops), attribute.Bool("flux.deref_limit_hit", true))
			return res, nil
		}

		// Resolve this hop: record the assistant turn, then append tool results.
		res.Hops = hop + 1
		req.Messages = append(req.Messages, assistantTurn(calls))
		for _, c := range derefCalls {
			req.Messages = append(req.Messages, l.resolveDeref(ctx, req.SessionID, c))
		}
		for _, c := range searchCalls {
			req.Messages = append(req.Messages, l.resolveSearch(ctx, req, c, search))
		}
	}
}

// drain reads a hop's stream to EOF, forwarding text/usage/done and buffering
// tool calls.
func drain(ctx context.Context, es provider.EventStream, forward func(canonical.Event)) ([]canonical.ToolCall, error) {
	var calls []canonical.ToolCall
	for {
		ev, err := es.Next(ctx)
		if err == io.EOF {
			return calls, nil
		}
		if err != nil {
			return calls, err
		}
		if ev.Type == canonical.EventToolCall && ev.ToolCall != nil {
			calls = append(calls, *ev.ToolCall)
			continue
		}
		forward(ev)
	}
}

func classify(calls []canonical.ToolCall) (deref, search, client []canonical.ToolCall) {
	for _, c := range calls {
		switch c.Name {
		case offload.DerefToolName:
			deref = append(deref, c)
		case searchToolName:
			search = append(search, c)
		default:
			client = append(client, c)
		}
	}
	return
}

// resolveDeref reads a ref within the caller's session only (cross-session →
// "ref not found", T2) and returns the tool result. It NEVER adds tools (T3): a
// deref result is read-only content.
func (l *Loop) resolveDeref(ctx context.Context, sessionID string, c canonical.ToolCall) canonical.Message {
	ref := argString(c.Arguments, "ref")
	id := strings.TrimPrefix(ref, "ref://")
	path := argString(c.Arguments, "path")
	maxChars := argInt(c.Arguments, "max_chars")

	content, ctype, found, err := l.refs.GetRef(ctx, sessionID, id)
	if err != nil {
		return toolResult(c.ID, "deref failed: "+err.Error(), true)
	}
	if !found {
		return toolResult(c.ID, "ref not found", true) // includes cross-session refs
	}
	out, err := Extract(content, ctype, path, maxChars)
	if err != nil {
		return toolResult(c.ID, "deref error: "+err.Error(), true)
	}
	return toolResult(c.ID, out, false)
}

// resolveSearch runs retrieval, updates the task tool set for the next hop, and
// returns the found tool names as the tool result. This is the ONLY path that
// adds tools (intended, core_plus_search); deref never does (T3).
func (l *Loop) resolveSearch(ctx context.Context, req *canonical.Request, c canonical.ToolCall, search SearchFunc) canonical.Message {
	if search == nil {
		return toolResult(c.ID, "search_tools is not enabled for this task", true)
	}
	query := argString(c.Arguments, "query")
	k := argInt(c.Arguments, "k")
	tools, err := search(ctx, query, k)
	if err != nil {
		return toolResult(c.ID, "search failed: "+err.Error(), true)
	}
	req.Tools = tools // the new set is visible to the model on the next hop
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	return toolResult(c.ID, "added tools: "+strings.Join(names, ", "), false)
}

func assistantTurn(calls []canonical.ToolCall) canonical.Message {
	parts := make([]canonical.Part, len(calls))
	for i := range calls {
		c := calls[i]
		parts[i] = canonical.Part{Type: canonical.PartToolCall, ToolCall: &c}
	}
	return canonical.Message{Role: canonical.RoleAssistant, Parts: parts}
}

func toolResult(callID, content string, isErr bool) canonical.Message {
	return canonical.Message{Role: canonical.RoleTool, Parts: []canonical.Part{{
		Type:       canonical.PartToolResult,
		ToolResult: &canonical.ToolResult{CallID: callID, Content: content, IsError: isErr},
	}}}
}

func argString(raw json.RawMessage, key string) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func argInt(raw json.RawMessage, key string) int {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return 0
	}
	if f, ok := m[key].(float64); ok {
		return int(f)
	}
	return 0
}
