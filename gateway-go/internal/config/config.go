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
	Name  string
	Wire  string
	URL   string
	Model string
}

// Config is the fully-validated gateway configuration.
type Config struct {
	ListenAddr      string
	APIKeys         []APIKey
	Providers       []ProviderSpec
	MaxBodyBytes    int64
	ShutdownTimeout time.Duration
	Debug           bool
}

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
// of key=value pairs separated by ','. Keys: name, wire, url, model. Example:
//
//	name=mock-openai,wire=openai,url=http://127.0.0.1:8081,model=mock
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
