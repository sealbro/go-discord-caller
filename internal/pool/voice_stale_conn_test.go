package pool

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave"
	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"
)

// voiceCloseSessionInvalid is the close code a voice server answers a resume
// with when it no longer knows the session; disgo then reopens the whole conn.
const voiceCloseSessionInvalid = 4006

// staleConnDiscord stands in for Discord's main gateway. It assigns a voice
// server when the bot enters a channel, and stays silent when the bot asks for
// the channel it is already in, which leaves disgo's own reopen unanswered.
//
// With echoLeaves, a leave is answered as Discord answers it, with a voice-state
// update without a channel, which reaches the bot after the leave was sent: a
// join sent right after the leave sees the echo first.
type staleConnDiscord struct {
	botID      snowflake.ID
	vm         voice.Manager
	echoLeaves bool

	mu          sync.Mutex
	channel     snowflake.ID
	leaves      []time.Time
	pendingEcho bool
}

func (d *staleConnDiscord) updateVoiceState(_ context.Context, guildID snowflake.ID, channelID *snowflake.ID, _, _ bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if channelID == nil {
		d.channel = 0
		d.leaves = append(d.leaves, time.Now())
		d.pendingEcho = d.echoLeaves
		return nil
	}
	if d.channel == *channelID {
		return nil
	}
	d.channel = *channelID
	echo := d.pendingEcho
	d.pendingEcho = false
	go func() {
		if echo {
			left := gateway.EventVoiceStateUpdate{}
			left.GuildID, left.UserID, left.SessionID = guildID, d.botID, "session"
			d.vm.HandleVoiceStateUpdate(left)
		}
		update := gateway.EventVoiceStateUpdate{}
		update.GuildID, update.UserID, update.ChannelID, update.SessionID = guildID, d.botID, channelID, "session"
		d.vm.HandleVoiceStateUpdate(update)
		endpoint := "voice.invalid"
		d.vm.HandleVoiceServerUpdate(gateway.EventVoiceServerUpdate{GuildID: guildID, Token: "token", Endpoint: &endpoint})
	}()
	return nil
}

func (d *staleConnDiscord) snapshot() (channel snowflake.ID, leaves []time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.channel, append([]time.Time(nil), d.leaves...)
}

// instantGateway completes the voice handshake as soon as it is opened.
type instantGateway struct {
	voice.Gateway
	onMessage voice.EventHandlerFunc
	onClose   voice.CloseHandlerFunc
	status    atomic.Int64
}

func newInstantGateway(_ godave.Session, onMessage voice.EventHandlerFunc, onClose voice.CloseHandlerFunc, _ ...voice.GatewayConfigOpt) voice.Gateway {
	return &instantGateway{onMessage: onMessage, onClose: onClose}
}

func (g *instantGateway) Status() voice.Status { return voice.Status(g.status.Load()) }

func (g *instantGateway) Open(context.Context, voice.State) error {
	g.status.Store(int64(voice.StatusReady))
	g.onMessage(g, voice.OpcodeSessionDescription, 0, voice.GatewayMessageDataSessionDescription{
		Mode:      voice.EncryptionModeAEADXChaCha20Poly1305RTPSize,
		SecretKey: make([]byte, 32),
	})
	return nil
}

func (g *instantGateway) Close() { g.status.Store(int64(voice.StatusDisconnected)) }

func (g *instantGateway) refuseReopen() {
	g.onClose(g, &websocket.CloseError{Code: voiceCloseSessionInvalid})
}

// Production, 2026-12-17/19: every speaker rejoined 5 s after its voice socket
// dropped was out of voice again 30.2 s after the drop, 9 of 9 times. When the
// voice server refuses the reopen, disgo asks Discord for the channel again,
// waits 30 s, and then closes the conn, which sends a leave for the bot. By then
// a rejoin has replaced that conn, so the leave hits the new one.
func TestReplacedConnDoesNotTakeTheBotOutOfVoice(t *testing.T) {
	cases := []struct {
		name       string
		rejoin     bool
		wantLeaves int
		wantInRoom bool
	}{
		{name: "rejoined while disgo reopens", rejoin: true, wantLeaves: 1, wantInRoom: true},
		{name: "never replaced", rejoin: false, wantLeaves: 1, wantInRoom: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const botID, guildID, channelID snowflake.ID = 871, 872, 873
				discord := &staleConnDiscord{botID: botID}
				discord.vm = voice.NewManager(discord.updateVoiceState, botID,
					AudioSenderOpt(), VoiceConnOpt(),
					voice.WithLogger(slog.New(slog.DiscardHandler)),
					voice.WithConnConfigOpts(voice.WithConnGatewayCreateFunc(newInstantGateway)),
				)
				gv := NewGuildVoice(discord.vm, channelID).ForBot(botID)
				first, err := gv.Join(t.Context(), guildID)
				if err != nil {
					t.Fatalf("join: %v", err)
				}

				dropped := time.Now()
				go first.Gateway().(*instantGateway).refuseReopen()

				if tc.rejoin {
					time.Sleep(5 * time.Second)
					gv.Leave(t.Context(), guildID)
					if _, err := gv.Join(t.Context(), guildID); err != nil {
						t.Fatalf("rejoin: %v", err)
					}
				}
				time.Sleep(time.Minute)
				synctest.Wait()

				channel, leaves := discord.snapshot()
				var at []time.Duration
				for _, l := range leaves {
					at = append(at, l.Sub(dropped))
				}
				if inRoom := channel == channelID; inRoom != tc.wantInRoom || len(leaves) != tc.wantLeaves {
					t.Errorf("a minute after the drop: in channel = %v, leaves sent at %v after the drop; want in channel = %v after %d leave(s)",
						inRoom, at, tc.wantInRoom, tc.wantLeaves)
				}
			})
		})
	}
}

// Discord answers a leave with a voice-state update without a channel, and a
// rejoin sent right after the leave — a reconnect, the retry of a hung join —
// creates the new conn before that echo arrives. The echo belongs to the conn
// that left: since disgo v0.21.0 a conn removes itself on such an update, so
// one that took the echo for its own would never connect.
func TestRejoinRightAfterLeaveConnects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const botID, guildID, channelID snowflake.ID = 881, 882, 883
		discord := &staleConnDiscord{botID: botID, echoLeaves: true}
		discord.vm = voice.NewManager(discord.updateVoiceState, botID,
			AudioSenderOpt(), VoiceConnOpt(),
			voice.WithLogger(slog.New(slog.DiscardHandler)),
			voice.WithConnConfigOpts(voice.WithConnGatewayCreateFunc(newInstantGateway)),
		)
		gv := NewGuildVoice(discord.vm, channelID).ForBot(botID)
		if _, err := gv.Join(t.Context(), guildID); err != nil {
			t.Fatalf("join: %v", err)
		}

		gv.Leave(t.Context(), guildID)
		start := time.Now()
		if _, err := gv.open(t.Context(), guildID, voiceJoinFirstTimeout); err != nil {
			t.Fatalf("a join sent right after a leave failed after %v (%v): the echo of the leave closed the new conn",
				time.Since(start), err)
		}
		if discord.vm.GetConn(guildID) == nil {
			t.Fatal("the new conn is gone after the join: the echo of the leave removed it")
		}
		gv.Leave(t.Context(), guildID)
		synctest.Wait()
	})
}
