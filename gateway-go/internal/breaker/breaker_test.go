package breaker

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestClosedToOpenAfterThreshold(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	b := New(3, 10*time.Second, clk)

	for i := 0; i < 2; i++ {
		b.Failure(0)
		if !b.Allow() {
			t.Fatalf("still closed after %d failures, should allow", i+1)
		}
	}
	b.Failure(0) // 3rd consecutive → trip
	if b.Allow() {
		t.Fatal("breaker should be open after the threshold")
	}
	if got := b.Snapshot().State; got != "open" {
		t.Fatalf("state = %s, want open", got)
	}
}

func TestSuccessResetsFailureRun(t *testing.T) {
	b := New(3, time.Second, &fakeClock{})
	b.Failure(0)
	b.Failure(0)
	b.Success() // resets the run
	b.Failure(0)
	b.Failure(0)
	if !b.Allow() {
		t.Fatal("two failures after a reset should not trip a threshold-3 breaker")
	}
}

func TestOpenToHalfOpenSingleProbe(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	b := New(1, 10*time.Second, clk)
	b.Failure(0) // trip (threshold 1)
	if b.Allow() {
		t.Fatal("open breaker must reject")
	}
	clk.advance(10 * time.Second) // cooldown elapsed
	if !b.Allow() {
		t.Fatal("should admit one probe after cooldown")
	}
	if b.Allow() {
		t.Fatal("half-open must admit exactly one probe")
	}
	if got := b.Snapshot().State; got != "half-open" {
		t.Fatalf("state = %s, want half-open", got)
	}
	b.Success() // probe succeeded
	if !b.Allow() || b.Snapshot().State != "closed" {
		t.Fatal("a successful probe should close the breaker")
	}
}

func TestHalfOpenProbeFailureReopens(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	b := New(1, 10*time.Second, clk)
	b.Failure(0)
	clk.advance(10 * time.Second)
	if !b.Allow() {
		t.Fatal("probe should be admitted")
	}
	b.Failure(0) // probe failed → reopen
	if b.Allow() {
		t.Fatal("failed probe must reopen the breaker")
	}
	clk.advance(10 * time.Second)
	if !b.Allow() {
		t.Fatal("should admit a new probe after the fresh cooldown")
	}
}

func TestRetryAfterExtendsCooldown(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	b := New(1, 10*time.Second, clk)
	b.Failure(30 * time.Second) // Retry-After longer than cooldown

	clk.advance(10 * time.Second) // base cooldown elapsed, but Retry-After is 30s
	if b.Allow() {
		t.Fatal("Retry-After should hold the breaker open past the base cooldown")
	}
	clk.advance(20 * time.Second) // now 30s total
	if !b.Allow() {
		t.Fatal("should admit a probe once Retry-After has elapsed")
	}
}
