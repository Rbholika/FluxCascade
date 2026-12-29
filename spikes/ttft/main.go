// Spike: TTFT SLA timer + failover only before first byte, using context cancellation.
package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// stream simulates an upstream: waits ttft, then emits tokens on a channel.
func stream(ctx context.Context, name string, ttft time.Duration) <-chan string {
	out := make(chan string)
	go func() {
		defer close(out)
		select {
		case <-time.After(ttft):
		case <-ctx.Done():
			fmt.Printf("  %s cancelled before first token\n", name)
			return
		}
		for i := 0; i < 3; i++ {
			select {
			case out <- fmt.Sprintf("%s-tok%d", name, i):
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}

var errTTFT = errors.New("ttft sla exceeded")

// firstToken waits for the first token within sla; nothing has been flushed to the client yet.
func firstToken(parent context.Context, name string, ttft, sla time.Duration) (string, <-chan string, context.CancelFunc, error) {
	ctx, cancel := context.WithCancel(parent)
	ch := stream(ctx, name, ttft)
	select {
	case tok, ok := <-ch:
		if !ok {
			cancel()
			return "", nil, nil, errors.New("closed")
		}
		return tok, ch, cancel, nil
	case <-time.After(sla):
		cancel() // safe to fail over: zero bytes sent to client
		return "", nil, nil, errTTFT
	}
}

func main() {
	sla := 300 * time.Millisecond
	start := time.Now()
	tok, ch, cancel, err := firstToken(context.Background(), "primary", 2*time.Second, sla)
	if errors.Is(err, errTTFT) {
		fmt.Printf("primary missed SLA after %v -> failover\n", time.Since(start).Round(time.Millisecond))
		tok, ch, cancel, err = firstToken(context.Background(), "backup", 50*time.Millisecond, sla)
	}
	if err != nil {
		panic(err)
	}
	defer cancel()
	fmt.Println("client <-", tok) // first byte flushed: from here on, no failover
	for t := range ch {
		fmt.Println("client <-", t)
	}
	fmt.Printf("total %v\n", time.Since(start).Round(time.Millisecond))
}
