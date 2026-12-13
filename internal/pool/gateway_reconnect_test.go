//go:build !race

// disgo v0.20.0 reads Gateway.heartbeatCancel in CloseWithCode while the
// heartbeat goroutine writes it, so every reconnect trips the race detector
// regardless of our code. Drop this constraint once that is fixed upstream.

package pool

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/dave"
	"github.com/sealbro/go-discord-caller/internal/gatewaytest"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// A speaker bot whose gateway keeps invalidating its session must not be
// re-identified once a second: each speaker has its own 1,000 IDENTIFYs a day.
func TestSpeakerGatewaySlowsDownWhenSessionKeepsBeingInvalidated(t *testing.T) {
	wsURL, identifies := gatewaytest.IdentifyingGateway(t)

	client, err := newPoolClient("MQ.fake.token", &telemetry.VoiceRegionMetrics{}, dave.NewStats(), dave.NewEncryptStalls(),
		func(snowflake.ID) {},
		bot.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		bot.WithGatewayConfigOpts(gateway.WithURL(wsURL), gateway.WithCompression(gateway.CompressionNone)),
	)
	if err != nil {
		t.Fatalf("newPoolClient: %v", err)
	}
	openCtx, cancelOpen := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelOpen()
	if err := client.OpenGateway(openCtx); err != nil {
		t.Fatalf("OpenGateway: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		client.Close(closeCtx)
	})

	gatewaytest.RequireGrowingGaps(t, identifies)
}

// The watchdog's replacement must be the bot's only gateway. On 2026-12-12 a
// speaker's gateway dropped during a Discord outage and the watchdog replaced
// its client. disgo's reconnect loop on the old gateway outlived Close, so once
// Discord came back the retired client connected again and stayed: a second
// session on the same token that nothing in the pool can reach or close.
func TestReplacedClientStaysDisconnectedWhenTheGatewayRecovers(t *testing.T) {
	for _, tc := range []struct {
		name      string
		resumable bool
	}{
		{"old session resumes", true},
		{"old session is identified again", false},
	} {
		t.Run(tc.name, func(t *testing.T) { testReplacedClientStaysDisconnected(t, tc.resumable) })
	}
}

func testReplacedClientStaysDisconnected(t *testing.T, resumable bool) {
	const id snowflake.ID = 734
	oldGW := gatewaytest.OutageGateway(t, resumable)
	newGW := gatewaytest.OutageGateway(t, true)
	s, _ := newMetricsService(t)
	clientAt := func(url string) func(string) (*bot.Client, error) {
		return func(token string) (*bot.Client, error) {
			return newPoolClient(token, &telemetry.VoiceRegionMetrics{}, dave.NewStats(), dave.NewEncryptStalls(),
				func(snowflake.ID) {},
				bot.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
				bot.WithGatewayConfigOpts(gateway.WithURL(url), gateway.WithCompression(gateway.CompressionNone)),
			)
		}
	}
	closeOnCleanup := func(close func(context.Context)) {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			close(ctx)
		})
	}

	old, err := clientAt(oldGW.URL())(botToken(id))
	if err != nil {
		t.Fatalf("newPoolClient: %v", err)
	}
	openCtx, cancelOpen := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelOpen()
	if err := old.OpenGateway(openCtx); err != nil {
		t.Fatalf("OpenGateway: %v", err)
	}
	// Only the gateway: Reconnect closes the whole client, and a second REST
	// close blocks forever in disgo v0.20.0.
	closeOnCleanup(old.Gateway.Close)
	s.poolClients[id] = old
	s.newClient = clientAt(newGW.URL())

	oldGW.Down()
	waitFor(t, 10*time.Second, "the old gateway to fail a reconnect attempt", func() bool {
		return oldGW.Dials() >= 2 && !old.Gateway.Status().IsConnected()
	})

	reconnectCtx, cancelReconnect := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelReconnect()
	if !s.Reconnect(reconnectCtx, id) {
		t.Fatal("Reconnect = false")
	}
	s.mu.RLock()
	replacement := s.poolClients[id]
	s.mu.RUnlock()
	closeOnCleanup(replacement.Close)
	oldGW.Up()

	// disgo retries 2 s after the failed attempt waited for above, then 4 s
	// later: this window covers the next attempt the retired client would make.
	time.Sleep(retiredRetryWindow)

	if live := oldGW.Live(); live != 0 {
		t.Errorf("retired client holds %d live gateway connection(s) after the outage ended, want 0: a second session on the bot's token", live)
	}
	if st := old.Gateway.Status(); st.IsConnected() {
		t.Errorf("retired client's gateway status = %v, want disconnected", st)
	}
	if newGW.Live() != 1 {
		t.Errorf("replacement holds %d live gateway connection(s), want 1", newGW.Live())
	}
}

const retiredRetryWindow = 5 * time.Second

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", timeout, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
