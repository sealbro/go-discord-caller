package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/opus"
	"github.com/sealbro/go-discord-caller/internal/pool"
	"github.com/sealbro/go-discord-caller/internal/raid/pipeline"
	"github.com/sealbro/go-discord-caller/internal/store"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// setupSpeakers snapshots and joins all enabled, bound speakers for a guild.
// Returns an error if the guild has no status, already has an active session,
// or no speakers could join.
// gm carries the session context for the metric recorders the speakers' audio
// pipeline keeps; ctx is only the parent of the startup phase spans and is not
// retained past this call.
func (m *Service) setupSpeakers(ctx context.Context, guildID snowflake.ID, mode guild.RaidMode, filter *AllowFilter, gm telemetry.GuildMetrics, raidStart time.Time) (setup *pipeline.Setup, err error) {
	phaseCtx, endPhase := startPhase(ctx, "voice.speakers.setup",
		attribute.Bool("capture", mode.WithCapture()))
	defer func() { endPhase(err) }()

	speakers, err := m.speakersAfterSeeding(guildID)
	if err != nil {
		return nil, err
	}

	// Separate "nothing configured" from "configured but nothing connected" —
	// the two have different remedies, so they get different errors.
	candidates := boundSpeakers(m.store, guildID, speakers)
	if len(candidates) == 0 {
		return nil, ErrNoBoundSpeakers
	}
	candidates = m.withLiveChannel(guildID, candidates)
	if sharesOwnerChannel(m.store, guildID, m.ownerBotID, candidates) {
		return nil, ErrChannelTaken
	}
	trace.SpanFromContext(phaseCtx).SetAttributes(attribute.Int("speaker.candidates", len(candidates)))

	deaf := newDeafController(m, guildID, filter)
	var allowUser func(snowflake.ID) bool
	if filter != nil {
		allowUser = filter.Admit
	}
	joined := m.joinSpeakers(phaseCtx, guildID, candidates, mode.WithCapture(), allowUser, deaf, gm, raidStart)
	trace.SpanFromContext(phaseCtx).SetAttributes(attribute.Int("speaker.joined", len(joined)))
	if len(joined) == 0 {
		// A /stop during the joins fails every one of them with this cancel,
		// and ErrNoSpeakers would send the reader to check a setup that is fine.
		if err := phaseCtx.Err(); err != nil {
			return nil, fmt.Errorf("join speakers: %w", err)
		}
		return nil, ErrNoSpeakers
	}

	outs := make([]chan<- []byte, 0, len(joined))
	joinedSpeakers := make([]guild.Speaker, 0, len(joined))
	for _, r := range joined {
		outs = append(outs, r.ChOut)
		joinedSpeakers = append(joinedSpeakers, r.Speaker)
	}

	m.raidDeaf.Store(guildID, deaf)
	leave := pipeline.BuildSpeakerCleanup(guildID, joined)
	releaseAndLeave := func() {
		m.raidDeaf.CompareAndDelete(guildID, deaf)
		leave()
	}
	return &pipeline.Setup{
		Joined:         joined,
		Candidates:     len(candidates),
		Speakers:       joinedSpeakers,
		SpeakerCleanup: stopDeafThenLeave(deaf, releaseAndLeave),
		Outs:           outs,
		Deaf:           deaf,
	}, nil
}

// ownerOnlySetup is a guest's setup when it relays through the owner bot's
// channel alone. No speaker joins, but the owner is still registered with the
// deaf controller once it joins.
func (m *Service) ownerOnlySetup(guildID snowflake.ID, filter *AllowFilter) *pipeline.Setup {
	deaf := newDeafController(m, guildID, filter)
	m.raidDeaf.Store(guildID, deaf)
	release := func() { m.raidDeaf.CompareAndDelete(guildID, deaf) }
	return &pipeline.Setup{
		SpeakerCleanup: stopDeafThenLeave(deaf, release),
		Deaf:           deaf,
	}
}

// stopDeafThenLeave stops the deaf controller before the speakers leave, so no
// pending deafen fires for a bot on its way out.
func stopDeafThenLeave(deaf *deafController, leave func()) func() {
	return func() {
		deaf.Close()
		leave()
	}
}

