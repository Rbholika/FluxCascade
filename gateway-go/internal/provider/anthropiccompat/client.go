// Package anthropiccompat is a Provider that speaks the Anthropic Messages
// format to any base URL: the mock upstream on :8082 now, and Ollama in STEP-14
// (Ollama can serve an Anthropic-compatible endpoint). Error mapping matches
// openaicompat so the router treats "fail over" (429/5xx/connection) apart from
// "client bug" (4xx). Headers per VERIFY V8 (anthropic-version, x-api-key).
package anthropiccompat

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/transpile/anthropic"
)

// anthropicVersion is the required API version header value (VERIFY V8).
const anthropicVersion = "2023-06-01"

// Client is an Anthropic-compatible provider.
type Client struct {
	name           string
	baseURL        string
	model          string
	apiKey         string
	maxTokensFloor int // Anthropic requires max_tokens; used when the request omits it
	hc             *http.Client
}

// New builds a client. hc may be nil (a default is used). maxTokensFloor <= 0
// falls back to 1024.
func New(name, baseURL, model, apiKey string, maxTokensFloor int, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{}
	}
	if maxTokensFloor <= 0 {
		maxTokensFloor = 1024
	}
	return &Client{name: name, baseURL: baseURL, model: model, apiKey: apiKey, maxTokensFloor: maxTokensFloor, hc: hc}
}

func (c *Client) Name() string               { return c.name }
func (c *Client) Wire() canonical.WireFormat { return canonical.WireAnthropic }

// Stream POSTs the request in Anthropic format and returns a canonical stream.
func (c *Client) Stream(ctx context.Context, req *canonical.Request) (provider.EventStream, error) {
	r := req.Clone()
	r.Stream = true
	body, err := anthropic.EncodeRequest(r, c.model, c.maxTokensFloor)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", anthropicVersion)
	if c.apiKey != "" {
		httpReq.Header.Set("x-api-key", c.apiKey)
	}

	resp, err := c.hc.Do(httpReq)
	if err != nil {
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
		_ = resp.Body.Close()
		return nil, fmt.Errorf("upstream rejected request with status %d", resp.StatusCode)
	}

	return anthropic.DecodeStream(resp.Body), nil
}

// parseRetryAfter reads a Retry-After header (delta-seconds or an HTTP date).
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
