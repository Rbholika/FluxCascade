package toolsel

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// Caller is the authenticated principal: only the role mask, which comes solely
// from server config keyed by API key (D25) — never from a client header.
type Caller struct {
	Mask uint64
}

// Selection is a strategy's output plus the facts the HTTP layer needs for
// headers, the /v1/tasks response, and observability.
type Selection struct {
	Tools     []canonical.Tool
	Strategy  string
	Degraded  bool    // a dependency (Redis) was down and we fell back (span flux.degraded)
	Retrieved bool    // a retrieval call actually ran this request (per_task reuse = false)
	Timings   Timings // retrieval timings, zero when Retrieved is false
	// StoreGet is the wall time of the Redis GetTaskTools lookup on the reuse
	// path (per_task / core_plus_search). Zero when no store get ran (full_catalog,
	// per_turn). Used to attribute per_task's steady-state overhead (INCIDENTS E28).
	StoreGet time.Duration
}

// Store is the task tool-set cache this package needs (satisfied by
// session.RedisStore). Defined where consumed.
type Store interface {
	GetTaskTools(ctx context.Context, sessionID, taskID string) ([]canonical.Tool, bool, error)
	PutTaskTools(ctx context.Context, sessionID, taskID string, tools []canonical.Tool) error
}

// Strategy decides a request's tool set (LLD §3.3). The Selector applies the
// shared policy afterwards (role re-check + stable sort), so strategies only
// pick tools.
type Strategy interface {
	Name() string
	Tools(ctx context.Context, req *canonical.Request, caller Caller) (Selection, error)
}

// latestUserText returns the text of the most recent user message, which is what
// per_turn/per_task retrieve on. Empty if there is no user message.
func latestUserText(req *canonical.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == canonical.RoleUser {
			return req.Messages[i].Text()
		}
	}
	return ""
}

func retrieveFor(ctx context.Context, r Retriever, req *canonical.Request, caller Caller, k int, mode string) (Result, error) {
	return r.Retrieve(ctx, Query{Text: latestUserText(req), Mask: caller.Mask, K: k, Mode: mode})
}

// searchToolsTool is the core_plus_search meta-tool (docs/05 §5.4). It is a flux
// tool (Source "flux"), so the role re-check always keeps it.
func searchToolsTool() canonical.Tool {
	return canonical.Tool{
		Name:        "search_tools",
		Description: "Search the tool catalog for tools relevant to a query and add them to this task's tool set. Call it when you need a capability that is not already in your tools.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"k":{"type":"integer"}},"required":["query"]}`),
		Source:      "flux",
	}
}

// --- full_catalog (baseline): the client's tools ∩ the caller's role ---------
// No retrieval. The client's tool list is the candidate universe (docs/05 §5.1);
// we keep only those the caller's role may see. This list never went through the
// retrieval SQL's RBAC filter, which is exactly why the re-check matters here.
type fullCatalog struct{ cat Catalog }

func (s *fullCatalog) Name() string { return "full_catalog" }

func (s *fullCatalog) Tools(_ context.Context, req *canonical.Request, _ Caller) (Selection, error) {
	// The Selector's policy does the actual role filtering; here we just pass the
	// client's tools through. (Keeping the filter in one place avoids two
	// subtly-different RBAC checks.)
	return Selection{Tools: append([]canonical.Tool(nil), req.Tools...)}, nil
}

// --- per_turn: retrieve on the latest user message every turn ----------------
type perTurn struct {
	r    Retriever
	k    int
	mode string
}

func (s *perTurn) Name() string { return "per_turn" }

func (s *perTurn) Tools(ctx context.Context, req *canonical.Request, caller Caller) (Selection, error) {
	res, err := retrieveFor(ctx, s.r, req, caller, s.k, s.mode)
	if err != nil {
		return Selection{}, err
	}
	return Selection{Tools: res.Tools, Retrieved: true, Timings: res.Timings}, nil
}

