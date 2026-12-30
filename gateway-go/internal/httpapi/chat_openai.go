package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/deref"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/offload"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/toolsel"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/openai"
)

// respID is the id put on responses the gateway synthesizes to the client.
const respID = "chatcmpl-flux"

// handleChatCompletions is the OpenAI-compatible passthrough (STEP-04 stub):
// decode → canonical → router (one provider) → stream back. Tool selection,
// compiling and offloading slot in at later steps.
func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		// http.MaxBytesReader surfaces the limit here as a read error.
		s.writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body too large")
		return
	}
	req, err := openai.DecodeRequest(body)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "unsupported_field", "could not decode request: "+err.Error())
		return
	}

	sid := r.Header.Get(telemetry.HdrSessionID)
	if sid == "" {
		sid = "s_" + randHex(8)
	}
	req.SessionID = sid
	req.TaskID = r.Header.Get(telemetry.HdrTaskID)

	// Tool selection (STEP-09): replace the client's candidate tools with the set
	// the strategy chose for this caller's role. Skipped when no selector is
	// wired (the STEP-04 passthrough path, used by some tests).
	var strategy string
	toolsSent := len(req.Tools)
	if s.sel != nil {
		mask, _ := RoleMaskFrom(r.Context())
		sel, selErr := s.sel.Select(r.Context(), req, toolsel.Caller{Mask: mask}, r.Header.Get(telemetry.HdrStrategy))
		if selErr != nil {
			// Retrieval unreachable at task start → the request can't be served
			// (docs/03 §3.7). A Redis outage is absorbed inside Select (degraded),
			// not surfaced here.
			s.log.Warn("tool selection failed", "request_id", RequestIDFrom(r.Context()), "err", selErr.Error())
			s.writeError(w, http.StatusServiceUnavailable, "retrieval_unavailable", "tool selection failed: "+selErr.Error())
			return
		}
		req.Tools = sel.Tools
		strategy = sel.Strategy
		toolsSent = len(sel.Tools)
	}

	// Pointer offloading (STEP-11): replace oversized tool results in the history
	// with ref projections before compiling, so the big bytes never reach the
	// prefix and the model reads them on demand via flux_deref. When offloading is
	// on, flux_deref is added to the tool set (docs/03 §3.7); role is already
	// enforced (it is a flux tool the policy keeps).
	var offloadedBytes int
	if s.off != nil && s.off.Enabled() {
		// Apply on a clone so a mid-way store failure can't leave the request
		// half-offloaded (projections whose refs we'd then never expose).
		work := req.Clone()
		ores, oerr := s.off.Apply(r.Context(), work)
		if oerr != nil {
			// Accepted degradation (docs/03 §3.7): ref store (Redis) down →
			// serve this request without offloading and without flux_deref
			// rather than fail it. Flag it so it's visible in logs and traces.
			s.log.Warn("offload store unavailable; serving without offloading (degraded)",
				"request_id", RequestIDFrom(r.Context()), "err", oerr.Error())
			trace.SpanFromContext(r.Context()).SetAttributes(attribute.Bool("flux.degraded", true))
		} else {
			req = work
			offloadedBytes = ores.BytesOffloaded
			req.Tools = append(req.Tools, offload.DerefTool())
		}
	}

	// Context compiler (STEP-10): sort tools, canonicalize schemas, move volatile
	// values out of the cacheable prefix, and fingerprint it. The hash is stable
	// across turns of a task whenever the tool set + static system are unchanged.
	var prefixHash string
	if s.comp != nil {
		compiled, info, cerr := s.comp.Compile(r.Context(), req)
		if cerr != nil {
			s.log.Warn("compile failed", "request_id", RequestIDFrom(r.Context()), "err", cerr.Error())
			s.writeError(w, http.StatusBadRequest, "unsupported_field", "could not compile request: "+cerr.Error())
			return
		}
		req = compiled
		prefixHash = info.Short()
	}

	toolsSent = len(req.Tools) // the set actually sent upstream (incl. flux tools)

	// writeHeaders sets the X-Flux-* response headers from the first hop's routing
	// result. It runs only after the first upstream event (D11): X-Flux-Provider
	// is then truthful and failover-before-first-byte still holds.
	h := w.Header()
	writeHeaders := func(result router.Result) {
		h.Set(telemetry.HdrSessionID, sid)
		h.Set(telemetry.HdrProvider, result.Provider)
		h.Set(telemetry.HdrFailover, strconv.Itoa(result.Failover))
		h.Set(telemetry.HdrAttempts, result.Attempts)
		if strategy != "" {
			h.Set(telemetry.HdrStrategy, strategy)
		}
		h.Set(telemetry.HdrToolsSent, strconv.Itoa(toolsSent))
		if prefixHash != "" {
			h.Set(telemetry.HdrPrefixHash, prefixHash)
		}
		if offloadedBytes > 0 {
			h.Set(telemetry.HdrOffloadedBytes, strconv.Itoa(offloadedBytes))
		}
		if tid := telemetry.TraceIDFromContext(r.Context()); tid != "" {
			h.Set(telemetry.HdrTraceID, tid)
		}
	}

	// r.Context() carries the gateway.request span and is cancelled when the
	// client disconnects, which cancels the upstream call (requirement 4).
	if s.loop != nil {
		s.serveWithLoop(r, w, req, writeHeaders, strategy)
		return
	}

	// Legacy single-shot path (no deref loop wired, e.g. passthrough tests).
	es, result, err := s.rtr.Route(r.Context(), req)
	if err != nil {
		s.log.Warn("all providers failed",
			"request_id", RequestIDFrom(r.Context()),
			"attempts", result.Attempts,
			"err", err.Error(),
		)
		s.writeError(w, http.StatusServiceUnavailable, "all_providers_failed", "all providers failed: "+result.Attempts)
		return
	}
	defer es.Close()
	writeHeaders(result)
	if req.Stream {
		s.streamToOpenAIClient(r.Context(), w, es)
		return
	}
	s.completeToOpenAIClient(r.Context(), w, es)
}