// guestHasDestination reports whether a guest has anywhere to play the host's
// audio: an enabled, bound speaker, or the owner bot alone in its channel.
func (m *Service) guestHasDestination(guildID snowflake.ID) (bool, error) {
	if _, ok := m.liveBoundChannel(guildID, m.ownerBotID); ok {
		return true, nil
	}
	speakers, err := m.speakersAfterSeeding(guildID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(speakers, func(sp guild.Speaker) bool {
		_, bound := m.store.GetBoundChannel(guildID, sp.ID)
		return sp.Enabled && bound
	}), nil
}

// boundSpeakers returns the speakers eligible to join: enabled AND bound to a
// voice channel in this guild. An empty result means the guild was never set up
// (see ErrNoBoundSpeakers), not that a join failed.
func boundSpeakers(st store.Store, guildID snowflake.ID, speakers []guild.Speaker) []guild.Speaker {
	var candidates []guild.Speaker
	for _, sp := range speakers {
		if !sp.Enabled {
			slog.Info("speaker skipped: disabled",
				slog.String("speakerID", sp.ID.String()),
				slog.String("guildID", guildID.String()),
			)
			continue
		}
		if _, ok := st.GetBoundChannel(guildID, sp.ID); !ok {
			slog.Info("speaker skipped: no bound channel",
				slog.String("speakerID", sp.ID.String()),
				slog.String("guildID", guildID.String()),
			)
			continue
		}
		candidates = append(candidates, sp)
	}
	return candidates
}

// sharesOwnerChannel reports whether any candidate is bound to the owner bot's
// channel. Bind rejects that, but a binding stored before the rule existed
// would build a second destination for the owner's channel.
func sharesOwnerChannel(st store.Store, guildID, ownerID snowflake.ID, candidates []guild.Speaker) bool {
	ownerChannel, ok := st.GetBoundChannel(guildID, ownerID)
	if !ok {
		return false
	}
	return slices.ContainsFunc(candidates, func(sp guild.Speaker) bool {
		ch, bound := st.GetBoundChannel(guildID, sp.ID)
		return bound && ch == ownerChannel
	})
}

// withLiveChannel drops the candidates whose bound channel no longer exists.
func (m *Service) withLiveChannel(guildID snowflake.ID, candidates []guild.Speaker) []guild.Speaker {
	live := make([]guild.Speaker, 0, len(candidates))
	for _, sp := range candidates {
		if _, ok := m.liveBoundChannel(guildID, sp.ID); ok {
			live = append(live, sp)
			continue
		}
		slog.Warn("speaker skipped: bound channel no longer exists",
			slog.String("speakerID", sp.ID.String()),
			slog.String("guildID", guildID.String()),
		)
	}
	return live
}

// speakerReconnectWait bounds how long a raid start waits for a pool bot whose
// gateway is mid-reconnect; a bot still down after it is left out.
const speakerReconnectWait = 3 * time.Second

// speakerVoiceWhenReconnected is speakerVoice, but a bot the pool knows and
// reports as not connected is given speakerReconnectWait to come back.
func (m *Service) speakerVoiceWhenReconnected(ctx context.Context, guildID, botUserID snowflake.ID) (pool.GuildVoice, bool) {
	if gv, ok := m.speakerVoice(guildID, botUserID); ok {
		return gv, true
	}
	if !slices.Contains(m.poolSvc.GetIDs(), botUserID) {
		return pool.GuildVoice{}, false
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(speakerReconnectWait)
	for {
		select {
		case <-ctx.Done():
			return pool.GuildVoice{}, false
		case <-deadline:
			return pool.GuildVoice{}, false
		case <-ticker.C:
			if gv, ok := m.speakerVoice(guildID, botUserID); ok {
				return gv, true
			}
		}
	}
}

// joinSpeakers joins the given candidate speakers in parallel; callers filter
// with boundSpeakers first.
// When withCapture is true each speaker also captures incoming frames, filtered by allowUser.
func (m *Service) joinSpeakers(ctx context.Context, guildID snowflake.ID, candidates []guild.Speaker, withCapture bool, allowUser func(snowflake.ID) bool, deaf *deafController, gm telemetry.GuildMetrics, raidStart time.Time) []pipeline.SpeakerResult {
	resultCh := make(chan pipeline.SpeakerResult, len(candidates))
	var wg sync.WaitGroup
	wg.Add(len(candidates))
	for _, sp := range candidates {
		go func(sp guild.Speaker) {
			defer wg.Done()
			gv, ok := m.speakerVoiceWhenReconnected(ctx, guildID, sp.ID)
			if !ok {
				slog.WarnContext(ctx, "speaker not in pool", slog.String("speakerID", sp.ID.String()))
				return
			}
			attachCtx, endAttach := startPhase(ctx, "voice.bot.attach",
				botAttr(sp.ID), attribute.String("bot.kind", "speaker"))
			openCtx, endOpen := startPhase(attachCtx, "voice.conn.open", botAttr(sp.ID))
			conn, err := gv.Join(openCtx, guildID)
			endOpen(err)
			gm.BotJoined("speaker", time.Since(raidStart), err)
			if err != nil {
				endAttach(err)
				slog.WarnContext(ctx, "speaker failed to join channel", slog.String("speakerID", sp.ID.String()), slog.Any("err", err))
				return
			}
			if withCapture {
				m.prefetchChannelMembers(attachCtx, conn, sp.ID, guildID)
			}
			chOut := make(chan []byte, opus.AudioChanBuf)
			applyCtx, endApply := startPhase(attachCtx, "voice.conn.apply", botAttr(sp.ID))
			handle, cleanup, err := m.consumeSpeaker(applyCtx, guildID, sp.ID, conn, chOut, withCapture, allowUser, gm)
			endApply(err)
			if err != nil {
				endAttach(err)
				slog.ErrorContext(ctx, "failed to consume voice data", slog.String("speakerID", sp.ID.String()), slog.Any("err", err))
				leaveWithoutCancel(ctx, gv, guildID)
				return
			}
			channelID, _ := m.store.GetBoundChannel(guildID, sp.ID)
			if withCapture && deaf.HasCaller(channelID) {
				// A capture source with a caller must hear from its first frame,
				// so a flag left by an earlier session is cleared before it
				// counts as joined. Without a caller it stays deafened: the
				// controller undeafens it the moment one arrives.
				deafCtx, endDeaf := startPhase(attachCtx, "voice.deaf.reconcile",
					botAttr(sp.ID), attribute.Bool("deaf.want", false))
				m.reconcileSpeakerDeaf(deafCtx, guildID, sp.ID, true, deaf)
				endDeaf(nil)
				deaf.Register(sp.ID, false)
			} else {
				deaf.DeafenInBackground(sp.ID)
			}
			m.storeApplier(guildID, sp.ID, m.buildApplier(guildID, sp.ID, chOut, handle, allowUser))
			resultCh <- pipeline.SpeakerResult{Speaker: sp, ChOut: chOut, Handle: handle, GV: gv, Cleanup: cleanup}
			endAttach(nil)
		}(sp)
	}
	wg.Wait()
	close(resultCh)

	results := make([]pipeline.SpeakerResult, 0, len(candidates))
	for r := range resultCh {
		results = append(results, r)
	}
	return results
}

// commitSession stores session under write lock, re-checking for conflicts.
// Also publishes the session's AutoRouter into the lock-free activeRouters
// snapshot so voice-event handlers can dispatch via AutoRoute without
// taking m.mu.
func (m *Service) commitSession(session *guild.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.statuses[session.GuildID]
	if st == nil {
		return fmt.Errorf("commit session: guild status disappeared")
	}
	if st.HasActiveSession() {
		return ErrSessionExists
	}
	session.StartedAt = time.Now()
	st.Session = session
	if session.AutoRouter != nil {
		m.setActiveRouter(session.GuildID, session.AutoRouter)
	}
	return nil
}

// consumeSpeaker sets up audio provider and receiver for a speaker's voice connection.
// chOut is the provider channel (frames to play). When withCapture is true the
// receiver decodes incoming frames inline via the returned FanoutHandle, which
// the topology wiring code must Install with mixer/raw targets.
// The caller is responsible for calling the returned cleanup function.
func (m *Service) consumeSpeaker(ctx context.Context, guildID, speakerID snowflake.ID, conn voice.Conn, chOut <-chan []byte, withCapture bool, allowUser func(snowflake.ID) bool, gm telemetry.GuildMetrics) (*opus.FanoutHandle, func(), error) {
	session := NewVoiceConnSetup(speakerID)
	session.WithVoiceProvider(gm.Provider())

	if withCapture {
		session.WithVoiceReceiver(allowUser, gm.Receiver(speakerID))
	}

	handle, cleanup, err := session.Apply(ctx, conn, chOut)
	if err != nil {
		return nil, nil, err
	}
	// Repair the pipeline if disgo silently re-identifies this voice gateway;
	// that swaps the UDP socket out from under the sender/receiver.
	m.watchVoiceReady(guildID, speakerID, conn)

	return handle, cleanup, nil
}

// speakersAfterSeeding snapshots the guild's speakers, seeding it on demand
// when the detached startup seeding has not reached it yet — a guild's slash
// commands are already registered on Discord from the previous run, so a
// /start can land first.
func (m *Service) speakersAfterSeeding(guildID snowflake.ID) ([]guild.Speaker, error) {
	speakers, err := m.snapshotSpeakers(guildID)
	if !errors.Is(err, ErrNoGuildStatus) {
		return speakers, err
	}
	m.seedGuild(guildID)
	return m.snapshotSpeakers(guildID)
}

// snapshotSpeakers returns a deep copy of the guild's speakers as a slice.
// Returns an error if the guild has no status or already has an active session.
func (m *Service) snapshotSpeakers(guildID snowflake.ID) ([]guild.Speaker, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := m.statuses[guildID]
	if st == nil {
		return nil, ErrNoGuildStatus
	}
	if st.Session != nil {
		return nil, ErrSessionExists
	}
	speakers := make([]guild.Speaker, 0, len(st.Speakers))
	for _, v := range st.Speakers {
		speakers = append(speakers, *v)
	}
	return speakers, nil
}

// endSpanErr records an error on a span and ends it.
func endSpanErr(span trace.Span, err error) {
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
	span.End()
}
