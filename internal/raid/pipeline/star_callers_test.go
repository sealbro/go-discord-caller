package pipeline

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/voice"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/opus"
)

// A star host's speakers each play one stream, so two callers talking at once
// in the owner channel have to reach them mixed into one. Forwarding both raw
// streams puts 100 packets a second into a queue drained at 50 and interleaves
// two encoders on one speaker.
func TestStarSpeakersGetOneStreamWhileOwnerCallersTalk(t *testing.T) {
	for _, callers := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d callers", callers), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testStarSpeakersGetOneStream(t, callers) })
		})
	}
}

func testStarSpeakersGetOneStream(t *testing.T, callerCount int) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fx := hostFx()
	p := buildHostParams(t, ctx, fx, guild.RaidModeOneManyGuildCaller)
	p.VoiceProbe = stubCallerCounter(callerCount)
	speakerOuts := make([]chan []byte, len(p.Setup.Joined))
	for i := range p.Setup.Joined {
		speakerOuts[i] = make(chan []byte, opus.AudioChanBuf)
		p.Setup.Joined[i].ChOut = speakerOuts[i]
		p.Setup.Outs[i] = speakerOuts[i]
	}
	session, start, err := HostFor(guild.RaidModeOneManyGuildCaller).Build(ctx, p)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	start()
	t.Cleanup(func() {
		cancel()
		session.Cleanup()
		p.OwnerHandle.Close()
		for _, r := range p.Setup.Joined {
			r.Handle.Close()
		}
	})

	played := make([]*atomic.Int64, len(speakerOuts))
	for i, out := range speakerOuts {
		played[i] = countPackets(ctx, out)
	}
	owner := opus.NewVoiceReceiver(0, nil, p.GM.OpusMetrics(), p.OwnerHandle)
	callers := stubCallerCounter(callerCount).EnumerateCallers(fx.ownerChannelID, 0)

	const frames = 50
	streams := [][][]byte{tonePackets(t, 140, frames), tonePackets(t, 230, frames)}[:callerCount]
	stepOffTheTickGrid()
	for i := range frames {
		time.Sleep(frameInterval)
		for c, user := range callers {
			if err := owner.ReceiveOpusFrame(user, &voice.Packet{Opus: opus.CopyOpusFrame(streams[c][i])}); err != nil {
				t.Fatalf("ReceiveOpusFrame: %v", err)
			}
		}
		synctest.Wait()
	}
	time.Sleep(5 * frameInterval)
	synctest.Wait()

	for i, n := range played {
		if got := n.Load(); got != frames {
			t.Errorf("speaker %s was handed %d packets for %d ticks of %d owner callers talking, want one stream of %d",
				p.Setup.Joined[i].Speaker.ID, got, frames, callerCount, frames)
		}
	}
}
