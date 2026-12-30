package toolsel

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// --- fakes ------------------------------------------------------------------

type fakeRetriever struct {
	tools []canonical.Tool
	calls int
	err   error
}

func (f *fakeRetriever) Retrieve(_ context.Context, _ Query) (Result, error) {
	f.calls++
	if f.err != nil {
		return Result{}, f.err
	}
	return Result{Tools: f.tools, Timings: Timings{TotalMS: 1}}, nil
}

// fakeStore is an in-memory task cache; set fail to simulate Redis being down.
type fakeStore struct {
	m    map[string][]canonical.Tool
	fail bool
}

func newFakeStore() *fakeStore { return &fakeStore{m: map[string][]canonical.Tool{}} }

func (s *fakeStore) GetTaskTools(_ context.Context, session, task string) ([]canonical.Tool, bool, error) {
	if s.fail {
		return nil, false, errors.New("redis down")
	}
	t, ok := s.m[session+":"+task]
	return t, ok, nil
}

func (s *fakeStore) PutTaskTools(_ context.Context, session, task string, tools []canonical.Tool) error {
	if s.fail {
		return errors.New("redis down")
	}
	s.m[session+":"+task] = tools
	return nil
}

// fakeCatalog answers MaskFor from a name→mask map and returns a fixed core set.
type fakeCatalog struct {
	masks map[string]uint64
	core  []canonical.Tool
}

func (c *fakeCatalog) MaskFor(name string) (uint64, bool) { m, ok := c.masks[name]; return m, ok }
func (c *fakeCatalog) CoreTools(mask uint64) []canonical.Tool {
	var out []canonical.Tool
	for _, t := range c.core {
		if c.masks[t.Name]&mask != 0 {
			out = append(out, t)
		}
	}
	return out
}

func tool(name string) canonical.Tool {
	return canonical.Tool{Name: name, InputSchema: json.RawMessage(`{}`), Source: "mcp"}
}

func names(ts []canonical.Tool) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Name
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func userReq(session, task, text string) *canonical.Request {
	return &canonical.Request{
		SessionID: session, TaskID: task,
		Messages: []canonical.Message{{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: text}}}},
	}
}

// --- tests ------------------------------------------------------------------

// per_turn retrieves on every turn.
func TestPerTurnRetrievesEachTurn(t *testing.T) {
	r := &fakeRetriever{tools: []canonical.Tool{tool("a"), tool("b")}}
	s := &perTurn{r: r, k: 8, mode: "hybrid"}
	for i := 1; i <= 3; i++ {
		sel, err := s.Tools(context.Background(), userReq("s1", "", "q"), Caller{Mask: 1})
		if err != nil {
			t.Fatalf("turn %d: %v", i, err)
		}
		if !sel.Retrieved {
			t.Fatalf("turn %d: expected Retrieved=true", i)
		}
	}
	if r.calls != 3 {
		t.Fatalf("per_turn should retrieve every turn; got %d calls", r.calls)
	}
}

// per_task retrieves once at task start, then reuses the frozen set.
func TestPerTaskReusesFrozenSet(t *testing.T) {
	r := &fakeRetriever{tools: []canonical.Tool{tool("a"), tool("b")}}
	s := &perTask{r: r, store: newFakeStore(), k: 8, mode: "hybrid"}
	req := userReq("s1", "t1", "q")

	first, err := s.Tools(context.Background(), req, Caller{Mask: 1})
	if err != nil || !first.Retrieved {
		t.Fatalf("turn 1 want retrieved; got sel=%+v err=%v", first, err)
	}
	second, err := s.Tools(context.Background(), req, Caller{Mask: 1})
	if err != nil {
		t.Fatal(err)
	}
	if second.Retrieved {
		t.Fatal("turn 2 should reuse the cached set, not retrieve")
	}
	if r.calls != 1 {
		t.Fatalf("per_task should retrieve exactly once per task; got %d", r.calls)
	}
}

// Redis down → per_task degrades to per_turn (retrieves, flags degraded).
func TestPerTaskDegradesWhenStoreDown(t *testing.T) {
	r := &fakeRetriever{tools: []canonical.Tool{tool("a")}}
	s := &perTask{r: r, store: &fakeStore{m: map[string][]canonical.Tool{}, fail: true}, k: 8, mode: "hybrid"}
	sel, err := s.Tools(context.Background(), userReq("s1", "t1", "q"), Caller{Mask: 1})
	if err != nil {
		t.Fatalf("degraded path must not error: %v", err)
	}
	if !sel.Degraded || !sel.Retrieved {
		t.Fatalf("want degraded+retrieved; got %+v", sel)
	}
}

// A retriever error at task start propagates (caller maps it to 503).
func TestPerTaskRetrieverErrorPropagates(t *testing.T) {
	s := &perTask{r: &fakeRetriever{err: errors.New("retrieval 503")}, store: newFakeStore(), k: 8, mode: "hybrid"}
	if _, err := s.Tools(context.Background(), userReq("s1", "t1", "q"), Caller{Mask: 1}); err == nil {
		t.Fatal("want error when retrieval fails at task start")
	}
}

