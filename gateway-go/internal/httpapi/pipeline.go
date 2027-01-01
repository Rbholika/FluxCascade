package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/deref"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/offload"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/toolsel"
)

// prepResult is the shared pipeline output both the OpenAI and Anthropic
// endpoints feed into the router/deref loop (§3.11: both reuse one pipeline).
type prepResult struct {
	req            *canonical.Request
	sid            string
	strategy       string
	prefixHash     string
	offloadedBytes int
	toolsSent      int

	// Per-component prepare() wall times, always measured (a handful of
	// time.Now calls, negligible) but echoed to the client only when the request
	// sets X-Flux-Debug-Timing: "1". They let loadgen attribute per_task's
	// steady-state overhead to a real component (INCIDENTS E28) instead of
	// inferring it. tStoreGet is the Redis GetTaskTools slice of tSel.
	tSel      time.Duration
	tStoreGet time.Duration
	tOffload  time.Duration
	tCompile  time.Duration
	tPrep     time.Duration
}

// apiError is a format-neutral error the caller renders in the client's format.
type apiError struct {
	status int
	code   string
	msg    string
}

// prepare runs the format-independent request pipeline: session/task identity →
// tool selection → offloading (+ flux_deref) → context compilation. It never
// writes to the client; on failure it returns an apiError for the caller to
// render (OpenAI or Anthropic error body).
func (s *Server) prepare(r *http.Request, req *canonical.Request) (*prepResult, *apiError) {
	sid := r.Header.Get(telemetry.HdrSessionID)
	if sid == "" {
		sid = "s_" + randHex(8)
	}
	req.SessionID = sid
	req.TaskID = r.Header.Get(telemetry.HdrTaskID)
	pr := &prepResult{req: req, sid: sid, toolsSent: len(req.Tools)}
	tPrep := time.Now() // whole-pipeline timer (E28 component breakdown)

	// Tool selection (STEP-09): the strategy picks the set for this caller's role.
	if s.sel != nil {
		mask, _ := RoleMaskFrom(r.Context())
		tSel := time.Now()
		sel, selErr := s.sel.Select(r.Context(), req, toolsel.Caller{Mask: mask}, r.Header.Get(telemetry.HdrStrategy))
		pr.tSel = time.Since(tSel)
		pr.tStoreGet = sel.StoreGet
		if selErr != nil {
			// Retrieval unreachable at task start (docs/03 §3.7). A Redis outage
			// is absorbed inside Select (degraded), not surfaced here.
			s.log.Warn("tool selection failed", "request_id", RequestIDFrom(r.Context()), "err", selErr.Error())
			return nil, &apiError{http.StatusServiceUnavailable, "retrieval_unavailable", "tool selection failed: " + selErr.Error()}
		}
		req.Tools = sel.Tools
		pr.strategy = sel.Strategy
	}

	// Pointer offloading (STEP-11), with the accepted ref-store-down degradation.
	if s.off != nil && s.off.Enabled() {
		tOff := time.Now()
		work := req.Clone()
		ores, oerr := s.off.Apply(r.Context(), work)
		pr.tOffload = time.Since(tOff)
		if oerr != nil {
			s.log.Warn("offload store unavailable; serving without offloading (degraded)",
				"request_id", RequestIDFrom(r.Context()), "err", oerr.Error())
			trace.SpanFromContext(r.Context()).SetAttributes(attribute.Bool("flux.degraded", true))
		} else {
			req = work
			pr.offloadedBytes = ores.BytesOffloaded
			req.Tools = append(req.Tools, offload.DerefTool())
		}
	}

	// Context compiler (STEP-10): stable cacheable prefix + fingerprint.
	if s.comp != nil {
		tComp := time.Now()
		compiled, info, cerr := s.comp.Compile(r.Context(), req)
		pr.tCompile = time.Since(tComp)
		if cerr != nil {
			s.log.Warn("compile failed", "request_id", RequestIDFrom(r.Context()), "err", cerr.Error())
			return nil, &apiError{http.StatusBadRequest, "unsupported_field", "could not compile request: " + cerr.Error()}
		}
		req = compiled
		pr.prefixHash = info.Short()
	}

	pr.req = req
	pr.toolsSent = len(req.Tools) // the set actually sent upstream (incl. flux tools)
	pr.tPrep = time.Since(tPrep)
	return pr, nil
}

