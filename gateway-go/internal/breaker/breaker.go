// Package breaker is a small, dependency-free circuit breaker (D23: no
// third-party breaker library). One breaker guards one upstream. It trips after
// a run of failures, cools down, then lets exactly one probe through before
// deciding whether the provider is healthy again — so a recovering provider
// isn't hit by a thundering herd (Defend-it).
package breaker

import (
	"sync"
	"time"
)

// State is the breaker's state (LLD §3.5 state machine).
type State int

const (
	Closed   State = iota // normal: requests allowed
	Open                  // tripped: requests rejected until cooldown elapses
	HalfOpen              // cooldown elapsed: one probe allowed
)

func (s State) String() string {
	switch s {
	case Closed:
		return "closed"
	case Open:
		return "open"
	case HalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

// Breaker is thread-safe (a single mutex guards all state).
type Breaker struct {
	mu        sync.Mutex
	clock     Clock
	threshold int           // consecutive failures that trip it
	cooldown  time.Duration // base open duration

	state     State
	failures  int       // consecutive failures while Closed
	openUntil time.Time // when an Open breaker may probe
	probing   bool      // a half-open probe is in flight (exactly one)
}

// New builds a breaker. threshold<1 is treated as 1; clock nil uses RealClock.
func New(threshold int, cooldown time.Duration, clock Clock) *Breaker {
	if threshold < 1 {
		threshold = 1
	}
	if clock == nil {
		clock = RealClock{}
	}
	return &Breaker{clock: clock, threshold: threshold, cooldown: cooldown, state: Closed}
}

// Allow reports whether a request may proceed, mutating state on the
// Open→HalfOpen transition. It admits exactly one probe in half-open.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case Closed:
		return true
	case Open:
		if b.clock.Now().Before(b.openUntil) {
			return false
		}
		// Cooldown elapsed: move to half-open and admit this one probe.
		b.state = HalfOpen
		b.probing = true
		return true
	case HalfOpen:
		if b.probing {
			return false // a probe is already deciding the provider's fate
		}
		b.probing = true
		return true
	default:
		return false
	}
}

// Success closes the breaker and clears the failure run.
func (b *Breaker) Success() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = Closed
	b.failures = 0
	b.probing = false
}

// Failure records a provider failure. retryAfter (from a 429) extends the
// cooldown to max(cooldown, retryAfter), D23. A failed half-open probe re-opens
// immediately; in Closed, the breaker opens once the run reaches the threshold.
func (b *Breaker) Failure(retryAfter time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cd := b.cooldown
	if retryAfter > cd {
		cd = retryAfter
	}
	switch b.state {
	case HalfOpen:
		b.state = Open
		b.openUntil = b.clock.Now().Add(cd)
		b.probing = false
	case Open:
		// Rare (a late failure after re-open): just extend the window.
		b.openUntil = b.clock.Now().Add(cd)
	default: // Closed
		b.failures++
		if b.failures >= b.threshold {
			b.state = Open
			b.openUntil = b.clock.Now().Add(cd)
		}
	}
}

// Snapshot is a read-only view for GET /debug/breakers.
type Snapshot struct {
	State     string    `json:"state"`
	Failures  int       `json:"failures"`
	OpenUntil time.Time `json:"open_until,omitempty"`
}

// Snapshot returns the current state without mutating it.
func (b *Breaker) Snapshot() Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := Snapshot{State: b.state.String(), Failures: b.failures}
	if b.state == Open {
		s.OpenUntil = b.openUntil
	}
	return s
}
