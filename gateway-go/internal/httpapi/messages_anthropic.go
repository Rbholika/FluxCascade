package httpapi

import (
	"io"
	"net/http"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/anthropic"
)

// handleMessages serves Anthropic-format clients on POST /v1/messages, reusing
// the exact same pipeline as /v1/chat/completions (toolsel → compiler → offload
// → deref → router); only decode, response encoding and the error body are
// format-specific (§3.11, req 5). That shared pipeline is what makes a request
// servable by any provider regardless of the client's wire format.
func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.writeAnthropicError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "request body too large")
		return
	}
	req, err := anthropic.DecodeRequest(body)
	if err != nil {
		s.writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "could not decode request: "+err.Error())
		return
	}

	pr, apiErr := s.prepare(r, req)
	if apiErr != nil {
		s.writeAnthropicError(w, apiErr.status, anthErrorType(apiErr.status), apiErr.msg)
		return
	}
	r = withHedgePlan(r, pr) // D28: carry prefix hash + model for the hedged path
	s.serveMessagesWithLoop(r, w, pr)
}

// serveMessagesWithLoop drives the deref loop and writes the Anthropic response.
func (s *Server) serveMessagesWithLoop(r *http.Request, w http.ResponseWriter, pr *prepResult) {
	ctx := r.Context()
	req := pr.req
	searchFn := s.searchFuncFor(r, pr)
	stream := req.Stream
	flusher, _ := w.(http.Flusher)

	var enc *anthropic.StreamEncoder
	var events []canonical.Event // non-streaming accumulation
	headersWritten := false

	onFirst := func(result router.Result) {
		s.setFluxHeaders(r, w.Header(), pr, result)
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			enc = anthropic.NewStreamEncoder(w, func() { flushIf(flusher) })
		}
		headersWritten = true
	}

	forward := func(ev canonical.Event) {
		if stream {
			enc.Forward(ev)
			return
		}
		events = append(events, ev)
	}

	res, err := s.loop.Run(ctx, req, s.rtr, onFirst, forward, searchFn)
	if err != nil {
		if !headersWritten {
			// A 4xx client fault (e.g. a provider rejected the request) reaches the
			// client as that 4xx + the upstream reason, not a blanket 503 overloaded
			// (STEP-13: a 4xx is not a failover case). Message to the client only.
			if st, msg, ok := rejected(err); ok {
				s.writeAnthropicError(w, st, anthErrorType(st), msg)
				return
			}
			// All attempts were 429: return 429 rate_limit_error (+ Retry-After),
			// not a blanket 503 overloaded (STEP-17). Matches the OpenAI path.
			if d, ok := rateLimitedRetryAfter(err); ok {
				setRetryAfter(w, d)
				s.writeAnthropicError(w, http.StatusTooManyRequests, "rate_limit_error", "all providers rate limited")
				return
			}
			s.writeAnthropicError(w, http.StatusServiceUnavailable, "overloaded_error", "all providers failed: "+res.First.Attempts)
			return
		}
		// Mid-stream failure after the body started (D11: no failover).
		if stream && enc != nil {
			enc.Forward(canonical.Event{Type: canonical.EventError, Err: err})
		}
		return
	}

	if stream {
		for i := range res.ClientToolCalls {
			tc := res.ClientToolCalls[i]
			enc.Forward(canonical.Event{Type: canonical.EventToolCall, ToolCall: &tc})
		}
		enc.Finish()
		return
	}

	// Non-streaming: fold the client's final-hop tool calls in, then assemble.
	for i := range res.ClientToolCalls {
		tc := res.ClientToolCalls[i]
		events = append(events, canonical.Event{Type: canonical.EventToolCall, ToolCall: &tc})
	}
	writeJSON(w, http.StatusOK, anthropic.EncodeMessage(events))
}

// writeAnthropicError renders the Anthropic error envelope with an HTTP status.
func (s *Server) writeAnthropicError(w http.ResponseWriter, status int, errType, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(anthropic.EncodeErrorBody(errType, msg))
}

// anthErrorType maps an HTTP status to the Anthropic error.type (VERIFY V8
// errors): 400 invalid_request_error, 503/529 overloaded_error, else api_error.
func anthErrorType(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusServiceUnavailable:
		return "overloaded_error"
	default:
		return "api_error"
	}
}
