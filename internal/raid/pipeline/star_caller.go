package pipeline

import (
	"context"
	"fmt"
	"time"

	"github.com/disgoorg/snowflake/v2"
	hraban "github.com/hraban/opus"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/opus"
	"github.com/sealbro/go-discord-caller/internal/raid/router"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// StarCallerPipeline handles RaidModeOneManyGuildCaller. Star topology with
// the owner channel as the hub:
//
//   - Owner source → in copy mode raw Opus directly to every speaker chOut
//     and the ally broadcast; in mix mode a decoded frame per caller to the
//     relay mixer, whose output goes to every speaker chOut and to the ally
//     broadcast.
//   - Speaker source → decoded frame into the hub mixer (whose sink writes the
//     mix into ChOwnerOut for owner playback). Speakers are NOT broadcast to
//     ally guests — only owner/caller audio crosses the relay.
//
// Replaces starPipeline. Like the other host pipelines the channel mixers
// (hub + relay) are created up front and started paused; the router decides
// per-source mode based on caller counts.
//
// Mode semantics for star differ from OneCaller / GuildCaller in two ways:
//   - There are no per-speaker mixers: the relay mixer doubles as the mix
//     every speaker plays.
//   - Speakers do not include an OpusCallback for ally in copy mode — ally
//     receives only what crosses the relay mixer, which only the owner feeds.
type StarCallerPipeline struct{}

func (StarCallerPipeline) Build(ctx context.Context, p Params) (*guild.Session, func(), error) {
	bots := p.outputBots()
	srcEntries := BuildSources(p.OwnerBotID, p.OV.ChannelID(), p.OwnerHandle, p.Setup.Joined)
	destinations := BuildDestinations(p.Setup.Joined)
	// Partition destinations: owner hub is the only mixer-driven destination.
	// Every other channel is a mixer-less destination of the owner source: copy
	// mode writes raw Opus into the ones with a listener, and in mix mode the
	// relay mixer's output reaches all of them through speakerOuts.
	var ownerDests []*DestChannel
	var speakerOuts []chan<- []byte
	var speakerSlots []*router.DestSlot
	for _, dest := range destinations {
		if dest.ChannelID == p.OV.ChannelID() {
			ownerDests = append(ownerDests, dest)
		} else {
			speakerOuts = append(speakerOuts, dest.Outs...)
			speakerSlots = append(speakerSlots, &router.DestSlot{ChannelID: dest.ChannelID, ChOuts: dest.Outs})
		}
	}
	if p.ChOwnerOut != nil {
		ownerDests = append(ownerDests, &DestChannel{
			ChannelID: p.OV.ChannelID(),
			Outs:      []chan<- []byte{p.ChOwnerOut},
		})
	}

	hubMixer, err := opus.NewMixer(p.GM.OpusMetrics(), p.MixerBitrate.option(p.OV.ChannelID()))
	if err != nil {
		return nil, nil, fmt.Errorf("create hub mixer: %w", err)
	}
	// The relay mix is also what every speaker channel plays.
	speakerChannels := make([]snowflake.ID, len(speakerSlots))
	for i, slot := range speakerSlots {
		speakerChannels[i] = slot.ChannelID
	}
	relayMixer, err := opus.NewMixer(p.GM.OpusMetrics(), p.MixerBitrate.option(speakerChannels...))
	if err != nil {
		return nil, nil, fmt.Errorf("create relay mixer: %w", err)
	}

	// Collect hub ChOuts. After partitioning above, every ownerDests entry is
	// at the owner channel — concatenate their outs as the hub router.DestSlot's
	// ChOuts (the mixer's sink writes the mix into them).
	var hubChOuts []chan<- []byte
	for _, d := range ownerDests {
		hubChOuts = append(hubChOuts, d.Outs...)
	}
	// Guest audio enters at the hub mixer only (see start()), so the hub is the
	// one destination that needs a RelayFeed predicate to stay unpaused while
	// the local guild is quiet.
	var relayFeed func() bool
	if p.Mode.AllowGuestCapture() {
		relayFeed = RelayFeedFor(p.AllySession, p.GuildID)
	}
	hubSlot := &router.DestSlot{
		ChannelID: p.OV.ChannelID(),
		Mixer:     hubMixer,
		ChOuts:    hubChOuts,
		RelayFeed: relayFeed,
	}
	relaySlot := &router.DestSlot{ChannelID: RelayDestID, Mixer: relayMixer}
	dests := append([]*router.DestSlot{hubSlot, relaySlot}, speakerSlots...)

	// Per-source slots. Owner feeds relay plus the speaker channels (raw
	// copy-mode Opus, or the relay mix). Speakers feed hub only (no ally
	// relay).
	sourceSlots := make([]*router.SourceSlot, 0, len(srcEntries))
	for _, e := range srcEntries {
		slot := &router.SourceSlot{
			ID:        e.ID,
			ChannelID: e.ChannelID,
			Handle:    e.Handle,
		}
		if e.ChannelID == p.OV.ChannelID() {
			slot.Feeds = append([]*router.DestSlot{relaySlot}, speakerSlots...)
			relaySlot.Sources = append(relaySlot.Sources, slot)
			for _, d := range speakerSlots {
				d.Sources = append(d.Sources, slot)
			}
			guildID := p.GuildID
			allySession := p.AllySession
			slot.BuildInstall = routerInstallBuilder(installBuildOpts{
				src:        slot,
				dropDirect: bots.Dropper(p.GM, telemetry.DropPathDirect),
				dropMixer:  p.GM.Drop(telemetry.DropPathMixer),
				allyBroadcast: func(pkt []byte) {
					allySession.BroadcastFromGuild(guildID, pkt)
				},
			})
		} else {
			slot.Feeds = []*router.DestSlot{hubSlot}
			hubSlot.Sources = append(hubSlot.Sources, slot)
			slot.BuildInstall = routerInstallBuilder(installBuildOpts{
				src:       slot,
				dropMixer: p.GM.Drop(telemetry.DropPathMixer),
				// allyBroadcast nil: star speakers do NOT participate in the
				// ally broadcast — only the owner's voice crosses the relay.
			})
		}
		sourceSlots = append(sourceSlots, slot)
	}

	gm := p.GM
	r := router.New(p.GuildID, p.AllowFilter.RoleID(), p.VoiceProbe, sourceSlots, dests).
		WithTransitionRecorder(func(from, to router.RouteMode) {
			gm.RouteTransition(from.String(), to.String())
		})
	p.Setup.WatchCapture(sourceSlots)

	mixerPausers := map[snowflake.ID]guild.MixerPauser{
		p.OV.ChannelID(): hubMixer,
		RelayDestID:      relayMixer,
	}

	speakerCleanup := p.Setup.SpeakerCleanup
	var relayInputs hostRelayInputs
	session := &guild.Session{
		GuildID: p.GuildID,
		Cancel:  p.CancelFunc,
		Cleanup: func() {
			r.Close()
			relayInputs.close(p.AllySession, p.GuildID)
			speakerCleanup()
		},
		AllyCode:      p.AllyCode,
		Speakers:      p.Setup.Speakers,
		ChannelMixers: mixerPausers,
		AllowFilter:   p.AllowFilter,
		AutoRouter:    r,
	}

	start := func() {
		if p.Mode.AllowGuestCapture() {
			// Guest broadcasts enter at the hub mixer only — speakers don't
			// receive guest audio in star mode.
			channelMixers := map[snowflake.ID]*opus.Mixer{p.OV.ChannelID(): hubMixer}
			relayInputs.register(func() *relayBridge {
				return registerRelayInputs(p.GM, p.AllySession, ownerDests, channelMixers, hraban.NewDecoder)
			})
		}
		WatchRelayMembership(p.AllySession, p.GuildID, r, true)
		channelMixers := map[snowflake.ID]*opus.Mixer{p.OV.ChannelID(): hubMixer}
		StartChannelMixers(ctx, p.GM, ownerDests, channelMixers, relayFeed, bots)
		StartRelayBroadcast(ctx, p.GM, relayMixer, p.AllySession, speakerOuts, bots, p.OwnerCleanup, string(p.Mode))
		r.Recompute()
		r.ScheduleRecompute(500 * time.Millisecond)
	}
	return session, start, nil
}
