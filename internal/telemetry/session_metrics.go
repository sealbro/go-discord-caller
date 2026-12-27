package telemetry

import (
	"context"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// SessionMetrics tracks voice raid session lifecycle and fanout health.
type SessionMetrics struct {
	meter            metric.Meter // retained for RegisterPriorityMode
	starts           *quietInstrument
	stops            *quietInstrument
	speakers         *quietInstrument
	mode             *quietInstrument
	dropped          *quietInstrument
	routeTransitions *quietInstrument
	priorityCheck    *quietInstrument
	priorityMode     metric.Int64ObservableGauge
	botJoin          metric.Float64Histogram
	botRejoin        metric.Float64Histogram
}

func (s *SessionMetrics) init(meter metric.Meter, tail *quietTail) (err error) {
	s.meter = meter
	if s.priorityMode, err = meter.Int64ObservableGauge("gdc.session.priority_mode",
		metric.WithDescription("1 while a guild's running raid is in priority mode, 0 while it runs without; absent when no raid runs. Labels: guild_id."),
	); err != nil {
		return
	}
	if s.starts, err = newQuietCounter(meter, tail, "gdc.voice.session.start.total",
		"Voice raid starts. Labels: guild_id. Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	if s.stops, err = newQuietCounter(meter, tail, "gdc.voice.session.stop.total",
		"Voice raid stops. Labels: guild_id. Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	if s.speakers, err = newQuietGauge(meter, tail, "gdc.session.speakers",
		"Number of speakers (pool speaker bots plus the owner bot, if it joined) in the active voice raid session. Labels: guild_id. 0 is sent only for the counter tail after a raid ends.",
	); err != nil {
		return
	}
	if s.mode, err = newQuietGauge(meter, tail, "gdc.session.mode",
		"1 while a guild's active voice raid session is using the labelled mode, 0 once that session ends, sent only for the counter tail. Summed over mode it is the guild's active session count. Labels: guild_id, mode.",
	); err != nil {
		return
	}
	if s.dropped, err = newQuietCounter(meter, tail, "gdc.fanout.frames.dropped.total",
		"Opus frames dropped due to full channels in the fanout/relay pipeline. Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	if s.routeTransitions, err = newQuietCounter(meter, tail, "gdc.session.route_transitions.total",
		"Auto-router source-mode transitions (off/copy/mix). Labels include the from/to mode names. Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	if s.priorityCheck, err = newQuietCounter(meter, tail, "gdc.session.priority_check.total",
		"Raid setups, labelled by whether the capture role has the Priority Speaker permission and whether priority mode is on. Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	if s.botJoin, err = meter.Float64Histogram("gdc.voice.bot.join.duration",
		metric.WithDescription("Time from the start of a raid until a bot is in its voice channel, or until its join gave up. Labels: guild_id, bot_kind (owner, speaker), outcome (joined, failed)."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(1, 3, 5, 10, 15),
	); err != nil {
		return
	}
	if s.botRejoin, err = meter.Float64Histogram("gdc.voice.rejoin.duration",
		metric.WithDescription("Time a bot took to rejoin its bound channel during a raid, from the moment the rejoin started; the sample count is the number of rejoins. Labels: guild_id, bot_id, reason (left_voice, moved, encrypt_stall, fresh_gateway, voice_lost), outcome (rejoined, failed, abandoned when the raid ended or the bot or channel went away first)."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(1, 3, 5, 10, 15, 30),
	); err != nil {
		return
	}
	return nil
}

// BotRejoined records one rejoin of botID to its bound channel in guildID.
func (s *SessionMetrics) BotRejoined(guildID, botID snowflake.ID, reason, outcome string, took time.Duration) {
	s.botRejoin.Record(context.Background(), took.Seconds(), metric.WithAttributes(
		attribute.String("guild_id", guildID.String()),
		attribute.String("bot_id", botID.String()),
		attribute.String("reason", reason),
		attribute.String("outcome", outcome),
	))
}

// SessionStarted records the start of a voice raid: increments the start total,
// sets the speaker gauge for guildID, and flags mode as the session's active
// mode.
func (s *SessionMetrics) SessionStarted(_ context.Context, guildID snowflake.ID, speakerCount int, mode string) {
	guild := attribute.String("guild_id", guildID.String())
	s.starts.of(guild).add(1)
	s.speakers.of(guild).set(int64(speakerCount))
	s.mode.of(guild, attribute.String("mode", mode)).set(1)
}

// SessionStopped records the end of a voice raid: resets speaker gauge to 0,
// clears the mode gauge for mode (the mode the ending session was started
// with), and increments the stop total.
func (s *SessionMetrics) SessionStopped(_ context.Context, guildID snowflake.ID, mode string) {
	guild := attribute.String("guild_id", guildID.String())
	s.speakers.of(guild).set(0)
	s.stops.of(guild).add(1)
	s.mode.of(guild, attribute.String("mode", mode)).set(0)
}

// BotJoined records how long a bot took, from the start of the raid, to get
// into its voice channel; a non-nil err records the join as failed.
func (s *SessionMetrics) BotJoined(guildID snowflake.ID, kind string, took time.Duration, err error) {
	outcome := "joined"
	if err != nil {
		outcome = "failed"
	}
	s.botJoin.Record(context.Background(), took.Seconds(), metric.WithAttributes(
		attribute.String("guild_id", guildID.String()),
		attribute.String("bot_kind", kind),
		attribute.String("outcome", outcome),
	))
}

// RouteTransition records one source-mode transition (off/copy/mix) for
// guildID, labelled with the from/to mode names. Call once per source per
// install swap in the auto-router. context.Background() is used (rather than
// the session ctx) so a fast-following session-cancel does not drop the
// last transition record.
func (s *SessionMetrics) RouteTransition(_ context.Context, guildID snowflake.ID, from, to string) {
	s.routeTransitions.of(
		attribute.String("guild_id", guildID.String()),
		attribute.String("from", from),
		attribute.String("to", to),
	).add(1)
}

// Whether the capture role holds the Priority Speaker permission, as seen when
// a raid is set up.
const (
	RolePriorityYes     = "yes"
	RolePriorityNo      = "no"
	RolePriorityUnknown = "unknown" // the role is not in the cache
)

// CapturePriorityChecked records, once per raid setup, whether guildID's
// capture role has the Priority Speaker permission (one of the RolePriority*
// values) and whether priority mode is on.
func (s *SessionMetrics) CapturePriorityChecked(_ context.Context, guildID snowflake.ID, rolePriority string, priorityMode bool) {
	s.priorityCheck.of(
		attribute.String("guild_id", guildID.String()),
		attribute.String("role_priority_speaker", rolePriority),
		attribute.Bool("priority_mode", priorityMode),
	).add(1)
}

// DropPath identifies the pipeline stage where an Opus frame was dropped.
type DropPath string

const (
	DropPathMixer        DropPath = "mixer"
	DropPathDirect       DropPath = "direct"
	DropPathChannelMixer DropPath = "channel_mixer"
	DropPathRelayBridge  DropPath = "relay_bridge"
	DropPathProvider     DropPath = "provider"
	DropPathReceiver     DropPath = "receiver"
)

// FrameDropper pre-computes the metric attributes for guildID+path and returns
// a zero-argument function that records one dropped frame.
// Call once before a hot loop and invoke the returned func on each drop — this
// avoids per-frame attribute allocations on the hot path.
// context.Background() is used deliberately: counter increments are fire-and-forget
// and must not be tied to the session span (which may be cancelled before the
// goroutine exits, causing exporters to silently drop the metric).
func (s *SessionMetrics) FrameDropper(_ context.Context, guildID snowflake.ID, path DropPath) func() {
	series := s.dropped.of(
		attribute.String("guild_id", guildID.String()),
		attribute.String("path", string(path)),
	)
	return func() { series.add(1) }
}

// SpeakerFrameDropper is FrameDropper for a drop on one speaker bot's output
// queue. The bot_id label tells one stuck speaker apart from every speaker
// falling behind, which a guild-wide count cannot.
func (s *SessionMetrics) SpeakerFrameDropper(guildID snowflake.ID, path DropPath, botID snowflake.ID) func() {
	series := s.dropped.of(
		attribute.String("guild_id", guildID.String()),
		attribute.String("path", string(path)),
		attribute.String("bot_id", botID.String()),
	)
	return func() { series.add(1) }
}

// RegisterPriorityMode registers cb as the observable callback for the
// priority-mode gauge.
func (s *SessionMetrics) RegisterPriorityMode(cb metric.Callback) error {
	_, err := s.meter.RegisterCallback(cb, s.priorityMode)
	return err
}

// ObservePriorityMode emits whether guildID's running raid is in priority mode
// via o. Call inside the callback registered with RegisterPriorityMode.
func (s *SessionMetrics) ObservePriorityMode(o metric.Observer, guildID snowflake.ID, on bool) {
	var v int64
	if on {
		v = 1
	}
	o.ObserveInt64(s.priorityMode, v, metric.WithAttributes(attribute.String("guild_id", guildID.String())))
}
