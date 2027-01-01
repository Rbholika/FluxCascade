// Package mock implements deterministic mock upstreams in the OpenAI and
// Anthropic wire formats (docs/05 §5.3). Determinism (same seed + request →
// same bytes) makes the whole benchmark free and replayable: a failing run can
// be reproduced exactly (D7, D8). Chaos knobs (429, mid-stream cut, TTFT delay)
// are seeded so faults are reproducible too.
package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Profile is the per-request behavior of a mock. It can come from env defaults
// and be overridden per request via the X-Mock-Profile header (JSON).
type Profile struct {
	TTFTms        int     `json:"ttft_ms"`         // delay before the first token
	InterTokenMs  int     `json:"inter_token_ms"`  // delay between tokens
	Tokens        int     `json:"tokens"`          // how many tokens to emit
	P429          float64 `json:"p429"`            // probability of a 429 (seeded)
	RetryAfterS   int     `json:"retry_after_s"`   // Retry-After on a 429
	PMidstreamCut float64 `json:"p_midstream_cut"` // probability of cutting mid-stream
	Seed          int64   `json:"seed"`            // RNG seed for reproducibility
	Script        string  `json:"script"`          // path to a scripted turn (STEP-15)
	// ScriptDir enables multi-turn scripted mode (STEP-15): a directory of task
	// files whose "mock_script.steps" the mock replays, keyed by a
	// "[fluxbench:<id>]" marker in the forwarded request. Set from
	// FLUX_MOCK_SCRIPT_DIR; not overridable per request. See script.go.
	ScriptDir string `json:"-"`
	// CaptureDir, when set (FLUX_MOCK_CAPTURE_DIR), makes the mock write the raw
	// request body the gateway forwarded to <dir>/<wire>-last.json, so a test can
	// assert what actually reached the upstream (max_tokens, nonce position). Test
	// aid only; never set in a benchmark run.
	CaptureDir string `json:"-"`
	// ToolCall, when set, makes the mock emit this tool call instead of text on
	// any turn whose request does NOT yet contain a tool result — so a scripted
	// conversation emits (e.g.) flux_deref once, then plain text after the
	// gateway feeds the resolved result back (STEP-11 deref-loop exercise).
	ToolCall *ScriptedToolCall `json:"tool_call"`
	// RequireSignature (FLUX_MOCK_REQUIRE_SIGNATURE) makes the mock behave like
	// Gemini 3 in multi-turn function calling (STEP-17): every tool call it emits
	// carries an opaque `extra_content` thought-signature, and a follow-up request
	// whose assistant tool_call does NOT echo that signature is rejected with a 400.
	// This is how the whole chain (agent -> gateway -> upstream) is proven to carry
	// the signature through. Server mode only; not overridable per request.
	RequireSignature bool `json:"-"`
}

// MockThoughtSignature is the opaque `extra_content` the mock attaches to every
// tool call it emits when RequireSignature is set. Shape mirrors what Gemini's
// OpenAI-compat surface returns; the gateway and agent treat it as opaque bytes.
const MockThoughtSignature = `{"google":{"thought_signature":"mock-sig-EqQB"}}`

// sig returns the signature to attach to an emitted tool call, or nil when the
// mock is not in RequireSignature mode (so other scenarios see no extra field).
func (p Profile) sig() json.RawMessage {
	if p.RequireSignature {
		return json.RawMessage(MockThoughtSignature)
	}
	return nil
}

// ScriptedToolCall is a tool call the mock emits. Arguments is a JSON string,
// matching the OpenAI tool-call wire shape.
type ScriptedToolCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// DefaultProfile is a calm mock: a few tokens, no delay, no chaos.
func DefaultProfile() Profile {
	return Profile{Tokens: 8, RetryAfterS: 1, Seed: 1}
}

// FromRequest overlays an X-Mock-Profile header (if present) onto base. Unset
// JSON fields keep base's values (json.Unmarshal only writes present keys).
func FromRequest(base Profile, r *http.Request) (Profile, error) {
	p := base
	if h := r.Header.Get("X-Mock-Profile"); h != "" {
		if err := json.Unmarshal([]byte(h), &p); err != nil {
			return base, fmt.Errorf("bad X-Mock-Profile header: %w", err)
		}
	}
	return p, nil
}

// rng returns a fresh RNG seeded from the profile, so every request with the
// same seed draws the same sequence.
func (p Profile) rng() *rand.Rand { return rand.New(rand.NewSource(p.Seed)) }

// decide draws a seeded coin. prob<=0 and prob>=1 don't consume a draw, keeping
// the "no chaos" path's token sequence independent of the chaos knobs.
func decide(prob float64, rng *rand.Rand) bool {
	switch {
	case prob <= 0:
		return false
	case prob >= 1:
		return true
	default:
		return rng.Float64() < prob
	}
}

// mockWords is a tiny deterministic vocabulary for generated tokens.
var mockWords = []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india", "juliet"}

// token returns the i-th generated token (trailing space so concatenation reads
// like words). The content is drawn from the seeded RNG.
func token(rng *rand.Rand) string { return mockWords[rng.Intn(len(mockWords))] + " " }

// mockInputTokens is len(body)/4 rounded up — a stand-in, NOT a real tokenizer
// (labeled "mock tokens" wherever it surfaces; D8 keeps mock/real separate).
func mockInputTokens(body []byte) int { return (len(body) + 3) / 4 }

// textTokens estimates completion tokens for a scripted answer (chars/4, min 1),
// same convention as mockInputTokens; "mock tokens", not a real tokenizer.
func textTokens(s string) int {
	if n := (len(s) + 3) / 4; n > 0 {
		return n
	}
	return 1
}

// capture writes the forwarded request body for a wire, if CaptureDir is set.
// Best-effort: a write error must never affect the mock's response.
func (p Profile) capture(wire string, body []byte) {
	if p.CaptureDir == "" {
		return
	}
	if err := os.MkdirAll(p.CaptureDir, 0o755); err == nil {
		_ = os.WriteFile(filepath.Join(p.CaptureDir, wire+"-last.json"), body, 0o644) //nolint:gosec // test aid
	}
}

func msDur(ms int) time.Duration { return time.Duration(ms) * time.Millisecond }

// sleepCtx waits d, or returns false immediately if ctx is cancelled first. A
// zero/negative d still reports cancellation so loops stop promptly on a client
// disconnect (this is how we prove no goroutine leaks).
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return false
		default:
			return true
		}
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

const (
	mockID    = "chatcmpl-mock"
	mockModel = "mock"
)
