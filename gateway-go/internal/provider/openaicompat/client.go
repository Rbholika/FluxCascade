// Package openaicompat is a Provider that speaks the OpenAI chat format to any
// base URL. It is used for the mock upstream on :8081 now and for Groq in
// STEP-14 (Groq is OpenAI-compatible, docs/08 V1). HTTP 429 maps to a
// RateLimitError (with Retry-After) and 5xx/connection failures to ErrUpstream,
// so the router can tell "fail over" apart from "client bug" (a 4xx).
package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/openai"
)

// defaultCompletionsPath is appended to baseURL. Groq uses the default with
// baseURL https://api.groq.com/openai (→ /openai/v1/chat/completions, V1).
const defaultCompletionsPath = "/v1/chat/completions"

// Client is an OpenAI-compatible provider.
type Client struct {
	name    string
	baseURL string // e.g. http://127.0.0.1:8081
	model   string // wire model name sent upstream
	apiKey  string // optional bearer (empty for the mock)
	path    string // completions path appended to baseURL
	hc      *http.Client
}

// New builds a client using the default completions path. hc may be nil (a
// default is used). The HTTP client has no overall timeout because responses
// stream; cancellation flows through ctx.
func New(name, baseURL, model, apiKey string, hc *http.Client) *Client {
	return NewWithPath(name, baseURL, model, apiKey, defaultCompletionsPath, hc)
}

// NewWithPath builds a client with an explicit completions path. Gemini's
// OpenAI-compatible endpoint lives at <base>/chat/completions with base
// https://generativelanguage.googleapis.com/v1beta/openai (V2), not at
// <base>/v1/chat/completions, so it needs this.
func NewWithPath(name, baseURL, model, apiKey, path string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{}
	}
	if path == "" {
		path = defaultCompletionsPath
	}
	return &Client{name: name, baseURL: baseURL, model: model, apiKey: apiKey, path: path, hc: hc}
}

func (c *Client) Name() string               { return c.name }
func (c *Client) Wire() canonical.WireFormat { return canonical.WireOpenAI }

// Stream POSTs the request in OpenAI format and returns a canonical stream.
func (c *Client) Stream(ctx context.Context, req *canonical.Request) (provider.EventStream, error) {
	// Force streaming without mutating the caller's request.
	r := req.Clone()
	r.Stream = true
	body, err := openai.EncodeRequest(r, c.model)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+c.path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if c.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.hc.Do(httpReq)
	if err != nil {
		// Connection failure (or ctx cancelled) is an upstream failure.
		return nil, fmt.Errorf("%w: %v", provider.ErrUpstream, err)
	}

	// Record Groq's rate-limit headers on the current span (V1). Names are the
	// documented ones; absent headers (e.g. from the mock or Gemini) are skipped.
	recordRateLimitHeaders(ctx, resp.Header)

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		ra := parseRetryAfter(resp.Header.Get("Retry-After"))
		_ = resp.Body.Close()
		return nil, provider.NewRateLimited(ra)
	case resp.StatusCode >= 500:
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: status %d", provider.ErrUpstream, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		// A 4xx is the request's fault, not the provider's: not a failover case.
		// Carry the upstream status + its error message so the gateway can return
		// the real 4xx (and the provider's reason, e.g. a missing-field message)
		// to the client instead of a blanket 503. We read a bounded slice of the
		// body and never log it (gateway-go CLAUDE.md: no bodies in logs).
		msg := readUpstreamError(resp.Body)
		_ = resp.Body.Close()
		return nil, provider.NewRejected(resp.StatusCode, msg)
	}

	return openai.DecodeStream(resp.Body), nil
}

// maxErrorBody bounds how much of a non-200 body we read for the error message, so
// a large/hostile error page can't blow up memory. OpenAI-format errors are tiny.
const maxErrorBody = 8 << 10 // 8 KiB

// readUpstreamError extracts a short human message from a non-200 body. It expects
// the OpenAI/Gemini error shape {"error":{"message":"..."}} and falls back to the
// trimmed raw text. Returns "" if the body is empty/unreadable.
func readUpstreamError(body io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(body, maxErrorBody))
	if len(b) == 0 {
		return ""
	}
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &env); err == nil && env.Error.Message != "" {
		return env.Error.Message
	}
	return strings.TrimSpace(string(b))
}

// recordRateLimitHeaders copies Groq's rate-limit headers onto the active span
// as flux.ratelimit.* attributes. Header names are verbatim from V1
// (https://console.groq.com/docs/rate-limits): retry-after is only present on a
// 429; the x-ratelimit-* headers are always present on a Groq response. Other
// OpenAI-compatible upstreams omit them, and we simply skip what's absent.
func recordRateLimitHeaders(ctx context.Context, h http.Header) {
	span := trace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}
	for hdr, attr := range map[string]string{
		"retry-after":                    "flux.ratelimit.retry_after",
		"x-ratelimit-limit-requests":     "flux.ratelimit.limit_requests",
		"x-ratelimit-limit-tokens":       "flux.ratelimit.limit_tokens",
		"x-ratelimit-remaining-requests": "flux.ratelimit.remaining_requests",
		"x-ratelimit-remaining-tokens":   "flux.ratelimit.remaining_tokens",
		"x-ratelimit-reset-requests":     "flux.ratelimit.reset_requests",
		"x-ratelimit-reset-tokens":       "flux.ratelimit.reset_tokens",
	} {
		if v := h.Get(hdr); v != "" {
			span.SetAttributes(attribute.String(attr, v))
		}
	}
}

// parseRetryAfter reads a Retry-After header: either delta-seconds or an HTTP
// date (RFC 7231). Returns 0 if absent or unparseable.
func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
