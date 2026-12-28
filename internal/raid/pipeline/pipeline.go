package pipeline

import (
	"context"

	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/opus"
	"github.com/sealbro/go-discord-caller/internal/pool"
	"github.com/sealbro/go-discord-caller/internal/raid/router"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// AllowSource is the session's capture filter. The router takes its caller
// role from it rather than from a separate parameter, so the router cannot
// route on one role while the receivers filter on another. The manager's
// *AllowFilter satisfies it; pipeline tests provide a stub.
type AllowSource = guild.CaptureFilter

// Metrics is what a raid's audio records about itself. Satisfied by
// telemetry.GuildMetrics.
type Metrics interface {
	GuildID() snowflake.ID
	OpusMetrics() telemetry.OpusRecorder
	Drop(path telemetry.DropPath) func()
	DropFor(path telemetry.DropPath, botID snowflake.ID) func()
	RouteTransition(from, to string)
	SessionStopped(mode string)
}

var _ Metrics = telemetry.GuildMetrics{}

// MixerBitrate returns the encoder bitrate for a mixer whose output plays in
// channelIDs; no IDs means a mixer that only feeds the relay to other guilds.
// The manager answers from the channels' Discord bitrates under the operator's
// cap.
type MixerBitrate func(channelIDs ...snowflake.ID) int

// option returns the mixer option for channelIDs. A nil MixerBitrate (tests)
// leaves the mixer at its default.
func (b MixerBitrate) option(channelIDs ...snowflake.ID) opus.MixerOption {
	if b == nil {
		return opus.WithBitrate(opus.DefaultBitrate)
	}
	return opus.WithBitrate(b(channelIDs...))
}

// Params holds all inputs the three host pipeline topologies need.
// Built once by manager.Service.StartVoiceRaid after the common owner/speaker setup;
// passed verbatim to HostPipeline.Build.
type Params struct {
	GuildID      snowflake.ID
	OwnerBotID   snowflake.ID
	CancelFunc   context.CancelFunc
	Mode         guild.RaidMode
	AllyCode     ally.Code
	AllySession  ally.Relay
	Setup        *Setup
	OwnerHandle  *opus.FanoutHandle // owner FanoutHandle; non-nil when owner capture is enabled
	ChOwnerOut   chan []byte        // owner playback channel; nil for direct passthrough (RaidModeOneCaller)
	OwnerCleanup func()             // closes owner provider/receiver; called on teardown or build error
	OV           pool.GuildVoice
	GM           Metrics
	AllowFilter  AllowSource
	VoiceProbe   router.VoiceProbe // production: *manager.cacheVoiceProbe
	MixerBitrate MixerBitrate
}

// GuestParams holds all inputs the three guest pipeline topologies need.
// Built once by manager.Service.JoinSession after the common owner/speaker setup.
type GuestParams struct {
	GuestGuildID   snowflake.ID
	OwnerBotID     snowflake.ID
	OwnerChannelID snowflake.ID // zero when owner bot could not join
	CancelFunc     context.CancelFunc
	Code           ally.Code
	GuestMode      guild.RaidMode
	AllySession    ally.Relay
	Setup          *Setup
	OwnerChOut     chan []byte
	OwnerHandle    *opus.FanoutHandle // non-nil iff the guest owner bot has an inline-capture VoiceReceiver wired up
	GuestGM        Metrics
	AllowFilter    AllowSource
	VoiceProbe     router.VoiceProbe
	MixerBitrate   MixerBitrate
}

// HostPipeline builds the audio wiring for one host topology and returns the
// session to commit plus a start func to call after commitSession. start()
// is responsible for spawning mixer goroutines and seeding initial pause
// state via the router's Recompute.
//
// Lifecycle contract: if Build returns a non-nil start, the caller MUST
// invoke start exactly once before session.Cleanup, or the owner voice
// connection leaks — host pipelines wire OwnerCleanup into the relay
// mixer's deferred EndSession, which only fires after the start-spawned
// goroutine actually runs.
//
// On failure it returns a non-nil error; the caller is responsible for cleaning up
// speakers, the owner voice connection, and the ally session.
type HostPipeline interface {
	Build(ctx context.Context, p Params) (*guild.Session, func(), error)
}

// GuestPipeline builds the audio wiring for one guest topology and returns
// the session, a start func to call after commitSession, a cleanup func to
// call on teardown, and an error.
//
// Lifecycle contract: if Build returns success, the caller MUST invoke
// start before session.Cleanup and MUST invoke cleanup during teardown.
// cleanup closes any relay-input channels allocated inside start; calling
// session.Cleanup without cleanup leaks those channels.
//
// On failure the caller is responsible for running speaker/owner cleanup and
// removing the guest from the session registry.
type GuestPipeline interface {
	Build(ctx context.Context, p GuestParams) (session *guild.Session, start func(), cleanup func(), err error)
}

// HostFor returns the correct host pipeline implementation for mode.
//
// All three host modes run through the always-on mixer graph + auto router
// (OneCallerPipeline / GuildCallerPipeline / StarCallerPipeline).
func HostFor(mode guild.RaidMode) HostPipeline {
	switch {
	case mode.IsDirectPassthrough():
		return OneCallerPipeline{}
	case mode.IsStarTopology():
		return StarCallerPipeline{}
	default:
		return GuildCallerPipeline{}
	}
}

// GuestFor returns the correct guest pipeline implementation for mode.
func GuestFor(mode guild.RaidMode) GuestPipeline {
	switch {
	case !mode.WithCapture():
		return GuestListenerPipeline{}
	case mode.IsStarTopology():
		return GuestStarCallerPipeline{}
	default:
		return GuestCallerPipeline{}
	}
}

// outputBots maps every output queue of the session, the owner's included, to
// the bot that drains it.
func (p Params) outputBots() OutputBots {
	bots := SpeakerOutputs(p.Setup.Joined)
	if p.ChOwnerOut != nil {
		bots[p.ChOwnerOut] = p.OwnerBotID
	}
	return bots
}

// outputBots maps every output queue of the session, the owner's included, to
// the bot that drains it.
func (p GuestParams) outputBots() OutputBots {
	bots := SpeakerOutputs(p.Setup.Joined)
	if p.OwnerChOut != nil {
		bots[p.OwnerChOut] = p.OwnerBotID
	}
	return bots
}

// heard reports whether anyone is in the voice channel an output queue plays
// into. A bot alone in its channel is heard by nobody, and Discord never makes
// its DAVE session ready, so every frame queued for it is thrown away. A queue
// this guild does not know is always heard.
func (p GuestParams) heard() func(out chan<- []byte) bool {
	channels := make(map[chan<- []byte]snowflake.ID, len(p.Setup.Joined)+1)
	for _, r := range p.Setup.Joined {
		channels[r.ChOut] = r.GV.ChannelID()
	}
	if p.OwnerChOut != nil {
		channels[p.OwnerChOut] = p.OwnerChannelID
	}
	return func(out chan<- []byte) bool {
		channelID, ok := channels[out]
		return !ok || p.VoiceProbe.HasListeners(channelID)
	}
}

// listenerOutputs pairs each queue with whether it is heard, for AddListener.
func (p GuestParams) listenerOutputs(outs []chan<- []byte) []ally.Output {
	heard := p.heard()
	listeners := make([]ally.Output, len(outs))
	for i, out := range outs {
		listeners[i] = ally.Output{Ch: out, Heard: func() bool { return heard(out) }}
	}
	return listeners
}

// localChannelIDs lists every voice channel of the guest guild that plays the
// session's audio.
func (p GuestParams) localChannelIDs() []snowflake.ID {
	ids := make([]snowflake.ID, 0, len(p.Setup.Joined)+1)
	for _, r := range p.Setup.Joined {
		ids = append(ids, r.GV.ChannelID())
	}
	if p.OwnerChOut != nil {
		ids = append(ids, p.OwnerChannelID)
	}
	return ids
}
