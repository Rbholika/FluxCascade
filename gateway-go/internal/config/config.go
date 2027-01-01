// Package config loads and validates the gateway's configuration from FLUX_*
// environment variables exactly once at startup. Defaults live in code; invalid
// config fails fast with a clear message, so a misconfigured gateway refuses to
// start rather than serving wrong behavior (no global state but this, per
// CLAUDE.md conventions).
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// APIKey maps one secret API key to its server-side role mask. The mask is a
// bitmask of up to 64 roles (D13), so uint64 holds it. The role is NEVER taken
// from a client header (D25); it is fixed here, keyed by the API key.
type APIKey struct {
	Key  string
	Mask uint64
}

// ProviderSpec is one upstream the router can use. Wire is "openai" (also Groq)
// or "anthropic" (also Ollama); URL is the base URL; Model is the wire model
// name sent upstream.
type ProviderSpec struct {
	Name   string
	Wire   string
	URL    string
	Model  string
	KeyEnv string // name of the env var holding this provider's API key (empty for keyless, e.g. the mock or local Ollama)
	Path   string // optional completions path override (openai wire only); Gemini needs /chat/completions (V2)
}

// ChaosProfile is a fault-injection profile applied to one provider (STEP-14,
// D11 chaos). All probabilities are in [0,1]. Window>0 limits injection to the
// first Window calls (a fault "storm" window); 0 means always eligible.
type ChaosProfile struct {
	P429          float64
	RetryAfterS   int
	ExtraTTFTMs   int
	PMidstreamCut float64
	Window        int
	PTTFTTail     float64 // fraction of calls that get the synthetic TTFT tail (D28 sweep)
	TailTTFTMs    int     // extra TTFT added on a tail call
	JitterTTFTMs  int     // uniform random base-TTFT jitter in [0, JitterTTFTMs) (D28 sweep)
	CacheAware    bool    // tail fires only on a cache-miss (cold prefix) (D28 sweep)
	TraceReplay   bool    // draw TTFT from a recorded trace (FLUX_CHAOS_TRACE_FILE) instead of the synthetic model (Part C, D28.1)
}

