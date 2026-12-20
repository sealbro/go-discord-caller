package pool

import (
	"context"
	"log/slog"
	"sync"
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
type staleConnDiscord struct {
	botID snowflake.ID
	vm    voice.Manager

	mu      sync.Mutex
	channel snowflake.ID
	leaves  []time.Time
}

func (d *staleConnDiscord) updateVoiceState(_ context.Context, guildID snowflake.ID, channelID *snowflake.ID, _, _ bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if channelID == nil {
		d.channel = 0
		d.leaves = append(d.leaves, time.Now())
		return nil
	}
	if d.channel == *channelID {
		return nil
	}
	d.channel = *channelID
	go func() {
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
}

func newInstantGateway(_ godave.Session, onMessage voice.EventHandlerFunc, onClose voice.CloseHandlerFunc, _ ...voice.GatewayConfigOpt) voice.Gateway {
	return &instantGateway{onMessage: onMessage, onClose: onClose}
}

func (g *instantGateway) Open(context.Context, voice.State) error {
	g.onMessage(g, voice.OpcodeSessionDescription, 0, voice.GatewayMessageDataSessionDescription{
		Mode:      voice.EncryptionModeAEADXChaCha20Poly1305RTPSize,
		SecretKey: make([]byte, 32),
	})
	return nil
}

func (g *instantGateway) Close() {}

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
					SafeAudioSenderOpt(), VoiceConnOpt(),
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
