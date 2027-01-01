package router

import (
	"context"
	"errors"
	"io"
	"runtime"
	"testing"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/breaker"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
)

// --- fake providers / streams ----------------------------------------------

type scriptStream struct {
	evs      []canonical.Event
	i        int
	errAfter error
	closed   bool
}

func (s *scriptStream) Next(ctx context.Context) (canonical.Event, error) {
	if s.i < len(s.evs) {
		ev := s.evs[s.i]
		s.i++
		return ev, nil
	}
	if s.errAfter != nil {
		err := s.errAfter
		s.errAfter = nil
		return canonical.Event{}, err
	}
	return canonical.Event{}, io.EOF
}
func (s *scriptStream) Close() error { s.closed = true; return nil }

type okProvider struct {
	name         string
	evs          []canonical.Event
	err          error                // Stream error (e.g. 429) if set
	customStream provider.EventStream // overrides evs when set
	got          *canonical.Request
}

func (p *okProvider) Name() string               { return p.name }
func (p *okProvider) Wire() canonical.WireFormat { return canonical.WireOpenAI }
func (p *okProvider) Stream(_ context.Context, req *canonical.Request) (provider.EventStream, error) {
	p.got = req
	if p.err != nil {
		return nil, p.err
	}
	if p.customStream != nil {
		return p.customStream, nil
	}
	return &scriptStream{evs: p.evs}, nil
}

// blockProvider's stream blocks on the first Next until ctx is cancelled, to
// trigger (and leak-check) a TTFT timeout.
type blockProvider struct{ name string }

func (p *blockProvider) Name() string               { return p.name }
func (p *blockProvider) Wire() canonical.WireFormat { return canonical.WireOpenAI }
func (p *blockProvider) Stream(context.Context, *canonical.Request) (provider.EventStream, error) {
	return &blockStream{}, nil
}

type blockStream struct{}

func (b *blockStream) Next(ctx context.Context) (canonical.Event, error) {
	<-ctx.Done()
	return canonical.Event{}, ctx.Err()
}
func (b *blockStream) Close() error { return nil }

func text(s string) canonical.Event { return canonical.Event{Type: canonical.EventTextDelta, Text: s} }

func drain(t *testing.T, es provider.EventStream) (out []canonical.Event, err error) {
	for {
		ev, e := es.Next(context.Background())
		if e == io.EOF {
			return out, nil
		}
		if e != nil {
			return out, e
		}
		out = append(out, ev)
	}
}

// --- tests -----------------------------------------------------------------

func TestTTFTTimeoutFailsOver(t *testing.T) {
	primary := &blockProvider{name: "primary"}
	backup := &okProvider{name: "backup", evs: []canonical.Event{text("hi")}}
	r := NewWithOptions(Options{TTFTSLA: 50 * time.Millisecond}, primary, backup)

	es, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer es.Close()
	if res.Provider != "backup" || res.Failover != 1 {
		t.Fatalf("want backup/failover=1, got %+v", res)
	}
	if res.Attempts != "primary:ttft_timeout,backup:ok" {
		t.Fatalf("attempts = %q", res.Attempts)
	}
}

func Test429FailsOverAndTripsBreaker(t *testing.T) {
	primary := &okProvider{name: "primary", err: provider.NewRateLimited(0)}
	backup := &okProvider{name: "backup", evs: []canonical.Event{text("ok")}}
	r := NewWithOptions(Options{BreakerFailures: 1}, primary, backup)

	_, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "backup" || res.Failover != 1 {
		t.Fatalf("want failover to backup, got %+v", res)
	}
	if got := r.Snapshots()["primary"].State; got != "open" {
		t.Fatalf("primary breaker should be open after 429, got %s", got)
	}
}

func TestMidStreamErrorNoFailover(t *testing.T) {
	// The stream errors after the first (already-forwarded) event.
	midErr := &okProvider{name: "primary", customStream: &scriptStream{
		evs: []canonical.Event{text("partial")}, errAfter: errors.New("boom"),
	}}
	backup := &okProvider{name: "backup", evs: []canonical.Event{text("should-not-run")}}
	r := NewWithOptions(Options{}, midErr, backup)

	es, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "primary" || res.Failover != 0 {
		t.Fatalf("committed to the wrong provider: %+v", res)
	}
	got, derr := drain(t, es)
	if derr == nil || derr.Error() != "boom" {
		t.Fatalf("expected the mid-stream error to surface, got %v", derr)
	}
	if len(got) != 1 || got[0].Text != "partial" {
		t.Fatalf("forwarded events wrong: %+v", got)
	}
	if backup.got != nil {
		t.Fatal("backup must not be tried after the first byte was forwarded")
	}
}

func TestAllProvidersFail(t *testing.T) {
	a := &okProvider{name: "a", err: provider.ErrUpstream}
	b := &okProvider{name: "b", err: provider.ErrUpstream}
	r := NewWithOptions(Options{BreakerFailures: 5}, a, b)

	_, res, err := r.Route(context.Background(), &canonical.Request{})
	if !errors.Is(err, ErrAllProvidersFailed) {
		t.Fatalf("want ErrAllProvidersFailed, got %v", err)
	}
	if res.Attempts != "a:5xx,b:5xx" {
		t.Fatalf("attempts = %q", res.Attempts)
	}
}