// Config is the fully-validated gateway configuration.
type Config struct {
	ListenAddr      string
	APIKeys         []APIKey
	Providers       []ProviderSpec
	MaxBodyBytes    int64
	ShutdownTimeout time.Duration
	Debug           bool
	// DebugTiming (FLUX_DEBUG_TIMING) gates the per-component X-Flux-T-*-Ms
	// response headers: the gateway honours a request's X-Flux-Debug-Timing: 1
	// only when this is set. Default off, so production never echoes internals
	// (INCIDENTS E28; used by loadgen -timings against a gateway started with it).
	DebugTiming bool

	// Tool selection + working set (STEP-09).
	RedisAddr       string        // FLUX_REDIS_ADDR
	RetrievalURL    string        // FLUX_RETRIEVAL_URL (retrieval-py base URL)
	RetrieveTimeout time.Duration // FLUX_RETRIEVE_TIMEOUT_MS: bound on a /v1/retrieve call
	TaskTTL         time.Duration // FLUX_TASK_TTL: how long a frozen task set lives in Redis
	CatalogRefresh  time.Duration // FLUX_CATALOG_REFRESH: how often to reload the catalog
	DefaultStrategy string        // FLUX_DEFAULT_STRATEGY (per_task, D1)
	AllowOverrides  bool          // FLUX_ALLOW_OVERRIDES: honor X-Flux-Strategy / X-Flux-Chaos
	RetrieveK       int           // FLUX_RETRIEVE_K: top-k tools per selection
	RetrieveMode    string        // FLUX_RETRIEVE_MODE (hybrid)

	// Pointer offloading + deref (STEP-11).
	OffloadThreshold    int           // FLUX_OFFLOAD_THRESHOLD_BYTES: tool results larger than this are offloaded (<=0 disables)
	OffloadPreviewChars int           // FLUX_OFFLOAD_PREVIEW_CHARS
	OffloadPreviewKeys  int           // FLUX_OFFLOAD_PREVIEW_KEYS
	RefTTL              time.Duration // FLUX_REF_TTL: how long a ref lives in Redis
	DerefMaxHops        int           // FLUX_DEREF_MAX_HOPS (D12, default 2)

	// Router + circuit breaker (STEP-13).
	TTFTSLA         time.Duration // FLUX_TTFT_SLA_MS: first-event deadline per upstream; 0 disables
	BreakerFailures int           // FLUX_BREAKER_FAILURES: consecutive failures that trip a breaker
	BreakerCooldown time.Duration // FLUX_BREAKER_COOLDOWN_MS: how long a tripped breaker stays open

	// Chaos (STEP-14). Keyed by provider name. Nil/empty means no fault injection.
	Chaos          map[string]ChaosProfile // FLUX_CHAOS
	ChaosSeed      int64                   // FLUX_CHAOS_SEED (deterministic fault injection)
	ChaosTraceFile string                  // FLUX_CHAOS_TRACE_FILE: recorded TTFT trace replayed by any profile with trace_replay=true (Part C)

	// Hedged requests (D28). All off by default; HedgeEnabled gates the whole
	// feature. Mock-only in v1 (quota); real-provider hedging waits for a later ADR.
	HedgeEnabled     bool          // FLUX_HEDGE_ENABLED
	HedgeBudget      float64       // FLUX_HEDGE_BUDGET: max fraction of routes hedged (rolling); default 0.05
	HedgeMinSamples  int           // FLUX_HEDGE_MIN_SAMPLES: TTFT samples per key before percentile delay
	HedgeStaticDelay time.Duration // FLUX_HEDGE_STATIC_DELAY_MS: operator fallback before min samples; 0 => off until samples
	HedgeWarmTTL     time.Duration // FLUX_HEDGE_WARM_TTL_MS: how long a served prefix counts as warm (stand-in for per-provider cache TTL)
	HedgeSkipWarm    bool          // FLUX_HEDGE_SKIP_WARM: warm prefix suppresses hedging entirely (the skip-when-warm sweep arm)
	HedgeDelayRule   string        // FLUX_HEDGE_DELAY_RULE: "percentile" (default) | "gap" (D28.1 gap-aware delay)
	HedgeGapRatio    float64       // FLUX_HEDGE_GAP_RATIO: bimodal mode-boundary ratio; <=1 => default (3.0)
	HedgeGapMinSamp  int           // FLUX_HEDGE_GAP_MIN_SAMPLES: samples before the gap rule engages; <1 => default (50)
}

// validStrategies / validModes gate the two config enums so a typo fails fast at
// startup rather than silently selecting the default per request.
var validStrategies = map[string]bool{
	"full_catalog": true, "per_turn": true, "per_task": true, "core_plus_search": true,
}
var validModes = map[string]bool{
	"hybrid": true, "bm25": true, "fts_and": true, "fts_or": true, "vector": true,
}

const (
	defaultRedisAddr       = "127.0.0.1:6379"
	defaultRetrievalURL    = "http://127.0.0.1:8090"
	defaultRetrieveTimeout = 5 * time.Second
	defaultTaskTTL         = 30 * time.Minute
	defaultCatalogRefresh  = 5 * time.Minute
	defaultStrategy        = "per_task"
	defaultRetrieveK       = 8
	defaultRetrieveMode    = "hybrid"

	defaultOffloadThreshold    = 4096 // bytes; a tool result over this is offloaded
	defaultOffloadPreviewChars = 200
	defaultOffloadPreviewKeys  = 12
	defaultRefTTL              = 30 * time.Minute
	defaultDerefMaxHops        = 2 // D12

	defaultTTFTSLA         = 10 * time.Second // generous: real LLM TTFT is seconds
	defaultBreakerFailures = 5
	defaultBreakerCooldown = 10 * time.Second
	defaultHedgeBudget     = 0.05            // hedge at most 5% of routes (D28 extra-request cap)
	defaultHedgeWarmTTL    = 5 * time.Minute // served-prefix warmth window (stand-in for provider cache TTL)
)

