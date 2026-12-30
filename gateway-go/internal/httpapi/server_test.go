package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
)

// testServer builds a Server with the given keys plus a protected echo route
// that writes back the caller's role mask, so auth outcomes are observable.
func testServer(t *testing.T, keys []config.APIKey, maxBody int64) *Server {
	t.Helper()
	cfg := &config.Config{ListenAddr: ":0", APIKeys: keys, MaxBodyBytes: maxBody}
	s := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil, nil)
	s.mux.HandleFunc("GET /v1/echo", func(w http.ResponseWriter, r *http.Request) {
		mask, ok := RoleMaskFrom(r.Context())
		if !ok {
			t.Error("protected handler reached without a role mask in context")
		}
		fmt.Fprintf(w, "%d", mask)
	})
	s.mux.HandleFunc("GET /v1/boom", func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})
	return s
}

func TestHealthz(t *testing.T) {
	s := testServer(t, nil, 1<<20)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("body = %v, want status ok", body)
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Error("X-Request-Id not set on response")
	}
}

func TestReadyzNoChecks(t *testing.T) {
	s := testServer(t, nil, 1<<20)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestAuth(t *testing.T) {
	keys := []config.APIKey{{Key: "devkey", Mask: 1}, {Key: "adminkey", Mask: 4}}
	s := testServer(t, keys, 1<<20)

	tests := []struct {
		name       string
		header     map[string]string
		wantStatus int
		wantBody   string // echoed mask when 200
	}{
		{name: "valid bearer", header: map[string]string{"Authorization": "Bearer devkey"}, wantStatus: 200, wantBody: "1"},
		{name: "valid x-api-key", header: map[string]string{"X-Api-Key": "adminkey"}, wantStatus: 200, wantBody: "4"},
		{name: "bearer case-insensitive scheme", header: map[string]string{"Authorization": "bearer adminkey"}, wantStatus: 200, wantBody: "4"},
		{name: "wrong key", header: map[string]string{"Authorization": "Bearer nope"}, wantStatus: 401},
		{name: "missing key", header: nil, wantStatus: 401},
		{
			name:       "spoofed role header ignored",
			header:     map[string]string{"Authorization": "Bearer devkey", "X-Flux-Role": "999", "X-Role-Mask": "999"},
			wantStatus: 200,
			wantBody:   "1", // mask from the key, not the spoofed header
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v1/echo", nil)
			for k, v := range tt.header {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusUnauthorized {
				if fc := fluxCodeOf(t, rec.Body.Bytes()); fc != "unauthorized" {
					t.Errorf("flux_code = %q, want unauthorized", fc)
				}
				return
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Errorf("echoed mask = %q, want %q", rec.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestBodyLimit(t *testing.T) {
	s := testServer(t, []config.APIKey{{Key: "devkey", Mask: 1}}, 16)
	// Body limit runs before auth, so a too-large body is rejected with 413
	// even without a key.
	req := httptest.NewRequest(http.MethodPost, "/v1/echo", strings.NewReader(strings.Repeat("x", 64)))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if fc := fluxCodeOf(t, rec.Body.Bytes()); fc != "body_too_large" {
		t.Errorf("flux_code = %q, want body_too_large", fc)
	}
}

func TestPanicRecovery(t *testing.T) {
	s := testServer(t, []config.APIKey{{Key: "devkey", Mask: 1}}, 1<<20)
	req := httptest.NewRequest(http.MethodGet, "/v1/boom", nil)
	req.Header.Set("Authorization", "Bearer devkey")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if fc := fluxCodeOf(t, rec.Body.Bytes()); fc != "internal_error" {
		t.Errorf("flux_code = %q, want internal_error", fc)
	}
}

func fluxCodeOf(t *testing.T, b []byte) string {
	t.Helper()
	var env errorEnvelope
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatalf("decode error body: %v (%s)", err, b)
	}
	return env.Error.FluxCode
}
