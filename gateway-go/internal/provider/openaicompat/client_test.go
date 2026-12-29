package openaicompat

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/mock"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
)

func userReq() *canonical.Request {
	return &canonical.Request{Messages: []canonical.Message{
		{Role: canonical.RoleUser, Parts: []canonical.Part{{Type: canonical.PartText, Text: "hi"}}},
	}}
}

func drain(t *testing.T, es provider.EventStream) (text string, sawDone bool) {
	t.Helper()
	defer es.Close()
	for {
		ev, err := es.Next(context.Background())
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		switch ev.Type {
		case canonical.EventTextDelta:
			text += ev.Text
		case canonical.EventDone:
			sawDone = true
		}
	}
}

func TestStreamHTTPTest(t *testing.T) {
	const canned = `data: {"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"content":"Hi"}}]}

data: [DONE]

`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, canned)
	}))
	defer srv.Close()

	c := New("test", srv.URL, "m", "", srv.Client())
	es, err := c.Stream(context.Background(), userReq())
	if err != nil {
		t.Fatal(err)
	}
	text, done := drain(t, es)
	if text != "Hi" || !done {
		t.Errorf("text=%q done=%v, want Hi/true", text, done)
	}
}

func TestStreamRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := New("test", srv.URL, "m", "", srv.Client())
	_, err := c.Stream(context.Background(), userReq())
	if !errors.Is(err, provider.ErrRateLimited) {
		t.Fatalf("err = %v, want ErrRateLimited", err)
	}
	var rl *provider.RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 3*time.Second {
		t.Errorf("RetryAfter = %v, want 3s", err)
	}
}

func TestStreamUpstream5xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	c := New("test", srv.URL, "m", "", srv.Client())
	_, err := c.Stream(context.Background(), userReq())
	if !errors.Is(err, provider.ErrUpstream) {
		t.Fatalf("err = %v, want ErrUpstream", err)
	}
}

func TestStream4xxNotFailover(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	c := New("test", srv.URL, "m", "", srv.Client())
	_, err := c.Stream(context.Background(), userReq())
	if err == nil {
		t.Fatal("expected an error for 400")
	}
	// A 4xx is the request's fault: it must NOT look like a failover case.
	if errors.Is(err, provider.ErrUpstream) || errors.Is(err, provider.ErrRateLimited) {
		t.Errorf("4xx misclassified as a provider failure: %v", err)
	}
}

// TestStreamAgainstMock wires the client to the real OpenAI mock handler.
func TestStreamAgainstMock(t *testing.T) {
	srv := httptest.NewServer(mock.OpenAIHandler(mock.DefaultProfile()))
	defer srv.Close()

	c := New("mock", srv.URL, "mock", "", srv.Client())
	es, err := c.Stream(context.Background(), userReq())
	if err != nil {
		t.Fatal(err)
	}
	text, done := drain(t, es)
	if text == "" || !done {
		t.Errorf("expected streamed text and a done event, got text=%q done=%v", text, done)
	}
}