// Defaults in code (CLAUDE.md convention).
const (
	// Loopback by default to match the 127.0.0.1 compose bindings: no LAN
	// exposure of a dev gateway, and no Windows firewall prompt. Override with
	// FLUX_LISTEN_ADDR=:8080 to listen on all interfaces.
	defaultListenAddr      = "127.0.0.1:8080"
	defaultMaxBodyBytes    = 1 << 20 // 1 MiB; raise via FLUX_MAX_BODY_BYTES for big histories
	defaultShutdownTimeout = 10 * time.Second
)

// maxRoleMask is the largest legal role mask. Go stores the mask in a uint64,
// but Postgres `bigint` is signed, so bit 63 would round-trip as a negative
// value (D13). We restrict masks to bits 0..62 to keep the two representations
// identical.
const maxRoleMask uint64 = (1 << 63) - 1

// Load reads FLUX_* env vars into a Config and validates it.
func Load() (*Config, error) {
	c := &Config{
		ListenAddr:      getenv("FLUX_LISTEN_ADDR", defaultListenAddr),
		MaxBodyBytes:    defaultMaxBodyBytes,
		ShutdownTimeout: defaultShutdownTimeout,
		Debug:           parseBool(os.Getenv("FLUX_DEBUG")),
		DebugTiming:     parseBool(os.Getenv("FLUX_DEBUG_TIMING")),

		RedisAddr:       getenv("FLUX_REDIS_ADDR", defaultRedisAddr),
		RetrievalURL:    getenv("FLUX_RETRIEVAL_URL", defaultRetrievalURL),
		RetrieveTimeout: defaultRetrieveTimeout,
		TaskTTL:         defaultTaskTTL,
		CatalogRefresh:  defaultCatalogRefresh,
		DefaultStrategy: getenv("FLUX_DEFAULT_STRATEGY", defaultStrategy),
		AllowOverrides:  parseBool(os.Getenv("FLUX_ALLOW_OVERRIDES")),
		RetrieveK:       defaultRetrieveK,
		RetrieveMode:    getenv("FLUX_RETRIEVE_MODE", defaultRetrieveMode),

		OffloadThreshold:    defaultOffloadThreshold,
		OffloadPreviewChars: defaultOffloadPreviewChars,
		OffloadPreviewKeys:  defaultOffloadPreviewKeys,
		RefTTL:              defaultRefTTL,
		DerefMaxHops:        defaultDerefMaxHops,
		TTFTSLA:             defaultTTFTSLA,
		BreakerFailures:     defaultBreakerFailures,
		BreakerCooldown:     defaultBreakerCooldown,

		HedgeEnabled:   parseBool(os.Getenv("FLUX_HEDGE_ENABLED")),
		HedgeBudget:    defaultHedgeBudget,
		HedgeWarmTTL:   defaultHedgeWarmTTL,
		HedgeSkipWarm:  parseBool(os.Getenv("FLUX_HEDGE_SKIP_WARM")),
		HedgeDelayRule: os.Getenv("FLUX_HEDGE_DELAY_RULE"),
	}

	// Millisecond-valued durations (FLUX_*_MS): parse an int, treat as ms.
	for _, d := range []struct {
		env string
		dst *time.Duration
	}{
		{"FLUX_TTFT_SLA_MS", &c.TTFTSLA},
		{"FLUX_BREAKER_COOLDOWN_MS", &c.BreakerCooldown},
		{"FLUX_HEDGE_STATIC_DELAY_MS", &c.HedgeStaticDelay},
		{"FLUX_HEDGE_WARM_TTL_MS", &c.HedgeWarmTTL},
	} {
		if v := os.Getenv(d.env); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%s: want a non-negative integer (ms), got %q", d.env, v)
			}
			*d.dst = time.Duration(n) * time.Millisecond
		}
	}
	if v := os.Getenv("FLUX_BREAKER_FAILURES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("FLUX_BREAKER_FAILURES: want a positive integer, got %q", v)
		}
		c.BreakerFailures = n
	}
	if v := os.Getenv("FLUX_HEDGE_BUDGET"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1 {
			return nil, fmt.Errorf("FLUX_HEDGE_BUDGET: want a fraction in [0,1], got %q", v)
		}
		c.HedgeBudget = f
	}
	if v := os.Getenv("FLUX_HEDGE_MIN_SAMPLES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("FLUX_HEDGE_MIN_SAMPLES: want a non-negative integer, got %q", v)
		}
		c.HedgeMinSamples = n
	}
	if c.HedgeDelayRule != "" && c.HedgeDelayRule != "percentile" && c.HedgeDelayRule != "gap" {
		return nil, fmt.Errorf("FLUX_HEDGE_DELAY_RULE: want \"percentile\" or \"gap\", got %q", c.HedgeDelayRule)
	}
	if v := os.Getenv("FLUX_HEDGE_GAP_RATIO"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return nil, fmt.Errorf("FLUX_HEDGE_GAP_RATIO: want a positive float, got %q", v)
		}
		c.HedgeGapRatio = f
	}
	if v := os.Getenv("FLUX_HEDGE_GAP_MIN_SAMPLES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("FLUX_HEDGE_GAP_MIN_SAMPLES: want a non-negative integer, got %q", v)
		}
		c.HedgeGapMinSamp = n
	}

	chaos, err := parseChaos(os.Getenv("FLUX_CHAOS"))
	if err != nil {
		return nil, fmt.Errorf("FLUX_CHAOS: %w", err)
	}
	c.Chaos = chaos
	if v := os.Getenv("FLUX_CHAOS_SEED"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("FLUX_CHAOS_SEED: want an integer, got %q", v)
		}
		c.ChaosSeed = n
	}
	c.ChaosTraceFile = os.Getenv("FLUX_CHAOS_TRACE_FILE")
	// A profile asking for trace replay needs a trace file to replay.
	if c.ChaosTraceFile == "" {
		for name, p := range c.Chaos {
			if p.TraceReplay {
				return nil, fmt.Errorf("FLUX_CHAOS %s.trace_replay=true but FLUX_CHAOS_TRACE_FILE is unset", name)
			}
		}
	}

	for _, d := range []struct {
		env  string
		dst  *int
		zero bool // allow zero (disables)
	}{
		{"FLUX_OFFLOAD_THRESHOLD_BYTES", &c.OffloadThreshold, true},
		{"FLUX_OFFLOAD_PREVIEW_CHARS", &c.OffloadPreviewChars, false},
		{"FLUX_OFFLOAD_PREVIEW_KEYS", &c.OffloadPreviewKeys, false},
		{"FLUX_DEREF_MAX_HOPS", &c.DerefMaxHops, true},
	} {
		if v := os.Getenv(d.env); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || (n == 0 && !d.zero) {
				return nil, fmt.Errorf("%s: want a non-negative integer, got %q", d.env, v)
			}
			*d.dst = n
		}
	}

	for _, d := range []struct {
		env string
		dst *time.Duration
	}{
		{"FLUX_RETRIEVE_TIMEOUT_MS", &c.RetrieveTimeout},
	} {
		if v := os.Getenv(d.env); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("%s: want a positive integer (ms), got %q", d.env, v)
			}
			*d.dst = time.Duration(n) * time.Millisecond
		}
	}
	for _, d := range []struct {
		env string
		dst *time.Duration
	}{
		{"FLUX_TASK_TTL", &c.TaskTTL},
		{"FLUX_CATALOG_REFRESH", &c.CatalogRefresh},
		{"FLUX_REF_TTL", &c.RefTTL},
	} {
		if v := os.Getenv(d.env); v != "" {
			dur, err := time.ParseDuration(v)
			if err != nil || dur <= 0 {
				return nil, fmt.Errorf("%s: want a positive Go duration (e.g. 30m), got %q", d.env, v)
			}
			*d.dst = dur
		}
	}
	if v := os.Getenv("FLUX_RETRIEVE_K"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("FLUX_RETRIEVE_K: want a positive integer, got %q", v)
		}
		c.RetrieveK = n
	}

	keys, err := parseAPIKeys(os.Getenv("FLUX_API_KEYS"))
	if err != nil {
		// err is written to NOT contain key material (see parseAPIKeys).
		return nil, fmt.Errorf("FLUX_API_KEYS: %w", err)
	}
	c.APIKeys = keys

	if v := os.Getenv("FLUX_MAX_BODY_BYTES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("FLUX_MAX_BODY_BYTES: want a positive integer, got %q", v)
		}
		c.MaxBodyBytes = n
	}

	providers, err := parseProviders(os.Getenv("FLUX_PROVIDERS"))
	if err != nil {
		return nil, fmt.Errorf("FLUX_PROVIDERS: %w", err)
	}
	c.Providers = providers

	if v := os.Getenv("FLUX_SHUTDOWN_TIMEOUT_MS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("FLUX_SHUTDOWN_TIMEOUT_MS: want a non-negative integer, got %q", v)
		}
		c.ShutdownTimeout = time.Duration(n) * time.Millisecond
	}

	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) validate() error {
	if strings.TrimSpace(c.ListenAddr) == "" {
		return fmt.Errorf("FLUX_LISTEN_ADDR: must not be empty")
	}
	if c.MaxBodyBytes <= 0 {
		return fmt.Errorf("FLUX_MAX_BODY_BYTES: must be positive")
	}
	if !validStrategies[c.DefaultStrategy] {
		return fmt.Errorf("FLUX_DEFAULT_STRATEGY: must be one of full_catalog|per_turn|per_task|core_plus_search, got %q", c.DefaultStrategy)
	}
	if !validModes[c.RetrieveMode] {
		return fmt.Errorf("FLUX_RETRIEVE_MODE: must be one of hybrid|bm25|fts_and|fts_or|vector, got %q", c.RetrieveMode)
	}
	return nil
}

