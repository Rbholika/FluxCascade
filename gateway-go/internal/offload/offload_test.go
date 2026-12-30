package offload

import (
	"context"
	"strings"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// fakeStore records PutRef calls so tests can assert what was stored.
type fakeStore struct {
	puts map[string][]byte // id -> content
	ct   map[string]string // id -> ctype
}

func newFakeStore() *fakeStore {
	return &fakeStore{puts: map[string][]byte{}, ct: map[string]string{}}
}

func (f *fakeStore) PutRef(_ context.Context, _ /*session*/, id string, content []byte, ctype string) error {
	f.puts[id] = append([]byte(nil), content...)
	f.ct[id] = ctype
	return nil
}

func toolResultReq(contents ...string) *canonical.Request {
	req := &canonical.Request{SessionID: "s1"}
	for _, c := range contents {
		req.Messages = append(req.Messages, canonical.Message{
			Role:  canonical.RoleTool,
			Parts: []canonical.Part{{Type: canonical.PartToolResult, ToolResult: &canonical.ToolResult{CallID: "call_1", Content: c}}},
		})
	}
	return req
}

func TestApply_BelowThresholdUntouched(t *testing.T) {
	store := newFakeStore()
	o := New(store, 100, 0, 0)
	req := toolResultReq("small output")
	res, err := o.Apply(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.RefsCreated != 0 || res.BytesOffloaded != 0 {
		t.Fatalf("small result should not be offloaded: %+v", res)
	}
	if req.Messages[0].Parts[0].ToolResult.RefID != "" {
		t.Fatal("RefID set on a small result")
	}
	if len(store.puts) != 0 {
		t.Fatal("nothing should have been stored")
	}
}

func TestApply_AboveThresholdOffloaded(t *testing.T) {
	store := newFakeStore()
	o := New(store, 100, 0, 0)
	big := strings.Repeat("x", 500)
	req := toolResultReq(big)

	res, err := o.Apply(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.RefsCreated != 1 || res.BytesOffloaded != 500 {
		t.Fatalf("want 1 ref / 500 bytes, got %+v", res)
	}
	tr := req.Messages[0].Parts[0].ToolResult
	if tr.RefID == "" {
		t.Fatal("RefID not set")
	}
	if !strings.HasPrefix(tr.Content, "ref://"+tr.RefID) {
		t.Fatalf("projection should lead with the ref: %q", tr.Content)
	}
	if strings.Contains(tr.Content, big) {
		t.Fatal("projection still contains the full content")
	}
	if string(store.puts[tr.RefID]) != big {
		t.Fatal("stored content does not match original")
	}
}

func TestApply_IdempotentContentAddressing(t *testing.T) {
	store := newFakeStore()
	o := New(store, 100, 0, 0)
	big := strings.Repeat("y", 300)
	// Same content in two different turns → same ref, same projection bytes.
	req := toolResultReq(big, big)

	res, err := o.Apply(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	id0 := req.Messages[0].Parts[0].ToolResult.RefID
	id1 := req.Messages[1].Parts[0].ToolResult.RefID
	if id0 != id1 {
		t.Fatalf("identical content got different refs: %s vs %s", id0, id1)
	}
	if req.Messages[0].Parts[0].ToolResult.Content != req.Messages[1].Parts[0].ToolResult.Content {
		t.Fatal("identical content produced different projections (breaks prefix stability)")
	}
	// Both turns offloaded bytes are counted; one ref stored.
	if res.RefsCreated != 2 || res.BytesOffloaded != 600 {
		t.Fatalf("want 2 refs / 600 bytes, got %+v", res)
	}
	if len(store.puts) != 1 {
		t.Fatalf("content-addressing should dedupe storage to 1 key, got %d", len(store.puts))
	}

	// Re-applying to the now-projected request is a no-op (projections are small).
	res2, err := o.Apply(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res2.RefsCreated != 0 {
		t.Fatalf("second Apply should offload nothing, got %+v", res2)
	}
}

func TestApply_DisabledIsNoop(t *testing.T) {
	store := newFakeStore()
	o := New(store, 0, 0, 0) // threshold 0 disables
	if o.Enabled() {
		t.Fatal("threshold 0 should disable")
	}
	req := toolResultReq(strings.Repeat("z", 10_000))
	res, err := o.Apply(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.RefsCreated != 0 {
		t.Fatal("disabled offloader must not offload")
	}
}

func TestProject_JSONPreviewDescribesShape(t *testing.T) {
	content := []byte(`{"status":"ok","items":[1,2,3],"meta":{"a":1}}`)
	id, kind, proj := Project(content, 200, 12)
	if kind != KindJSON {
		t.Fatalf("want json, got %s", kind)
	}
	if id != RefID(content) {
		t.Fatal("id is not the content hash")
	}
	// Shape, not values: array length and types, keys sorted.
	if !strings.Contains(proj, "items: array[3]") || !strings.Contains(proj, "status: string") || !strings.Contains(proj, "meta: object") {
		t.Fatalf("preview missing shape info: %q", proj)
	}
}

func TestProject_TextPreviewTruncates(t *testing.T) {
	content := []byte(strings.Repeat("a", 50))
	_, kind, proj := Project(content, 10, 0)
	if kind != KindText {
		t.Fatalf("want text, got %s", kind)
	}
	if !strings.Contains(proj, "preview: "+strings.Repeat("a", 10)+"…") {
		t.Fatalf("text preview not truncated to 10: %q", proj)
	}
}

func TestProject_Deterministic(t *testing.T) {
	content := []byte(`{"b":2,"a":1,"c":[9,8,7]}`)
	_, _, p1 := Project(content, 200, 12)
	_, _, p2 := Project(content, 200, 12)
	if p1 != p2 {
		t.Fatal("projection is not deterministic")
	}
}
