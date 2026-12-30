package telemetry

import "testing"

func TestLoopbackToIPv4(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"http localhost", "http://localhost:4318", "http://127.0.0.1:4318"},
		{"https with path", "https://localhost:4318/v1/traces", "https://127.0.0.1:4318/v1/traces"},
		{"no port", "http://localhost", "http://127.0.0.1"},
		{"already ipv4", "http://127.0.0.1:4318", "http://127.0.0.1:4318"},
		{"other host untouched", "http://jaeger.example.com:4318", "http://jaeger.example.com:4318"},
		{"localhost substring in host untouched", "http://localhost.example.com:4318", "http://localhost.example.com:4318"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := loopbackToIPv4(tt.in); got != tt.want {
				t.Fatalf("loopbackToIPv4(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