// parseAPIKeys parses "key1:mask,key2:mask". Masks are decimal. A key may itself
// contain ':' (we split on the LAST colon), but not ','. An empty value yields
// no keys, in which case the gateway rejects every authenticated request (401).
// Errors reference the entry by position only — never the key text — so a bad
// config can be logged without leaking secrets (T4).
func parseAPIKeys(s string) ([]APIKey, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	var out []APIKey
	seen := make(map[string]bool)
	for n, pair := range strings.Split(s, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		i := strings.LastIndex(pair, ":")
		if i <= 0 || i == len(pair)-1 {
			return nil, fmt.Errorf("entry %d is not in key:mask form", n+1)
		}
		key, maskStr := pair[:i], pair[i+1:]
		mask, err := strconv.ParseUint(maskStr, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("entry %d: mask must be an integer in 0..2^63-1", n+1)
		}
		if mask > maxRoleMask {
			// bit 63 set: would be negative as a Postgres signed bigint (D13).
			return nil, fmt.Errorf("entry %d: mask uses bit 63; only bits 0..62 are allowed", n+1)
		}
		if seen[key] {
			return nil, fmt.Errorf("entry %d: duplicate API key", n+1)
		}
		seen[key] = true
		out = append(out, APIKey{Key: key, Mask: mask})
	}
	return out, nil
}