// TestAllAttempts429SurfacesRateLimit proves the STEP-17 fix: when every attempt
// failed with a 429, the aggregate error is a rate limit (carrying the longest
// Retry-After), not a generic ErrAllProvidersFailed — so the gateway can return a
// 429 + Retry-After instead of a 503, and a client can pace and retry.
func TestAllAttempts429SurfacesRateLimit(t *testing.T) {
	a := &okProvider{name: "a", err: provider.NewRateLimited(2 * time.Second)}
	b := &okProvider{name: "b", err: provider.NewRateLimited(5 * time.Second)}
	r := NewWithOptions(Options{BreakerFailures: 5}, a, b)

	_, res, err := r.Route(context.Background(), &canonical.Request{})
	if !errors.Is(err, provider.ErrRateLimited) {
		t.Fatalf("want ErrRateLimited, got %v", err)
	}
	if errors.Is(err, ErrAllProvidersFailed) {
		t.Fatal("an all-429 failure must not be ErrAllProvidersFailed")
	}
	var rl *provider.RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 5*time.Second {
		t.Fatalf("want the longest Retry-After (5s), got %v", err)
	}
	if res.Attempts != "a:429,b:429" {
		t.Fatalf("attempts = %q", res.Attempts)
	}
}

// TestMixed429AndUpstreamStaysAllProvidersFailed: a 429 plus a 5xx is NOT a pure
// rate limit, so it stays a 503 all_providers_failed (the client shouldn't treat a
// genuine outage as a paceable rate limit).
func TestMixed429AndUpstreamStaysAllProvidersFailed(t *testing.T) {
	a := &okProvider{name: "a", err: provider.NewRateLimited(time.Second)}
	b := &okProvider{name: "b", err: provider.ErrUpstream}
	r := NewWithOptions(Options{BreakerFailures: 5}, a, b)

	_, _, err := r.Route(context.Background(), &canonical.Request{})
	if !errors.Is(err, ErrAllProvidersFailed) {
		t.Fatalf("want ErrAllProvidersFailed for a mixed 429+5xx failure, got %v", err)
	}
	if errors.Is(err, provider.ErrRateLimited) {
		t.Fatal("a mixed failure must not surface as a rate limit")
	}
}

func TestOpenBreakerIsSkipped(t *testing.T) {
	clk := &fakeClock{t: time.Unix(0, 0)}
	primary := &okProvider{name: "primary", err: provider.ErrUpstream}
	backup := &okProvider{name: "backup", evs: []canonical.Event{text("ok")}}
	r := NewWithOptions(Options{BreakerFailures: 1, BreakerCooldown: time.Minute, Clock: clk}, primary, backup)

	// First route trips primary's breaker and fails over.
	if _, _, err := r.Route(context.Background(), &canonical.Request{}); err != nil {
		t.Fatal(err)
	}
	// Second route: primary is open and must be skipped (not even called).
	primary.got = nil
	_, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if primary.got != nil {
		t.Fatal("open breaker should have skipped the primary (no Stream call)")
	}
	if res.Attempts != "primary:breaker_open,backup:ok" {
		t.Fatalf("attempts = %q", res.Attempts)
	}
}

func TestClientFaultDoesNotTripOrFailOver(t *testing.T) {
	primary := &okProvider{name: "primary", err: errors.New("upstream rejected request with status 400")}
	backup := &okProvider{name: "backup", evs: []canonical.Event{text("ok")}}
	r := NewWithOptions(Options{BreakerFailures: 1}, primary, backup)

	_, _, err := r.Route(context.Background(), &canonical.Request{})
	if err == nil {
		t.Fatal("a 4xx should surface as an error")
	}
	if backup.got != nil {
		t.Fatal("a request fault must not fail over")
	}
	if got := r.Snapshots()["primary"].State; got != "closed" {
		t.Fatalf("a 4xx must not trip the breaker, state = %s", got)
	}
}

func TestCrossFormatFailoverPreservesToolCall(t *testing.T) {
	// A pending assistant tool call in history must still be there when the
	// request is handed to a different-format provider on failover (D14).
	req := &canonical.Request{Messages: []canonical.Message{
		{Role: canonical.RoleAssistant, Parts: []canonical.Part{{
			Type: canonical.PartToolCall, ToolCall: &canonical.ToolCall{ID: "call_1", Name: "f", Arguments: []byte(`{"a":1}`)},
		}}},
	}}
	primary := &blockProvider{name: "openai-primary"}
	backup := &okProvider{name: "anthropic-backup", evs: []canonical.Event{text("ok")}}
	r := NewWithOptions(Options{TTFTSLA: 40 * time.Millisecond}, primary, backup)

	es, res, err := r.Route(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer es.Close()
	if res.Failover != 1 {
		t.Fatalf("expected one failover, got %d", res.Failover)
	}
	if backup.got == nil || len(backup.got.Messages) != 1 {
		t.Fatal("backup did not receive the request")
	}
	p := backup.got.Messages[0].Parts[0]
	if p.Type != canonical.PartToolCall || p.ToolCall.Name != "f" {
		t.Fatalf("pending tool call lost on failover: %+v", p)
	}
}

func TestNoGoroutineLeakAfterTTFTTimeout(t *testing.T) {
	before := runtime.NumGoroutine()
	primary := &blockProvider{name: "primary"}
	backup := &okProvider{name: "backup", evs: []canonical.Event{text("ok")}}
	r := NewWithOptions(Options{TTFTSLA: 20 * time.Millisecond}, primary, backup)

	es, _, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatal(err)
	}
	_ = es.Close()

	// Settle loop: the cancelled primary's Next goroutine should exit.
	var after int
	for i := 0; i < 50; i++ {
		time.Sleep(10 * time.Millisecond)
		after = runtime.NumGoroutine()
		if after <= before+1 {
			return
		}
	}
	t.Fatalf("goroutine leak: before=%d after=%d", before, after)
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

var _ breaker.Clock = (*fakeClock)(nil)
