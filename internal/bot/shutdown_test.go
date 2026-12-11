package bot

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/rest"

	"github.com/sealbro/go-discord-caller/internal/store"
)

type closeRecordingStore struct {
	store.Store
	closed atomic.Bool
}

func (s *closeRecordingStore) Close() { s.closed.Store(true) }

// A REST request in flight at shutdown must not keep the store from closing:
// disgo's REST Close waits for its bucket while holding the lock the request
// needs to release it, so only a deadline ends the wait. Real time: disgo's
// rate limiter starts a goroutine that never exits, which a synctest bubble
// cannot hold.
func TestShutdownClosesStoreWhileARestRequestIsInFlight(t *testing.T) {
	rl := rest.NewRateLimiter()
	if err := rl.Wait(context.Background(), rest.GetGateway.Compile(nil)); err != nil {
		t.Fatalf("lock bucket: %v", err)
	}
	st := &closeRecordingStore{Store: store.NewInMemoryStore()}
	b := &Bot{
		client:          &bot.Client{Rest: rest.New(rest.NewClient("", rest.WithRateLimiter(rl)))},
		manager:         &fakeManager{},
		store:           st,
		shutdownTimeout: 50 * time.Millisecond,
	}

	done := make(chan struct{})
	go func() {
		b.shutdown()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown still blocked 10 s past its 50 ms deadline: the store was never closed")
	}
	if !st.closed.Load() {
		t.Error("shutdown returned without closing the store")
	}
}