// --- per_task: retrieve once at task start, reuse the frozen set -------------
type perTask struct {
	r     Retriever
	store Store
	k     int
	mode  string
	log   *slog.Logger
}

func (s *perTask) Name() string { return "per_task" }

func (s *perTask) Tools(ctx context.Context, req *canonical.Request, caller Caller) (Selection, error) {
	// No task boundary on this request: nothing to freeze or reuse, so retrieve
	// fresh (behaves like per_turn for this request).
	if req.TaskID == "" {
		res, err := retrieveFor(ctx, s.r, req, caller, s.k, s.mode)
		if err != nil {
			return Selection{}, err
		}
		return Selection{Tools: res.Tools, Retrieved: true, Timings: res.Timings}, nil
	}

	tGet := time.Now()
	tools, ok, err := s.store.GetTaskTools(ctx, req.SessionID, req.TaskID)
	storeGet := time.Since(tGet)
	if err != nil {
		// Redis down → degrade to per_turn for this request (docs/03 §3.7).
		s.warn("task cache get failed; degrading to per_turn", err)
		res, rerr := retrieveFor(ctx, s.r, req, caller, s.k, s.mode)
		if rerr != nil {
			return Selection{}, rerr
		}
		return Selection{Tools: res.Tools, Degraded: true, Retrieved: true, Timings: res.Timings, StoreGet: storeGet}, nil
	}
	if ok {
		return Selection{Tools: tools, Retrieved: false, StoreGet: storeGet}, nil // the whole point: reuse, no retrieval
	}

	// Task start: retrieve and freeze.
	res, err := retrieveFor(ctx, s.r, req, caller, s.k, s.mode)
	if err != nil {
		return Selection{}, err
	}
	if perr := s.store.PutTaskTools(ctx, req.SessionID, req.TaskID, res.Tools); perr != nil {
		s.warn("task cache put failed; serving uncached", perr)
		return Selection{Tools: res.Tools, Degraded: true, Retrieved: true, Timings: res.Timings, StoreGet: storeGet}, nil
	}
	return Selection{Tools: res.Tools, Retrieved: true, Timings: res.Timings, StoreGet: storeGet}, nil
}

func (s *perTask) warn(msg string, err error) {
	if s.log != nil {
		s.log.Warn(msg, "err", err.Error())
	}
}

// --- core_plus_search: stable core set + the search_tools meta-tool ----------
// The task set starts as core + search_tools and grows when the model calls
// search_tools (Selector.AppendSearchResults, wired into the loop in STEP-11).
type corePlusSearch struct {
	cat   Catalog
	store Store
	log   *slog.Logger
}

func (s *corePlusSearch) Name() string { return "core_plus_search" }

func (s *corePlusSearch) base(mask uint64) []canonical.Tool {
	return append(s.cat.CoreTools(mask), searchToolsTool())
}

func (s *corePlusSearch) Tools(ctx context.Context, req *canonical.Request, caller Caller) (Selection, error) {
	if req.TaskID == "" {
		return Selection{Tools: s.base(caller.Mask)}, nil
	}
	tools, ok, err := s.store.GetTaskTools(ctx, req.SessionID, req.TaskID)
	if err != nil {
		// Redis down → serve the base set, just don't persist appends (degraded).
		if s.log != nil {
			s.log.Warn("task cache get failed; serving core set uncached", "err", err.Error())
		}
		return Selection{Tools: s.base(caller.Mask), Degraded: true}, nil
	}
	if ok {
		return Selection{Tools: tools, Retrieved: false}, nil // includes any appended discoveries
	}
	base := s.base(caller.Mask)
	if perr := s.store.PutTaskTools(ctx, req.SessionID, req.TaskID, base); perr != nil {
		if s.log != nil {
			s.log.Warn("task cache put failed; serving core set uncached", "err", perr.Error())
		}
		return Selection{Tools: base, Degraded: true}, nil
	}
	return Selection{Tools: base}, nil
}
