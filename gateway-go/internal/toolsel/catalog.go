package toolsel

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync/atomic"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// Catalog answers two questions the strategies need and retrieval results can't:
// what role_mask guards a tool (for the in-gateway re-check and for intersecting
// the client's own tool list with the caller's role), and which tools form the
// core set (for core_plus_search). Defined where it is consumed.
type Catalog interface {
	// MaskFor returns the role_mask guarding a tool by name; ok is false if the
	// tool is not in the catalog (e.g. a flux tool, or an unknown/injected name).
	MaskFor(name string) (mask uint64, ok bool)
	// CoreTools returns the is_core tools visible to mask, sorted by name.
	CoreTools(mask uint64) []canonical.Tool
}

// catalogSnapshot is an immutable view, swapped atomically on refresh so reads
// never lock and a refresh failure leaves the previous snapshot in place.
type catalogSnapshot struct {
	masks    map[string]uint64
	core     []canonical.Tool // all core tools, sorted by name; filtered by mask on read
	coreMask map[string]uint64
}

// HTTPCatalog loads the catalog from retrieval-py's GET /v1/catalog and refreshes
// it on a timer (docs/03 §3.7: "fetch names + masks at startup and refresh on a
// timer"). We fetch from retrieval-py rather than query Postgres directly so the
// gateway carries no DB driver and all SQL stays in retrieval-py (repo layering).
type HTTPCatalog struct {
	baseURL string
	client  *http.Client
	log     *slog.Logger
	snap    atomic.Pointer[catalogSnapshot]
}

func NewHTTPCatalog(baseURL string, client *http.Client, log *slog.Logger) *HTTPCatalog {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	c := &HTTPCatalog{baseURL: baseURL, client: client, log: log}
	// Start empty so MaskFor/CoreTools are safe before the first refresh.
	c.snap.Store(&catalogSnapshot{masks: map[string]uint64{}, coreMask: map[string]uint64{}})
	return c
}

type catalogTool struct {
	Name        string          `json:"name"`
	RoleMask    uint64          `json:"role_mask"`
	IsCore      bool            `json:"is_core"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Refresh fetches the catalog and swaps the snapshot. On error the previous
// snapshot is kept (the gateway keeps working with slightly stale masks).
func (c *HTTPCatalog) Refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/catalog", nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("catalog: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("catalog: status %d", resp.StatusCode)
	}
	var out struct {
		Tools []catalogTool `json:"tools"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return fmt.Errorf("catalog: decode: %w", err)
	}
	masks := make(map[string]uint64, len(out.Tools))
	coreMask := map[string]uint64{}
	var core []canonical.Tool
	for _, t := range out.Tools {
		masks[t.Name] = t.RoleMask
		if t.IsCore {
			core = append(core, canonical.Tool{
				Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, Source: "mcp",
			})
			coreMask[t.Name] = t.RoleMask
		}
	}
	sort.Slice(core, func(i, j int) bool { return core[i].Name < core[j].Name })
	c.snap.Store(&catalogSnapshot{masks: masks, core: core, coreMask: coreMask})
	return nil
}

// StartRefresher refreshes on interval until ctx is cancelled.
func (c *HTTPCatalog) StartRefresher(ctx context.Context, interval time.Duration) {
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := c.Refresh(ctx); err != nil && c.log != nil {
					c.log.Warn("catalog refresh failed", "err", err.Error())
				}
			}
		}
	}()
}

func (c *HTTPCatalog) MaskFor(name string) (uint64, bool) {
	m, ok := c.snap.Load().masks[name]
	return m, ok
}

func (c *HTTPCatalog) CoreTools(mask uint64) []canonical.Tool {
	s := c.snap.Load()
	out := make([]canonical.Tool, 0, len(s.core))
	for _, t := range s.core {
		if s.coreMask[t.Name]&mask != 0 {
			out = append(out, t)
		}
	}
	return out
}
