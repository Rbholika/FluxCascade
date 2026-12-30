// Package toolsel chooses which tool schemas the gateway sends upstream (D1).
// It calls retrieval-py for ranked tools, caches a task's frozen set in Redis,
// and re-checks every tool against the caller's role before it leaves the
// gateway (defense in depth, T1 — the client's own tool list never went through
// the retrieval SQL's RBAC filter). See docs/03 §3.7.
package toolsel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// Query is one retrieval request to retrieval-py.
type Query struct {
	Text string
	Mask uint64
	K    int
	Mode string
}

// Timings mirrors retrieval-py's timings_ms (ms); zero when no retrieval ran.
type Timings struct {
	EmbedMS float64
	SQLMS   float64
	TotalMS float64
}

// Result is a retrieval outcome: the ranked tools plus the timing breakdown.
type Result struct {
	Tools   []canonical.Tool
	Timings Timings
}

// Retriever fetches ranked tools for a query (HTTP to retrieval-py). Defined
// here, where it is consumed, so tests can substitute a fake (CLAUDE.md).
type Retriever interface {
	Retrieve(ctx context.Context, q Query) (Result, error)
}

// HTTPRetriever calls retrieval-py's POST /v1/retrieve (docs/05 §5.2). The shared
// http.Client is wrapped by the caller with the OTel transport, so the call is a
// child span and carries the W3C traceparent header to the Python service.
type HTTPRetriever struct {
	baseURL string
	client  *http.Client
}

// NewHTTPRetriever builds a retriever. timeout bounds the whole call so a slow
// retrieval service can't stall the request path.
func NewHTTPRetriever(baseURL string, client *http.Client, timeout time.Duration) *HTTPRetriever {
	if client == nil {
		client = &http.Client{}
	}
	c := *client
	c.Timeout = timeout
	return &HTTPRetriever{baseURL: baseURL, client: &c}
}

// retrieveWire mirrors the retrieval-py request/response (docs/05 §5.2). Field
// names are the Python API's, confirmed live on Day 2; not an external provider,
// so no VERIFY entry applies.
type retrieveReq struct {
	Query string `json:"query"`
	Mask  uint64 `json:"role_mask"`
	K     int    `json:"k"`
	Mode  string `json:"mode"`
}

type retrievedTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type retrieveResp struct {
	Tools   []retrievedTool    `json:"tools"`
	Mode    string             `json:"mode"`
	Timings map[string]float64 `json:"timings_ms"`
}

func (h *HTTPRetriever) Retrieve(ctx context.Context, q Query) (Result, error) {
	body, err := json.Marshal(retrieveReq{Query: q.Text, Mask: q.Mask, K: q.K, Mode: q.Mode})
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/v1/retrieve", bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("retrieve: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return Result{}, fmt.Errorf("retrieve: status %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	var out retrieveResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Result{}, fmt.Errorf("retrieve: decode: %w", err)
	}
	tools := make([]canonical.Tool, 0, len(out.Tools))
	for _, t := range out.Tools {
		tools = append(tools, canonical.Tool{
			Name: t.Name, Description: t.Description, InputSchema: t.InputSchema,
			Source: "mcp", // retrieved tools come from the MCP catalog
		})
	}
	return Result{
		Tools: tools,
		Timings: Timings{
			EmbedMS: out.Timings["embed"], SQLMS: out.Timings["sql"], TotalMS: out.Timings["total"],
		},
	}, nil
}