// setFluxHeaders writes the X-Flux-* response headers from a hop's routing
// result. Called only after the first upstream event so X-Flux-Provider is
// truthful and D11 failover-before-first-byte holds.
func (s *Server) setFluxHeaders(r *http.Request, h http.Header, pr *prepResult, result router.Result) {
	h.Set(telemetry.HdrSessionID, pr.sid)
	h.Set(telemetry.HdrProvider, result.Provider)
	h.Set(telemetry.HdrFailover, strconv.Itoa(result.Failover))
	h.Set(telemetry.HdrAttempts, result.Attempts)
	if pr.strategy != "" {
		h.Set(telemetry.HdrStrategy, pr.strategy)
	}
	h.Set(telemetry.HdrToolsSent, strconv.Itoa(pr.toolsSent))
	if pr.prefixHash != "" {
		h.Set(telemetry.HdrPrefixHash, pr.prefixHash)
	}
	// D28: surface whether this route raced a hedge and who won, and refresh the
	// served-prefix warmth so the next identical prefix reads as warm. Recording
	// is fire-and-forget on a detached context so it never adds to TTFT, and is a
	// no-op unless hedging is enabled and we have a prefix + winner.
	if result.Hedged {
		h.Set(telemetry.HdrHedged, "1")
		h.Set(telemetry.HdrHedgeWinner, result.Provider)
	}
	if s.serveStore != nil && s.cfg != nil && s.cfg.HedgeEnabled && pr.prefixHash != "" && result.Provider != "" {
		prefix, winner, ttl := pr.prefixHash, result.Provider, s.cfg.HedgeWarmTTL
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.serveStore.RecordServe(ctx, prefix, winner, ttl)
		}()
	}
	if pr.offloadedBytes > 0 {
		h.Set(telemetry.HdrOffloadedBytes, strconv.Itoa(pr.offloadedBytes))
	}
	if tid := telemetry.TraceIDFromContext(r.Context()); tid != "" {
		h.Set(telemetry.HdrTraceID, tid)
	}
	// Per-component timings are echoed only when the server is configured for it
	// (FLUX_DEBUG_TIMING, default off) AND the request opts in — so the production
	// path never leaks internals (INCIDENTS E28; used by loadgen -timings).
	if s.cfg != nil && s.cfg.DebugTiming && r.Header.Get(telemetry.HdrDebugTiming) == "1" {
		h.Set(telemetry.HdrTSelMs, ms(pr.tSel))
		h.Set(telemetry.HdrTStoreGetMs, ms(pr.tStoreGet))
		h.Set(telemetry.HdrTOffloadMs, ms(pr.tOffload))
		h.Set(telemetry.HdrTCompileMs, ms(pr.tCompile))
		h.Set(telemetry.HdrTPrepMs, ms(pr.tPrep))
	}
}

// withHedgePlan returns r carrying the D28 hedge plan (compiled prefix hash +
// model) on its context, so the router's hedged path can look up prefix warmth
// and key its TTFT estimator. A no-op in effect when hedging is off (the router
// ignores the plan), so it is always attached.
func withHedgePlan(r *http.Request, pr *prepResult) *http.Request {
	ctx := router.WithHedgePlan(r.Context(), router.HedgePlan{
		PrefixHash: pr.prefixHash,
	})
	// D28 sweep: carry a per-request nonce so the chaos decorator can make a
	// common-random-numbers fault decision (same nonce across arms ⇒ the same
	// requests are slow, paired comparison). No-op when the header is absent.
	ctx = telemetry.WithRequestNonce(ctx, r.Header.Get(telemetry.HdrRequestNonce))
	return r.WithContext(ctx)
}

// ms renders a duration as milliseconds with microsecond precision, for the
// X-Flux-T-*-Ms debug headers.
func ms(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds()*1000.0, 'f', 3, 64)
}

// searchFuncFor builds the core_plus_search hook for the deref loop, or nil when
// search_tools is not live for this request's strategy.
func (s *Server) searchFuncFor(r *http.Request, pr *prepResult) deref.SearchFunc {
	if s.sel == nil || pr.strategy != "core_plus_search" {
		return nil
	}
	mask, _ := RoleMaskFrom(r.Context())
	offloadOn := s.off != nil && s.off.Enabled()
	return func(ctx context.Context, query string, k int) ([]canonical.Tool, error) {
		merged, err := s.sel.AppendSearchResults(ctx, pr.req.SessionID, pr.req.TaskID, query, toolsel.Caller{Mask: mask}, k)
		if err != nil {
			return nil, err
		}
		if offloadOn {
			merged = append(merged, offload.DerefTool())
		}
		return merged, nil
	}
}
