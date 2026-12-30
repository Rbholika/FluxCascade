package breaker

import "time"

// Clock is the time source the breaker reads, injected so tests can drive
// cooldowns deterministically instead of sleeping (LLD §3.5).
type Clock interface {
	Now() time.Time
}

// RealClock is the production clock.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }
