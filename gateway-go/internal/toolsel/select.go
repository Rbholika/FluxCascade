package toolsel

import (
	"context"
	"log/slog"
	"sort"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// Config holds the tool-selection knobs (FLUX_* in config.Config).
type Config struct {
	DefaultStrategy string // per_task by default (D1)
	AllowOverrides  bool   // honor X-Flux-Strategy only when true (bench only)
	K               int    // top-k to retrieve
	Mode            string // retrieval mode (hybrid)
}

// Selector resolves the strategy, runs it, then applies the shared policy:
// re-check every tool against the caller's role (defense in depth, T1) and sort
// by name so the same set always compiles to the same prefix bytes (STEP-10).
type Selector struct {
	cfg        Config
	cat        Catalog
	r          Retriever
	store      Store
	strategies map[string]Strategy
	log        *slog.Logger
}

// Strategies known to the gateway, for the override allow-list.
var validStrategies = map[string]bool{
	"full_catalog": true, "per_turn": true, "per_task": true, "core_plus_search": true,
}

// NewSelector wires the four strategies over the shared retriever/store/catalog.
func NewSelector(cfg Config, cat Catalog, r Retriever, store Store, log *slog.Logger) *Selector {
	return &Selector{
		cfg: cfg, cat: cat, r: r, store: store, log: log,
		strategies: map[string]Strategy{
			"full_catalog":     &fullCatalog{cat: cat},
			"per_turn":         &perTurn{r: r, k: cfg.K, mode: cfg.Mode},
			"per_task":         &perTask{r: r, store: store, k: cfg.K, mode: cfg.Mode, log: log},
			"core_plus_search": &corePlusSearch{cat: cat, store: store, log: log},
		},
	}
}

// Resolve picks the effective strategy name. The config default wins unless the
// bench override is both allowed (FLUX_ALLOW_OVERRIDES=1) and a known strategy.
func (s *Selector) Resolve(requested string) string {
	if requested != "" && s.cfg.AllowOverrides && validStrategies[requested] {
		return requested
	}
	if requested != "" && !s.cfg.AllowOverrides && s.log != nil {
		s.log.Debug("strategy override ignored (FLUX_ALLOW_OVERRIDES not set)", "requested", requested)
	}
	if validStrategies[s.cfg.DefaultStrategy] {
		return s.cfg.DefaultStrategy
	}
	return "per_task"
}

// Select resolves the strategy, runs it, and applies the policy. requested is
// the X-Flux-Strategy header (may be empty). A retriever error propagates (the
// caller maps it to 503); a Redis outage is absorbed as Degraded, not an error.
func (s *Selector) Select(ctx context.Context, req *canonical.Request, caller Caller, requested string) (Selection, error) {
	name := s.Resolve(requested)
	ctx, span := telemetry.Tracer().Start(ctx, "toolsel.select")
	defer span.End()
	span.SetAttributes(attribute.String("flux.strategy", name))

	sel, err := s.strategies[name].Tools(ctx, req, caller)
	if err != nil {
		span.SetAttributes(attribute.String("flux.outcome", "error"))
		return Selection{}, err
	}
	sel.Tools = s.policy(sel.Tools, caller.Mask)
	sel.Strategy = name
	span.SetAttributes(
		attribute.Int("flux.tools_sent", len(sel.Tools)),
		attribute.Bool("flux.degraded", sel.Degraded),
		attribute.Bool("flux.retrieved", sel.Retrieved),
	)
	return sel, nil
}

// policy is the single place tools are authorized and ordered. A tool is kept if
// it is a flux tool (search_tools/flux_deref, injected by us) or the catalog says
// the caller's role may see it. Anything else — including an unknown or injected
// name we can't prove the caller may see — is dropped. The result is sorted by
// name so equal sets produce equal prefix bytes.
func (s *Selector) policy(tools []canonical.Tool, mask uint64) []canonical.Tool {
	out := make([]canonical.Tool, 0, len(tools))
	seen := make(map[string]bool, len(tools))
	for _, t := range tools {
		if seen[t.Name] {
			continue // de-dup by name (a set, not a list)
		}
		if t.Source == "flux" || s.authorized(t.Name, mask) {
			seen[t.Name] = true
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Selector) authorized(name string, mask uint64) bool {
	m, ok := s.cat.MaskFor(name)
	return ok && m&mask != 0
}

// AppendSearchResults runs retrieval for a model's search_tools call and merges
// the found tools into the task's stored set (core_plus_search). It returns the
// new full task set. This is the store/append mechanism the step asks for;
// STEP-11's tool-call loop is what will invoke it when the model calls
// search_tools (the "clearly named hook").
func (s *Selector) AppendSearchResults(ctx context.Context, sessionID, taskID, query string, caller Caller, k int) ([]canonical.Tool, error) {
	if k <= 0 {
		k = s.cfg.K
	}
	res, err := s.r.Retrieve(ctx, Query{Text: query, Mask: caller.Mask, K: k, Mode: s.cfg.Mode})
	if err != nil {
		return nil, err
	}
	existing, _, err := s.store.GetTaskTools(ctx, sessionID, taskID)
	if err != nil {
		return nil, err
	}
	merged := s.policy(append(existing, res.Tools...), caller.Mask)
	if err := s.store.PutTaskTools(ctx, sessionID, taskID, merged); err != nil {
		return nil, err
	}
	return merged, nil
}
