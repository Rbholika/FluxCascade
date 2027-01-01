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
	ErrRejected    = errors.New("upstream rejected request")
)

// RejectedError is a client-fault (4xx) upstream rejection: the request itself was
// bad (e.g. a missing required field), so the router neither trips the breaker nor
// fails over — punishing a healthy provider for a bad request would be wrong
// (STEP-13, Defend-it). It carries the upstream status and a short, bounded
// upstream message so the gateway can return the REAL 4xx (and the provider's own
// reason) to the client instead of a blanket 503. It unwraps to ErrRejected.
type RejectedError struct {
	Status  int    // upstream HTTP status (e.g. 400)
	Message string // upstream error message, bounded; caller must not log it
}

func (e *RejectedError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("upstream rejected request with status %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("upstream rejected request with status %d", e.Status)
}

// Unwrap returns ErrRejected so errors.Is matches the sentinel (and isBreakerFailure
// keeps returning false for it: a 4xx is not a failover case).
func (e *RejectedError) Unwrap() error { return ErrRejected }

// NewRejected builds a RejectedError.
func NewRejected(status int, message string) *RejectedError {
	return &RejectedError{Status: status, Message: message}
}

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
