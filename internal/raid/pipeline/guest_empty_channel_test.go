package pipeline

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/opus"
)

// A guest bot alone in its channel plays to no one, and its DAVE session never
// becomes ready there, so every frame the host sends it is queued and thrown
// away. The guest must hand the host's audio only to the bots whose channel has
// a listener, and start again as soon as somebody joins. An ally caller guest
// is left out: its channel mixers are already paused by the router.
func TestGuestSkipsChannelsWithoutListeners(t *testing.T) {
	cases := []struct {
		name      string
		hostMode  guild.RaidMode
		guestMode guild.RaidMode
		build     GuestPipeline
	}{
		{"listener, host stream played raw", guild.RaidModeOneCaller, guild.RaidModeAllyListener, GuestListenerPipeline{}},
		{"listener, host shares its mix", guild.RaidModeGuildCaller, guild.RaidModeAllyListener, GuestListenerPipeline{}},
		{"star ally caller", guild.RaidModeGuildCaller, guild.RaidModeOneManyAllyCaller, GuestStarCallerPipeline{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				testGuestSkipsChannelsWithoutListeners(t, c.hostMode, c.guestMode, c.build)
			})
		})
	}
}

func testGuestSkipsChannelsWithoutListeners(t *testing.T, hostMode, guestMode guild.RaidMode, build GuestPipeline) {
	const frame = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fx := guestFx()
	p := buildGuestParams(t, ctx, fx, hostMode, guestMode)
	heardChannel, emptyChannel := fx.speakerChIDs[0], fx.speakerChIDs[1]
	probe := &listenerProbe{listening: map[snowflake.ID]bool{heardChannel: true}}
	p.VoiceProbe = probe

	queues := make([]chan []byte, len(p.Setup.Joined))
	for i := range p.Setup.Joined {
		queues[i] = make(chan []byte, opus.AudioChanBuf)
		p.Setup.Joined[i].ChOut = queues[i]
		p.Setup.Outs[i] = queues[i]
	}

	_, start, cleanup, err := build.Build(ctx, p)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	start()
	t.Cleanup(func() {
		p.AllySession.RemoveGuild(fx.guestGuildID)
		cleanup()
	})
	heard := countPackets(ctx, queues[0])
	empty := countPackets(ctx, queues[1])
	var owner *atomic.Int64
	if p.OwnerChOut != nil {
		owner = countPackets(ctx, p.OwnerChOut)
	}

	host := tonePackets(t, 140, 100)
	talk := func(packets [][]byte) {
		for _, pkt := range packets {
			p.AllySession.BroadcastFromGuild(fx.hostGuildID, opus.CopyOpusFrame(pkt))
			time.Sleep(frame)
			synctest.Wait()
		}
		time.Sleep(5 * frame)
		synctest.Wait()
	}

	talk(host[:50])
	if heard.Load() == 0 {
		t.Fatalf("the speaker in channel %d, which has a listener, was handed nothing", heardChannel)
	}
	if n := empty.Load(); n != 0 {
		t.Errorf("the speaker in empty channel %d was handed %d frames, want 0", emptyChannel, n)
	}
	if owner != nil {
		if n := owner.Load(); n != 0 {
			t.Errorf("the owner bot in empty channel %d was handed %d frames, want 0", fx.ownerChannelID, n)
		}
	}

	probe.setListening(emptyChannel, true)
	talk(host[50:])
	if empty.Load() == 0 {
		t.Errorf("the speaker in channel %d was handed nothing after a listener joined it", emptyChannel)
	}
}