// parseProviders parses FLUX_PROVIDERS: providers separated by ';', each a set
// of key=value pairs separated by ','. Keys: name, wire, url, model, key
// (the name of the env var holding the API key, never the key itself). Example:
//
//	name=groq,wire=openai,url=https://api.groq.com/openai,model=llama-3.3-70b-versatile,key=GROQ_API_KEY;name=ollama,wire=anthropic,url=http://localhost:11434,model=llama3.2:3b
//
// Empty input yields the default single mock-openai provider so a fresh clone
// works with `make run-mock` + `make run-gw`.
func parseProviders(s string) ([]ProviderSpec, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return []ProviderSpec{{Name: "mock-openai", Wire: "openai", URL: "http://127.0.0.1:8081", Model: "mock"}}, nil
	}
	var out []ProviderSpec
	for n, entry := range strings.Split(s, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		var p ProviderSpec
		for _, kv := range strings.Split(entry, ",") {
			kv = strings.TrimSpace(kv)
			if kv == "" {
				continue
			}
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return nil, fmt.Errorf("provider %d: %q is not key=value", n+1, kv)
			}
			switch strings.TrimSpace(k) {
			case "name":
				p.Name = strings.TrimSpace(v)
			case "wire":
				p.Wire = strings.TrimSpace(v)
			case "url":
				p.URL = strings.TrimSpace(v)
			case "model":
				p.Model = strings.TrimSpace(v)
			case "key":
				// The env var NAME only (e.g. GROQ_API_KEY); the secret is never in config.
				p.KeyEnv = strings.TrimSpace(v)
			case "path":
				p.Path = strings.TrimSpace(v)
			default:
				return nil, fmt.Errorf("provider %d: unknown key %q", n+1, k)
			}
		}
		if p.Name == "" || p.URL == "" || p.Wire == "" {
			return nil, fmt.Errorf("provider %d: name, wire and url are required", n+1)
		}
		if p.Wire != "openai" && p.Wire != "anthropic" {
			return nil, fmt.Errorf("provider %d: wire must be openai or anthropic", n+1)
		}
		out = append(out, p)
	}
	return out, nil
}

