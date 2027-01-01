package main

import (
	"strings"
	"testing"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
)

// A routed provider that declares a key env var it cannot resolve must make the
// gateway refuse to start, naming the missing var — never silently send keyless.
func TestBuildRouterFailsOnMissingKey(t *testing.T) {
	t.Setenv("FLUX_FAKE_KEY_FOR_TEST", "") // ensure unset
	cfg := &config.Config{Providers: []config.ProviderSpec{
		{Name: "groq", Wire: "openai", URL: "https://api.groq.com/openai", Model: "m", KeyEnv: "FLUX_FAKE_KEY_FOR_TEST"},
	}}
	_, err := buildRouter(cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "FLUX_FAKE_KEY_FOR_TEST") {
		t.Fatalf("want a startup error naming the missing key var, got %v", err)
	}
}

// A keyless provider (mock, local Ollama) builds fine.
func TestBuildRouterKeylessOK(t *testing.T) {
	cfg := &config.Config{Providers: []config.ProviderSpec{
		{Name: "mock", Wire: "openai", URL: "http://127.0.0.1:8081", Model: "mock"},
	}}
	if _, err := buildRouter(cfg, nil); err != nil {
		t.Fatalf("keyless provider should build, got %v", err)
	}
}

// When the key env var IS set, the provider builds.
func TestBuildRouterWithKeyOK(t *testing.T) {
	t.Setenv("FLUX_FAKE_KEY_FOR_TEST", "secret-value")
	cfg := &config.Config{Providers: []config.ProviderSpec{
		{Name: "groq", Wire: "openai", URL: "https://api.groq.com/openai", Model: "m", KeyEnv: "FLUX_FAKE_KEY_FOR_TEST"},
	}}
	if _, err := buildRouter(cfg, nil); err != nil {
		t.Fatalf("provider with a set key should build, got %v", err)
	}
}
