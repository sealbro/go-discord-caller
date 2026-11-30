package pipeline

import (
	"sync"
	"testing"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/manager/router"
	"github.com/sealbro/go-discord-caller/internal/opus"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

const (
	listenOwnerChannel = snowflake.ID(8401)
	listenHeardChannel = snowflake.ID(8402)
	listenEmptyChannel = snowflake.ID(8403)
	listenHeardBot     = snowflake.ID(8411)
	listenEmptyBot     = snowflake.ID(8412)
	listenCaller       = snowflake.ID(8421)
)

// listenerProbe puts one caller in the owner channel and lets the test choose
// which destination channels hold a listener.
type listenerProbe struct {
	mu        sync.Mutex
	listening map[snowflake.ID]bool
}

func (p *listenerProbe) EnumerateCallers(channelID, _ snowflake.ID) []snowflake.ID {
	if channelID == listenOwnerChannel {
		return []snowflake.ID{listenCaller}
	}
	return nil
}

func (p *listenerProbe) HasListeners(channelID snowflake.ID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.listening[channelID]
}

func (p *listenerProbe) setListening(channelID snowflake.ID, listening bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.listening[channelID] = listening
}

// A speaker whose channel has nobody in it plays to no one, and one whose
// channel was deleted mid-raid has left voice and reads nothing: copy mode
// must not hand either of them frames, or every frame is counted as a direct
// drop for as long as the raid runs. Once a listener joins, the channel gets
// audio again.
func TestCopyModeSkipsChannelsWithoutListeners(t *testing.T) {
	gm, reader := dropMetrics(t)

	heard := make(chan []byte, opus.AudioChanBuf)
	empty := make(chan []byte, opus.AudioChanBuf)
	bots := OutputBots{heard: listenHeardBot, empty: listenEmptyBot}

	src := &router.SourceSlot{ID: listenCaller, ChannelID: listenOwnerChannel, Handle: opus.NewFanoutHandle()}
	dests := []*router.DestSlot{
		{ChannelID: listenHeardChannel, ChOuts: []chan<- []byte{heard}, Sources: []*router.SourceSlot{src}},
		{ChannelID: listenEmptyChannel, ChOuts: []chan<- []byte{empty}, Sources: []*router.SourceSlot{src}},
		{ChannelID: RelayDestID, Sources: []*router.SourceSlot{src}},
	}
	src.Feeds = dests
	src.BuildInstall = routerInstallBuilder(installBuildOpts{
		src:           src,
		dropDirect:    bots.Dropper(gm, telemetry.DropPathDirect),
		allyBroadcast: opus.PutEncodedFrame,
	})

	probe := &listenerProbe{listening: map[snowflake.ID]bool{listenHeardChannel: true}}
	r := router.New(dropsGuildID, 0, probe, []*router.SourceSlot{src}, dests)
	t.Cleanup(r.Close)
	r.Recompute()

	receiver := opus.NewVoiceReceiver(0, nil, gm.Opus, src.Handle)
	speak := func(frames int) {
		t.Helper()
		for range frames {
			if err := receiver.ReceiveOpusFrame(listenCaller, &voice.Packet{Opus: []byte{0xFC, 1, 2}}); err != nil {
				t.Fatalf("ReceiveOpusFrame: %v", err)
			}
		}
	}

	speak(opus.AudioChanBuf + 2)
	if got := len(empty); got != 0 {
		t.Errorf("speaker in a channel with no listener was handed %d frames, want 0", got)
	}
	if got := dropsByBot(t, reader, telemetry.DropPathDirect)[listenEmptyBot.String()]; got != 0 {
		t.Errorf("direct drops for the speaker in a channel with no listener = %d, want 0", got)
	}
	if got := len(heard); got != opus.AudioChanBuf {
		t.Errorf("speaker in a channel with a listener holds %d frames, want a full queue of %d", got, opus.AudioChanBuf)
	}

	probe.setListening(listenEmptyChannel, true)
	r.Recompute()
	speak(1)
	if got := len(empty); got != 1 {
		t.Errorf("after a listener joined, the speaker's channel got %d frames, want 1", got)
	}
}
