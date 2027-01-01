package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"

	"strconv"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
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

	pr, apiErr := s.prepare(r, req)
	if apiErr != nil {
		s.writeError(w, apiErr.status, apiErr.code, apiErr.msg)
		return
	}
	req = pr.req
	r = withHedgePlan(r, pr) // D28: carry prefix hash + model for the hedged path
	writeHeaders := func(result router.Result) { s.setFluxHeaders(r, w.Header(), pr, result) }

	// r.Context() carries the gateway.request span and is cancelled when the
	// client disconnects, which cancels the upstream call (requirement 4).
	if s.loop != nil {
		s.serveWithLoop(r, w, pr, writeHeaders)
		return
	}

	// Legacy single-shot path (no deref loop wired, e.g. passthrough tests).
	es, result, err := s.rtr.Route(r.Context(), req)
	if err != nil {
		// Log status + attempts only; the upstream message goes to the client via
		// writeRouteError, never to the log (no bodies in logs).
		s.log.Warn("route failed",
			"request_id", RequestIDFrom(r.Context()),
			"attempts", result.Attempts,
			"rejected_status", rejectedStatus(err),
		)
		s.writeRouteError(w, err, result.Attempts)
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
func (s *Server) serveWithLoop(r *http.Request, w http.ResponseWriter, pr *prepResult,
	writeHeaders func(router.Result)) {
	ctx := r.Context()
	req := pr.req
	searchFn := s.searchFuncFor(r, pr)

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
			// Hop-0 failure: nothing sent yet, so a clean status. A 4xx client
			// fault reaches the client as that 4xx + the upstream reason; anything
			// else is a 503 all_providers_failed. Message goes to the client only.
			s.log.Warn("route failed", "request_id", RequestIDFrom(ctx), "attempts", res.First.Attempts, "rejected_status", rejectedStatus(err))
			s.writeRouteError(w, err, res.First.Attempts)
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

	// Non-streaming: nothing is written to the body until writeJSON below, so the
	// deref-hop count (known only now) can still go out as a response header —
	// parity with the streaming path's SSE comment. The reference agent (STEP-15)
	// uses non-streaming and reads this header for its run summary.
	w.Header().Set(telemetry.HdrDerefHops, strconv.Itoa(res.Hops))

	// Assemble one completion. Final-hop client tool calls must reach the client
	// as an assistant message with tool_calls + finish_reason "tool_calls"
	// (STEP-12 non-streamed fidelity, VERIFY V7).
	msg := openai.ChatMessage{Role: "assistant", Content: content}
	finish := "stop"
	if len(res.ClientToolCalls) > 0 {
		finish = "tool_calls"
		for _, tc := range res.ClientToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, openai.ToolCallWire{
				ID: tc.ID, Type: "function",
				Function:     openai.ToolCallFunction{Name: tc.Name, Arguments: string(tc.Arguments)},
				ExtraContent: tc.Extra, // carry the provider signature to the client (non-streamed)
			})
		}
	}
	resp := openai.CompletionResponse{
		ID: respID, Object: "chat.completion", Model: "flux",
		Choices: []openai.RespChoice{{Index: 0, Message: msg, FinishReason: finish}},
	}
	if usage != nil {
		resp.Usage = openai.Usage{PromptTokens: usage.InputTokens, CompletionTokens: usage.OutputTokens, TotalTokens: usage.InputTokens + usage.OutputTokens, CachedInputTokens: usage.CachedInputTokens}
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
		resp.Usage = openai.Usage{PromptTokens: usage.InputTokens, CompletionTokens: usage.OutputTokens, TotalTokens: usage.InputTokens + usage.OutputTokens, CachedInputTokens: usage.CachedInputTokens}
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
