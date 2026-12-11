//go:build integration || stress

package test

import (
	"context"
	"testing"
	"time"

	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/rest"
)

// A REST request in flight at shutdown must not hang the run: disgo's REST
// Close waits for its bucket while holding the lock the request needs to
// release it, so only the context's deadline ends the wait. Real time: disgo's rate limiter starts a goroutine that never exits,
// which a synctest bubble cannot hold.
func TestShutdownReturnsWhileARestBucketIsHeld(t *testing.T) {
	rl := rest.NewRateLimiter()
	if err := rl.Wait(context.Background(), rest.GetGateway.Compile(nil)); err != nil {
		t.Fatalf("lock bucket: %v", err)
	}
	h := &Harness{
		Owner:           &disgobot.Client{Rest: rest.New(rest.NewClient("", rest.WithRateLimiter(rl)))},
		shutdownTimeout: 50 * time.Millisecond,
	}

	done := make(chan struct{})
	go func() {
		h.Shutdown(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Shutdown still blocked 10 s past its 50 ms deadline: a held REST bucket hangs the run")
	}
}