// serveWithLoop runs the bounded deref/search loop (STEP-11). The loop owns the
// upstream calls; headers are written on the first hop via writeHeaders, text
// streams through forward, and any client tool calls from the final hop are
// emitted after. A final SSE comment reports the hop count.
func (s *Server) serveWithLoop(r *http.Request, w http.ResponseWriter, req *canonical.Request,
	writeHeaders func(router.Result), strategy string) {
	ctx := r.Context()

	// search_tools is only live under core_plus_search (the only strategy that
	// adds tools mid-task). Deref-only tasks pass nil.
	var searchFn deref.SearchFunc
	if s.sel != nil && strategy == "core_plus_search" {
		mask, _ := RoleMaskFrom(ctx)
		offloadOn := s.off != nil && s.off.Enabled()
		searchFn = func(ctx context.Context, query string, k int) ([]canonical.Tool, error) {
			merged, err := s.sel.AppendSearchResults(ctx, req.SessionID, req.TaskID, query, toolsel.Caller{Mask: mask}, k)
			if err != nil {
				return nil, err
			}
			if offloadOn {
				merged = append(merged, offload.DerefTool()) // keep flux_deref available next hop
			}
			return merged, nil
		}
	}

	stream := req.Stream
	flusher, _ := w.(http.Flusher)
	headersWritten := false
	onFirst := func(result router.Result) {
		writeHeaders(result)
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
		}
		headersWritten = true
	}

	// forward handles text/usage events. Streaming writes SSE as they arrive;
	// non-streaming accumulates for a single JSON response.
	var content string
	var usage *canonical.Usage
	forward := func(ev canonical.Event) {
		if stream {
			if b, encErr := openai.EncodeEvent(ev, respID, "flux"); encErr == nil && len(b) > 0 {
				_, _ = w.Write(b)
				flushIf(flusher)
			}
			return
		}
		switch ev.Type {
		case canonical.EventTextDelta:
			content += ev.Text
		case canonical.EventUsage:
			usage = ev.Usage
		}
	}

	res, err := s.loop.Run(ctx, req, s.rtr, onFirst, forward, searchFn)
	if err != nil {
		if !headersWritten {
			// Hop-0 failure: nothing sent yet, so a clean 503.
			s.log.Warn("all providers failed", "request_id", RequestIDFrom(ctx), "attempts", res.First.Attempts, "err", err.Error())
			s.writeError(w, http.StatusServiceUnavailable, "all_providers_failed", "all providers failed: "+res.First.Attempts)
			return
		}
		// Mid-stream failure after the body started: no failover (D11).
		s.log.Warn("deref loop error after first byte", "request_id", RequestIDFrom(ctx), "err", err.Error())
		if stream {
			if b, encErr := openai.EncodeEvent(canonical.Event{Type: canonical.EventError, Err: err}, respID, "flux"); encErr == nil {
				_, _ = w.Write(b)
				flushIf(flusher)
			}
		}
		return
	}

	if stream {
		// Emit any final-hop client tool calls, then a hop-count comment.
		for i := range res.ClientToolCalls {
			tc := res.ClientToolCalls[i]
			if b, encErr := openai.EncodeEvent(canonical.Event{Type: canonical.EventToolCall, ToolCall: &tc}, respID, "flux"); encErr == nil {
				_, _ = w.Write(b)
			}
		}
		// Hop-count comment before [DONE], so a client that stops at [DONE] still sees it.
		fmt.Fprintf(w, ": flux deref_hops=%d\n\n", res.Hops)
		io.WriteString(w, "data: [DONE]\n\n")
		flushIf(flusher)
		return
	}

	// Non-streaming: assemble one completion. (Tool calls in a non-streamed
	// response get full fidelity in STEP-12; here text is the common case.)
	resp := openai.CompletionResponse{
		ID: respID, Object: "chat.completion", Model: "flux",
		Choices: []openai.RespChoice{{Index: 0, Message: openai.ChatMessage{Role: "assistant", Content: content}, FinishReason: "stop"}},
	}
	if usage != nil {
		resp.Usage = openai.Usage{PromptTokens: usage.InputTokens, CompletionTokens: usage.OutputTokens, TotalTokens: usage.InputTokens + usage.OutputTokens}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) streamToOpenAIClient(ctx context.Context, w http.ResponseWriter, es provider.EventStream) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)
	for {
		ev, err := es.Next(ctx)
		if err == io.EOF {
			return
		}
		if err != nil {
			// Error after the first byte: no failover (D11). Emit an error
			// event in the client's format and stop.
			if b, encErr := openai.EncodeEvent(canonical.Event{Type: canonical.EventError, Err: err}, respID, "flux"); encErr == nil {
				_, _ = w.Write(b)
				flushIf(flusher)
			}
			return
		}
		b, encErr := openai.EncodeEvent(ev, respID, "flux")
		if encErr != nil {
			continue
		}
		_, _ = w.Write(b)
		flushIf(flusher)
	}
}

func (s *Server) completeToOpenAIClient(ctx context.Context, w http.ResponseWriter, es provider.EventStream) {
	var content string
	var usage *canonical.Usage
	for {
		ev, err := es.Next(ctx)
		if err == io.EOF {
			break
		}
		if err != nil {
			s.writeError(w, http.StatusBadGateway, "upstream_midstream", "upstream error: "+err.Error())
			return
		}
		switch ev.Type {
		case canonical.EventTextDelta:
			content += ev.Text
		case canonical.EventUsage:
			usage = ev.Usage
		}
	}
	resp := openai.CompletionResponse{
		ID: respID, Object: "chat.completion", Model: "flux",
		Choices: []openai.RespChoice{{Index: 0, Message: openai.ChatMessage{Role: "assistant", Content: content}, FinishReason: "stop"}},
	}
	if usage != nil {
		resp.Usage = openai.Usage{PromptTokens: usage.InputTokens, CompletionTokens: usage.OutputTokens, TotalTokens: usage.InputTokens + usage.OutputTokens}
	}
	writeJSON(w, http.StatusOK, resp)
}

func flushIf(f http.Flusher) {
	if f != nil {
		f.Flush()
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "0"
	}
	return hex.EncodeToString(b)
}
