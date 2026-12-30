package toolsel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The HTTP retriever sends the documented body and parses tools + timings.
func TestHTTPRetrieverParsesResponse(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/retrieve" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		_, _ = w.Write([]byte(`{"tools":[{"name":"github__list_issues","description":"d","input_schema":{"type":"object"}}],"mode":"hybrid","timings_ms":{"embed":2.5,"sql":4.0,"total":7.0}}`))
	}))
	defer srv.Close()

	r := NewHTTPRetriever(srv.URL, srv.Client(), 5*time.Second)
	res, err := r.Retrieve(context.Background(), Query{Text: "list issues", Mask: 1, K: 8, Mode: "hybrid"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != 1 || res.Tools[0].Name != "github__list_issues" {
		t.Fatalf("unexpected tools: %+v", res.Tools)
	}
	if res.Tools[0].Source != "mcp" {
		t.Fatalf("retrieved tool source = %q, want mcp", res.Tools[0].Source)
	}
	if res.Timings.TotalMS != 7.0 || res.Timings.SQLMS != 4.0 {
		t.Fatalf("timings not parsed: %+v", res.Timings)
	}
	if gotBody["role_mask"].(float64) != 1 || gotBody["mode"].(string) != "hybrid" {
		t.Fatalf("request body wrong: %v", gotBody)
	}
}

// A non-200 from retrieval-py becomes an error (caller maps it to 503).
func TestHTTPRetrieverNon200IsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"detail":"role_mask must be non-zero"}`))
	}))
	defer srv.Close()
	r := NewHTTPRetriever(srv.URL, srv.Client(), 5*time.Second)
	if _, err := r.Retrieve(context.Background(), Query{Text: "q", Mask: 0, K: 8, Mode: "hybrid"}); err == nil {
		t.Fatal("want error on non-200")
	}
}
