package config

import (
	"testing"
	"time"
)

func TestParseAPIKeys(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    []APIKey
		wantErr bool
	}{
		{name: "empty", in: "", want: nil},
		{name: "single", in: "devkey:1", want: []APIKey{{"devkey", 1}}},
		{name: "multiple", in: "devkey:1,adminkey:6", want: []APIKey{{"devkey", 1}, {"adminkey", 6}}},
		{name: "spaces trimmed", in: " devkey:1 , adminkey:6 ", want: []APIKey{{"devkey", 1}, {"adminkey", 6}}},
		{name: "key may contain colon", in: "ns:key:4", want: []APIKey{{"ns:key", 4}}},
		{name: "max legal mask (bit 62)", in: "k:9223372036854775807", want: []APIKey{{"k", maxRoleMask}}},
		{name: "bit 63 rejected", in: "k:9223372036854775808", wantErr: true},
		{name: "mask overflows uint64", in: "k:18446744073709551616", wantErr: true},
		{name: "no colon", in: "devkey", wantErr: true},
		{name: "empty mask", in: "devkey:", wantErr: true},
		{name: "non-numeric mask", in: "devkey:abc", wantErr: true},
		{name: "leading colon means empty key", in: ":4", wantErr: true},
		{name: "duplicate key", in: "k:1,k:2", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseAPIKeys(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseAPIKeys(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d keys, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("key[%d] = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestParseAPIKeysErrorHidesSecret(t *testing.T) {
	// A malformed entry's error must never echo the key material (T4).
	_, err := parseAPIKeys("supersecretkey:notanumber")
	if err == nil {
		t.Fatal("expected error")
	}
	if got := err.Error(); contains(got, "supersecretkey") {
		t.Fatalf("error leaked key material: %q", got)
	}
}

func TestLoadDefaultsAndOverrides(t *testing.T) {
	t.Setenv("FLUX_API_KEYS", "devkey:1")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.ListenAddr != "127.0.0.1:8080" {
		t.Errorf("ListenAddr = %q, want 127.0.0.1:8080", c.ListenAddr)
	}
	if c.MaxBodyBytes != 1<<20 {
		t.Errorf("MaxBodyBytes = %d, want %d", c.MaxBodyBytes, 1<<20)
	}
	if c.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 10s", c.ShutdownTimeout)
	}

	t.Setenv("FLUX_LISTEN_ADDR", ":9999")
	t.Setenv("FLUX_MAX_BODY_BYTES", "2048")
	t.Setenv("FLUX_SHUTDOWN_TIMEOUT_MS", "500")
	t.Setenv("FLUX_DEBUG", "true")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.ListenAddr != ":9999" || c.MaxBodyBytes != 2048 || c.ShutdownTimeout != 500*time.Millisecond || !c.Debug {
		t.Errorf("overrides not applied: %+v", c)
	}
}

func TestLoadHedgeDefaultsAndOverrides(t *testing.T) {
	t.Setenv("FLUX_API_KEYS", "devkey:1")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.HedgeEnabled {
		t.Errorf("HedgeEnabled = true by default, want false")
	}
	if c.HedgeBudget != 0.05 {
		t.Errorf("HedgeBudget = %v, want 0.05 default", c.HedgeBudget)
	}
	if c.HedgeWarmTTL != 5*time.Minute {
		t.Errorf("HedgeWarmTTL = %v, want 5m default", c.HedgeWarmTTL)
	}

	t.Setenv("FLUX_HEDGE_ENABLED", "true")
	t.Setenv("FLUX_HEDGE_BUDGET", "0.1")
	t.Setenv("FLUX_HEDGE_MIN_SAMPLES", "50")
	t.Setenv("FLUX_HEDGE_STATIC_DELAY_MS", "25")
	t.Setenv("FLUX_HEDGE_WARM_TTL_MS", "60000")
	t.Setenv("FLUX_HEDGE_SKIP_WARM", "true")
	t.Setenv("FLUX_HEDGE_DELAY_RULE", "gap")
	t.Setenv("FLUX_HEDGE_GAP_RATIO", "2.5")
	t.Setenv("FLUX_HEDGE_GAP_MIN_SAMPLES", "40")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !c.HedgeEnabled || c.HedgeBudget != 0.1 || c.HedgeMinSamples != 50 ||
		c.HedgeStaticDelay != 25*time.Millisecond || c.HedgeWarmTTL != time.Minute || !c.HedgeSkipWarm {
		t.Errorf("hedge overrides not applied: %+v", c)
	}
	if c.HedgeDelayRule != "gap" || c.HedgeGapRatio != 2.5 || c.HedgeGapMinSamp != 40 {
		t.Errorf("gap-rule overrides not applied: rule=%q ratio=%v min=%d", c.HedgeDelayRule, c.HedgeGapRatio, c.HedgeGapMinSamp)
	}
}

func TestLoadChaosTraceReplay(t *testing.T) {
	// trace_replay parses into the profile, and the file path comes from a separate
	// env var (so a Windows path never collides with the comma/'='-split list).
	t.Setenv("FLUX_API_KEYS", "devkey:1")
	t.Setenv("FLUX_CHAOS", "primary:trace_replay=true")

	// Asking for replay without a trace file is a fatal misconfiguration.
	if _, err := Load(); err == nil {
		t.Fatal("trace_replay=true with no FLUX_CHAOS_TRACE_FILE should error")
	}

	t.Setenv("FLUX_CHAOS_TRACE_FILE", "traces/real.jsonl")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !c.Chaos["primary"].TraceReplay {
		t.Errorf("primary.TraceReplay = false, want true")
	}
	if c.ChaosTraceFile != "traces/real.jsonl" {
		t.Errorf("ChaosTraceFile = %q, want traces/real.jsonl", c.ChaosTraceFile)
	}
}

func TestLoadRejectsBadDelayRule(t *testing.T) {
	t.Setenv("FLUX_API_KEYS", "devkey:1")
	t.Setenv("FLUX_HEDGE_DELAY_RULE", "bogus")
	if _, err := Load(); err == nil {
		t.Errorf("FLUX_HEDGE_DELAY_RULE=bogus: expected error")
	}
}

func TestLoadRejectsBadHedgeBudget(t *testing.T) {
	t.Setenv("FLUX_API_KEYS", "devkey:1")
	for _, bad := range []string{"-0.1", "1.5", "abc"} {
		t.Setenv("FLUX_HEDGE_BUDGET", bad)
		if _, err := Load(); err == nil {
			t.Errorf("FLUX_HEDGE_BUDGET=%q: expected error", bad)
		}
	}
}

func TestLoadRejectsBadNumbers(t *testing.T) {
	for _, bad := range []string{"0", "-1", "abc"} {
		t.Setenv("FLUX_MAX_BODY_BYTES", bad)
		if _, err := Load(); err == nil {
			t.Errorf("FLUX_MAX_BODY_BYTES=%q: expected error", bad)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestParseProvidersKeyAndPath(t *testing.T) {
	ps, err := parseProviders("name=groq,wire=openai,url=https://api.groq.com/openai,model=llama-3.3-70b-versatile,key=GROQ_API_KEY;name=gemini,wire=openai,url=https://x/v1beta/openai,path=/chat/completions,key=GEMINI_API_KEY")
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 {
		t.Fatalf("want 2 providers, got %d", len(ps))
	}
	if ps[0].KeyEnv != "GROQ_API_KEY" || ps[0].Path != "" {
		t.Fatalf("groq spec wrong: %+v", ps[0])
	}
	if ps[1].Path != "/chat/completions" || ps[1].KeyEnv != "GEMINI_API_KEY" {
		t.Fatalf("gemini spec wrong: %+v", ps[1])
	}
}

func TestParseChaos(t *testing.T) {
	m, err := parseChaos("groq:p429=1,retry_after_s=2,window=3;ollama:p_midstream_cut=0.5,extra_ttft_ms=100")
	if err != nil {
		t.Fatal(err)
	}
	if m["groq"].P429 != 1 || m["groq"].RetryAfterS != 2 || m["groq"].Window != 3 {
		t.Fatalf("groq chaos wrong: %+v", m["groq"])
	}
	if m["ollama"].PMidstreamCut != 0.5 || m["ollama"].ExtraTTFTMs != 100 {
		t.Fatalf("ollama chaos wrong: %+v", m["ollama"])
	}
}

func TestParseChaosRejectsBadProbability(t *testing.T) {
	if _, err := parseChaos("groq:p429=2"); err == nil {
		t.Fatal("p429=2 should be rejected (out of [0,1])")
	}
	if _, err := parseChaos("groq:unknown=1"); err == nil {
		t.Fatal("unknown field should be rejected")
	}
}

func TestParseChaosEmpty(t *testing.T) {
	m, err := parseChaos("")
	if err != nil || m != nil {
		t.Fatalf("empty chaos should be nil map, got %v %v", m, err)
	}
}