// parseChaos parses FLUX_CHAOS: providers separated by ';', each
// "name:field=value,field=value". Fields: p429, retry_after_s, extra_ttft_ms,
// p_midstream_cut, window. Example:
//
//	groq:p429=1,retry_after_s=2;ollama:p_midstream_cut=0.5
//
// Empty input yields a nil map (no chaos).
func parseChaos(s string) (map[string]ChaosProfile, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	out := map[string]ChaosProfile{}
	for _, entry := range strings.Split(s, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		name, rest, ok := strings.Cut(entry, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return nil, fmt.Errorf("entry %q must be name:field=value,...", entry)
		}
		var p ChaosProfile
		for _, kv := range strings.Split(rest, ",") {
			kv = strings.TrimSpace(kv)
			if kv == "" {
				continue
			}
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return nil, fmt.Errorf("%s: %q is not field=value", name, kv)
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			switch k {
			case "p429":
				f, err := parseProb(v)
				if err != nil {
					return nil, fmt.Errorf("%s.p429: %w", name, err)
				}
				p.P429 = f
			case "p_midstream_cut":
				f, err := parseProb(v)
				if err != nil {
					return nil, fmt.Errorf("%s.p_midstream_cut: %w", name, err)
				}
				p.PMidstreamCut = f
			case "retry_after_s":
				n, err := strconv.Atoi(v)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("%s.retry_after_s: want a non-negative integer, got %q", name, v)
				}
				p.RetryAfterS = n
			case "extra_ttft_ms":
				n, err := strconv.Atoi(v)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("%s.extra_ttft_ms: want a non-negative integer, got %q", name, v)
				}
				p.ExtraTTFTMs = n
			case "window":
				n, err := strconv.Atoi(v)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("%s.window: want a non-negative integer, got %q", name, v)
				}
				p.Window = n
			case "p_ttft_tail":
				f, err := parseProb(v)
				if err != nil {
					return nil, fmt.Errorf("%s.p_ttft_tail: %w", name, err)
				}
				p.PTTFTTail = f
			case "tail_ttft_ms":
				n, err := strconv.Atoi(v)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("%s.tail_ttft_ms: want a non-negative integer, got %q", name, v)
				}
				p.TailTTFTMs = n
			case "jitter_ttft_ms":
				n, err := strconv.Atoi(v)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("%s.jitter_ttft_ms: want a non-negative integer, got %q", name, v)
				}
				p.JitterTTFTMs = n
			case "cache_aware":
				p.CacheAware = v == "true" || v == "1"
			case "trace_replay":
				// Draw TTFT from FLUX_CHAOS_TRACE_FILE instead of the synthetic tail
				// model (Part C). The file path is a separate env var so a Windows
				// path (with ':' and '/') never collides with this comma/'='-split list.
				p.TraceReplay = v == "true" || v == "1"
			default:
				return nil, fmt.Errorf("%s: unknown field %q", name, k)
			}
		}
		out[name] = p
	}
	return out, nil
}

func parseProb(v string) (float64, error) {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 || f > 1 {
		return 0, fmt.Errorf("want a probability in [0,1], got %q", v)
	}
	return f, nil
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func parseBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
