// Package openaicompat is a Provider that speaks the OpenAI chat format to any
// base URL. It is used for the mock upstream on :8081 now and for Groq in
// STEP-14 (Groq is OpenAI-compatible, docs/08 V1). HTTP 429 maps to a
// RateLimitError (with Retry-After) and 5xx/connection failures to ErrUpstream,
// so the router can tell "fail over" apart from "client bug" (a 4xx).
package openaicompat

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/openai"
)

// Client is an OpenAI-compatible provider.
type Client struct {
	name    string
	baseURL string // e.g. http://127.0.0.1:8081
	model   string // wire model name sent upstream
	apiKey  string // optional bearer (empty for the mock)
	hc      *http.Client
}

// New builds a client. hc may be nil (a default is used). The HTTP client has
// no overall timeout because responses stream; cancellation flows through ctx.
func New(name, baseURL, model, apiKey string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{name: name, baseURL: baseURL, model: model, apiKey: apiKey, hc: hc}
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

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/chat/completions", bytes.NewReader(body))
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
		_ = resp.Body.Close()
		return nil, fmt.Errorf("upstream rejected request with status %d", resp.StatusCode)
	}

	return openai.DecodeStream(resp.Body), nil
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