// full_catalog keeps only the client's tools the caller's role may see, sorted.
func TestFullCatalogIntersectsClientToolsWithRole(t *testing.T) {
	cat := &fakeCatalog{masks: map[string]uint64{"dev_tool": 0b1, "admin_tool": 0b10}}
	sel := NewSelector(Config{DefaultStrategy: "full_catalog", K: 8, Mode: "hybrid"}, cat, &fakeRetriever{}, newFakeStore(), nil)
	req := &canonical.Request{Tools: []canonical.Tool{tool("admin_tool"), tool("dev_tool")}}

	out, err := sel.Select(context.Background(), req, Caller{Mask: 0b1}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(out.Tools); !eq(got, []string{"dev_tool"}) {
		t.Fatalf("developer should see only dev_tool; got %v", got)
	}
}

// The policy re-check drops an unauthorized (injected) tool but keeps flux tools,
// and sorts the result by name.
func TestPolicyDropsUnauthorizedKeepsFluxAndSorts(t *testing.T) {
	cat := &fakeCatalog{masks: map[string]uint64{"ok_tool": 0b1, "secret_tool": 0b10}}
	// per_turn retriever returns an authorized tool, an unauthorized one, and we
	// also inject a flux tool to prove flux is always kept.
	r := &fakeRetriever{tools: []canonical.Tool{tool("secret_tool"), tool("ok_tool"), searchToolsTool()}}
	sel := NewSelector(Config{DefaultStrategy: "per_turn", K: 8, Mode: "hybrid"}, cat, r, newFakeStore(), nil)

	out, err := sel.Select(context.Background(), userReq("s1", "", "q"), Caller{Mask: 0b1}, "")
	if err != nil {
		t.Fatal(err)
	}
	// secret_tool dropped (mask 0b10 vs caller 0b1); ok_tool + search_tools kept, sorted.
	if got := names(out.Tools); !eq(got, []string{"ok_tool", "search_tools"}) {
		t.Fatalf("want [ok_tool search_tools] sorted; got %v", got)
	}
}

// core_plus_search returns the authorized core set plus the search_tools meta-tool.
func TestCorePlusSearchSet(t *testing.T) {
	cat := &fakeCatalog{
		masks: map[string]uint64{"core_a": 0b1, "core_b": 0b1},
		core:  []canonical.Tool{tool("core_a"), tool("core_b")},
	}
	sel := NewSelector(Config{DefaultStrategy: "core_plus_search", K: 8, Mode: "hybrid"}, cat, &fakeRetriever{}, newFakeStore(), nil)
	out, err := sel.Select(context.Background(), userReq("s1", "t1", "q"), Caller{Mask: 0b1}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(out.Tools); !eq(got, []string{"core_a", "core_b", "search_tools"}) {
		t.Fatalf("want core set + search_tools; got %v", got)
	}
}

// The X-Flux-Strategy override is honored only when overrides are allowed.
func TestOverrideGuard(t *testing.T) {
	cat := &fakeCatalog{masks: map[string]uint64{}}
	mk := func(allow bool) *Selector {
		return NewSelector(Config{DefaultStrategy: "per_task", AllowOverrides: allow, K: 8, Mode: "hybrid"}, cat, &fakeRetriever{}, newFakeStore(), nil)
	}
	if got := mk(false).Resolve("per_turn"); got != "per_task" {
		t.Fatalf("override must be ignored when not allowed; got %q", got)
	}
	if got := mk(true).Resolve("per_turn"); got != "per_turn" {
		t.Fatalf("override must apply when allowed; got %q", got)
	}
	if got := mk(true).Resolve("bogus"); got != "per_task" {
		t.Fatalf("unknown strategy falls back to default; got %q", got)
	}
}

// AppendSearchResults merges retrieved tools into the stored task set.
func TestAppendSearchResults(t *testing.T) {
	cat := &fakeCatalog{masks: map[string]uint64{"core_a": 0b1, "found_x": 0b1}}
	store := newFakeStore()
	store.m["s1:t1"] = []canonical.Tool{tool("core_a"), searchToolsTool()}
	r := &fakeRetriever{tools: []canonical.Tool{tool("found_x")}}
	sel := NewSelector(Config{DefaultStrategy: "core_plus_search", K: 8, Mode: "hybrid"}, cat, r, store, nil)

	merged, err := sel.AppendSearchResults(context.Background(), "s1", "t1", "need x", Caller{Mask: 0b1}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(merged); !eq(got, []string{"core_a", "found_x", "search_tools"}) {
		t.Fatalf("appended set wrong; got %v", got)
	}
	if got := names(store.m["s1:t1"]); !eq(got, []string{"core_a", "found_x", "search_tools"}) {
		t.Fatalf("store not updated; got %v", got)
	}
}
