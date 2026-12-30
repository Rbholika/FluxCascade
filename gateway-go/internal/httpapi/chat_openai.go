package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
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

	// r.Context() carries the gateway.request span and is cancelled when the
	// client disconnects, which cancels the upstream call (requirement 4).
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

	// Write X-Flux-* headers only now, after the first upstream event arrived,
	// so X-Flux-Provider is truthful and D11 failover-before-first-byte holds.
	h := w.Header()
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
	if tid := telemetry.TraceIDFromContext(r.Context()); tid != "" {
		h.Set(telemetry.HdrTraceID, tid)
	}

	if req.Stream {
		s.streamToOpenAIClient(r.Context(), w, es)
		return
	}
	s.completeToOpenAIClient(r.Context(), w, es)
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
