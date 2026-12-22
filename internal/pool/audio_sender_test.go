package pool

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave"
	"github.com/disgoorg/snowflake/v2"
)

// blockedProvider mimics opus.EmptyVoiceProvider: ProvideOpusFrame blocks
// until Close, then returns an error on every subsequent call. It counts calls
// so a spinning sender is visible.
type blockedProvider struct {
	voice.OpusFrameProvider
	done  chan struct{}
	calls atomic.Int64
}

func newBlockedProvider() *blockedProvider {
	return &blockedProvider{done: make(chan struct{})}
}

func (p *blockedProvider) ProvideOpusFrame() ([]byte, error) {
	p.calls.Add(1)
	<-p.done
	return nil, fmt.Errorf("empty voice provider closed")
}

func (p *blockedProvider) Close() {
	select {
	case <-p.done:
	default:
		close(p.done)
	}
}

// pollsWithin reports how many times the provider was polled over d of a
// synctest bubble's time, counting the polls due at its last instant.
func (p *blockedProvider) pollsWithin(d time.Duration) int64 {
	synctest.Wait()
	before := p.calls.Load()
	time.Sleep(d)
	synctest.Wait()
	return p.calls.Load() - before
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// readySession is a DAVE session that reports ready, so an audio sender polls
// its provider every tick.
type readySession struct{ godave.Session }

func (readySession) SetChannelID(godave.ChannelID) {}
func (readySession) Ready() bool                   { return true }
func (readySession) Close() error                  { return nil }

// Production, 2026-09-07: one speaker bot logged "error while reading opus
// frame" at 50 lines/second for 2h50m after its voice connection was torn
// down. disgo's sender logs a provider error without leaving its 20 ms loop, so
// once teardown closes the provider, a sender that outlives its conn polls it
// every tick. Both ways a conn ends must stop it: our Leave, and Discord
// disconnecting the bot, after which disgo removes the conn by itself and
// Leave finds nothing to close.
func TestAudioSenderStopsWithItsConn(t *testing.T) {
	cases := []struct {
		name string
		end  func(vm voice.Manager, guildID, botID snowflake.ID)
	}{
		{name: "left", end: func(vm voice.Manager, guildID, _ snowflake.ID) {
			NewGuildVoice(vm, snowflake.ID(303)).Leave(context.Background(), guildID)
		}},
		{name: "disconnected by Discord", end: func(vm voice.Manager, guildID, botID snowflake.ID) {
			disconnectByDiscord(vm, guildID, botID, snowflake.ID(303))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				const guildID, botID = snowflake.ID(301), snowflake.ID(302)
				vm := newVoiceManager(botID, sessionOf(readySession{}), withConnectedGateway())
				p := newBlockedProvider()
				vm.CreateConn(guildID).SetOpusFrameProvider(p)
				t.Cleanup(func() { time.Sleep(frameTime) })

				// Teardown closes the provider, as manager.VoiceConnSetup.Apply's cleanup does.
				p.Close()
				const window = 200 * time.Millisecond
				if spun, want := p.pollsWithin(window), int64(window/frameTime); spun != want {
					t.Fatalf("precondition failed: sender polled a closed provider %d times in %v, want %d (one per frame)",
						spun, window, want)
				}

				tc.end(vm, guildID, botID)
				if vm.GetConn(guildID) != nil {
					t.Fatal("precondition failed: the conn is still there")
				}
				if got := p.pollsWithin(window); got != 0 {
					t.Fatalf("the audio sender polled its closed provider %d times in %v after its conn ended: "+
						"it outlived the conn and logs an ERROR every tick", got, window)
				}
			})
		})
	}
}

// A join that times out leaves a conn whose voice gateway never connected.
// disgo stops the conn's audio sender and receiver from Leave, holding the
// conn's state lock, so any wait in their Close holds up the teardown and
// every voice-state update for that conn.
func TestLeaveDoesNotWaitOnAConnThatNeverConnected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const guildID, channelID = snowflake.ID(311), snowflake.ID(312)
		vm := newVoiceManager(snowflake.ID(313), sessionOf(readySession{}))
		conn := vm.CreateConn(guildID)
		conn.SetOpusFrameProvider(newBlockedProvider())
		conn.SetOpusFrameReceiver(discardReceiver{})
		synctest.Wait()
		t.Cleanup(func() { time.Sleep(frameTime) })

		start := time.Now()
		NewGuildVoice(vm, channelID).Leave(context.Background(), guildID)
		if took := time.Since(start); took != 0 {
			t.Fatalf("leaving a conn whose voice gateway never connected took %v, want no wait: "+
				"teardown blocks on an audio sender or receiver that never started", took)
		}
	})
}
