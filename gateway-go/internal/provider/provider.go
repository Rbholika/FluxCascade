// Package provider defines the upstream contract the router depends on: a
// Provider that turns a canonical request into a stream of canonical events,
// plus the two error classes the router treats as failures it may fail over on
// (docs/03-LLD.md §3.3, §3.6). Concrete adapters (openaicompat, ollama, gemini,
// mock) and the chaos decorator implement Provider.
package provider

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// Provider is one upstream in one wire format.
type Provider interface {
	Name() string
	Wire() canonical.WireFormat
	// Stream sends req and returns a stream of canonical events. An error here
	// (before any event) is a failover candidate; errors during the stream are
	// delivered through EventStream.Next.
	Stream(ctx context.Context, req *canonical.Request) (EventStream, error)
}

// EventStream yields canonical events until io.EOF. Close releases resources
// (e.g. the HTTP response body); it must be safe to call after a partial read,
// which is how the router cancels an attempt.
type EventStream interface {
	Next(ctx context.Context) (canonical.Event, error)
	Close() error
}

// Sentinel errors the router understands. Adapters wrap these (use %w) or the
// typed RateLimitError below so callers can match with errors.Is.
var (
	ErrRateLimited = errors.New("rate limited")   // provider returned 429
	ErrUpstream    = errors.New("upstream error") // 5xx or connection failure
)

// RateLimitError carries the Retry-After hint from a 429 so the breaker can set
// its cooldown to at least that long (D23). It unwraps to ErrRateLimited, so
// errors.Is(err, ErrRateLimited) is true and errors.As recovers RetryAfter.
type RateLimitError struct {
	RetryAfter time.Duration
	Err        error
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("rate limited (retry after %s)", e.RetryAfter)
}

// Unwrap returns ErrRateLimited so errors.Is matches the sentinel.
func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

// NewRateLimited builds a RateLimitError.
func NewRateLimited(retryAfter time.Duration) *RateLimitError {
	return &RateLimitError{RetryAfter: retryAfter, Err: ErrRateLimited}
}
