package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/raid/pipeline"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Server-deafening speaker bots in non-capture raid modes.
//
// A speaker bot in a non-capture mode (RaidMode.WithCapture() == false) never
// consumes inbound audio: VoiceConnSetup.Apply gives it an
// opus.EmptyVoiceReceiver that discards every frame. Discord does not care —
// the voice server keeps forwarding RTP for every speaking member of the
// channel, and disgo's udpConnImpl.ReadPacket transport-decrypts AND
// DAVE-decrypts each packet *before* the receiver is consulted. That is 50
// wasted decrypts per second per speaking human, per speaker bot, and it
// scales with how busy the destination channel is.
//
// Measured against a live guild on 2026-09-09, one source bot playing
// continuously into a channel with one listener bot:
//
//	self_deaf flipped on a live connection   50.0/s -> 50.0/s  (no effect)
//	self_deaf set at handshake (conn.Open)   50.0/s            (no effect)
//	server deafen (PATCH guild member)       50.0/s -> 0.0/s
//	server deafen, measured on the SENDER    50.0/s -> 50.0/s  (still sends)
//
// So self_deaf is a client-side flag the voice server ignores for forwarding,
// and only server deafen actually stops the stream. Crucially it is
// receive-only: a server-deafened bot keeps sending at full rate, which is
// what makes it usable for speaker bots at all.
//
// The catch is permissions. Server deafen is a moderation action, so the owner
// bot needs DEAFEN_MEMBERS (bit 23) in the guild AND a role above every speaker
// bot's role; without both, Discord answers 50013 Missing Permissions. A raid
// is refused up front without DEAFEN_MEMBERS (ErrNoDeafenPermission). The role
// order cannot be fixed from an invite link, and the permission can be revoked
// mid-raid, so those degrade quietly rather than fail a raid — see
// reconcileSpeakerDeaf.
//
// Two further consequences drive the design below:
//
//   - The flag persists on the guild member across voice sessions, and a
//     deafened bot cannot capture. A crash mid-session would therefore leave a
//     speaker silently unable to capture in the *next* raid. Every join
//     reconciles the flag to what the mode requires rather than assuming a
//     clean slate — that reconcile is a correctness requirement, not a tidiness
//     one.
//   - It is a moderation action: each real change costs a REST call and a guild
//     audit-log entry. ensureSpeakerDeaf skips the call when the cached voice
//     state already agrees, which keeps the common capture-mode reconcile free.

// ensureSpeakerDeaf drives speakerID's server-deaf flag in guildID to want.
//
// The cached voice state is authoritative for the server-deaf bit and is
// refreshed by the VOICE_STATE_UPDATE that the speaker's own join produces, so
// a hit is trustworthy. A miss falls through to the REST call rather than
// assuming anything — being wrong in the "already undeafened" direction would
// silently break capture.
func (m *Service) ensureSpeakerDeaf(ctx context.Context, guildID, speakerID snowflake.ID, want bool) error {
	span := trace.SpanFromContext(ctx)
	if vs, ok := m.ownerClient.Caches.VoiceState(guildID, speakerID); ok && vs.GuildDeaf == want {
		span.SetAttributes(attribute.Bool("deaf.cached", true))
		return nil
	}
	// Every PATCH of a guild member shares one disgo REST bucket per guild, so N
	// speakers' calls run one after another, a round trip each. That
	// serialization is what this attribute exists to expose.
	span.SetAttributes(attribute.Bool("deaf.cached", false))
	release, err := m.memberUpdateTurn(ctx, guildID)
	if err != nil {
		return fmt.Errorf("set server deaf=%t for speaker %s: %w", want, speakerID, err)
	}
	defer release()
	if _, err := m.ownerClient.Rest.UpdateMember(guildID, speakerID,
		discord.MemberUpdate{Deaf: &want}, rest.WithCtx(ctx)); err != nil {
		return fmt.Errorf("set server deaf=%t for speaker %s: %w", want, speakerID, err)
	}
	return nil
}

// memberUpdateTurn waits until no other member update of guildID is in flight.
// disgo's bucket runs them one at a time anyway, but its rate limiter reads the
// bucket unsynchronised while another request on it is in flight.
//
// UPSTREAM(disgo v0.21.0): rateLimiterImpl.Wait logs the bucket's fields before locking it.
func (m *Service) memberUpdateTurn(ctx context.Context, guildID snowflake.ID) (release func(), err error) {
	v, _ := m.memberUpdateTurns.LoadOrStore(guildID, make(chan struct{}, 1))
	turn := v.(chan struct{})
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// reconcileSpeakerDeaf brings a freshly joined speaker's server-deaf flag in
// line with what the raid mode needs, and reports whether it left the speaker
// deafened. The deaf controller is told so at Register and undoes it at Close.
//
// Non-capture modes deafen: the bot discards inbound audio anyway, so this
// just stops Discord sending it. Capture modes undeafen, which is what repairs
// a flag stranded by a previous non-capture session that never tore down
// cleanly — without it a speaker would join, look healthy, and capture silence.
//
// Failures are logged and swallowed. Deafening is an optimisation, and a raid
// that refuses to start because a PATCH was rate-limited would trade a large
// win for a much worse failure mode. The reconcile direction is the one that
// matters, and a capture-mode failure there surfaces as the existing
// "no audio from speaker" symptom rather than something new.
func (m *Service) reconcileSpeakerDeaf(ctx context.Context, guildID, speakerID snowflake.ID, withCapture bool, deaf *deafController) (deafened bool) {
	if withCapture {
		if err := m.ensureSpeakerDeaf(ctx, guildID, speakerID, false); err != nil {
			deaf.noteError(err)
			slog.WarnContext(ctx, "failed to clear speaker server-deaf; capture may be silent",
				slog.String("guildID", guildID.String()),
				slog.String("speakerID", speakerID.String()),
				slog.Any("err", err))
		}
		return false
	}

	if err := m.ensureSpeakerDeaf(ctx, guildID, speakerID, true); err != nil {
		deaf.noteError(err)
		slog.WarnContext(ctx, "failed to server-deafen speaker; it will keep decrypting unused audio",
			slog.String("guildID", guildID.String()),
			slog.String("speakerID", speakerID.String()),
			slog.Any("err", err))
		return false
	}
	return true
}

// traceUndeafen gives a teardown undeafen its own span. Teardown runs outside
// the raid's trace, and the span's error tells a rate-limit wait ("error
// locking bucket") from a request Discord was slow to answer.
func traceUndeafen(ctx context.Context, botID snowflake.ID, undeafen func(context.Context) error) error {
	ctx, end := startPhase(ctx, "voice.deaf.undeafen", botAttr(botID))
	err := undeafen(ctx)
	end(err)
	return err
}

// deafenDelay is how long a bot must look idle before it is actually deafened.
//
// The asymmetry is deliberate: undeafening happens immediately, deafening
// waits. Getting undeafening wrong costs audio — the bot misses the first
// words of whoever just gained the role — while getting deafening wrong costs
// only a few seconds of decrypting frames nobody reads. The delay also
// collapses flapping: a caller who leaves and rejoins, or an admin toggling a
// role, produces no deaf transition at all, and therefore no audit-log entry.
const deafenDelay = 5 * time.Second

// deafController owns the server-deaf flag of every bot in one session for as
// long as that session lives.
//
// A capture source is live while someone holding the caller role is in its
// channel — exactly when the router routes it anywhere but off, since the
// router's cascade never revives a source with no caller. The controller
// reads that from the raid's voice view after every refresh (Watch). A bot
// should hear Discord exactly while it is a live capture source; everything
// else — non-capture modes, and the second and later speakers sharing a
// channel, whose FanoutHandles are never installed (see
// pipeline.IterDeduplicatedCaptures) — is decrypting audio it discards, and
// gets deafened.
//
// Every registered bot is driven, not just the capture sources: a bot absent
// from the capturing map is by definition not a live source.
type deafController struct {
	guildID snowflake.ID
	view    *viewProbe
	roleID  snowflake.ID
	// setDeaf performs the actual change. Injected so the controller's timing
	// rules can be unit-tested without a Discord client.
	setDeaf func(ctx context.Context, guildID, botID snowflake.ID, deaf bool) error
	// delay is how long a bot must look idle before being deafened; overridden
	// in tests to keep them fast.
	delay time.Duration

	// applying tracks in-flight apply goroutines so Close can wait for them
	// before deciding what to undo. Without it, a deafen that fired just
	// before teardown lands *after* Close has snapshotted, stranding the flag
	// on a member for good.
	applying sync.WaitGroup

	mu      sync.Mutex
	members map[snowflake.ID]*deafMember
	closed  bool
	// disabled latches when Discord refuses a change for lack of permission.
	// That is a static property of the guild, not a transient failure, so
	// retrying every deafenDelay would spend the rest of the session issuing
	// 403s — which Discord's edge treats as abuse. One refusal is enough.
	disabled bool
}

type deafMember struct {
	deaf bool // last state Discord confirmed for this member
	// want is the state the last capture report asked for. It is recorded on
	// every Observe, including ones that arrive mid-PATCH, because reports are
	// event-driven: a desired state dropped while a change was in flight would
	// not be revisited until some unrelated voice event fired, leaving a
	// capture bot deafened with a caller in its channel for the rest of the
	// raid. reconcileLocked re-reads it when the PATCH completes.
	want bool
	// inFlight is set while a change is being applied. Without it, an Observe
	// arriving between "timer fired" and "Discord accepted" would see deaf
	// still false, arm a second timer, and issue a duplicate PATCH.
	inFlight bool
	timer    *time.Timer // pending delayed change; nil when none scheduled
	// failures counts consecutive rejected changes. A change Discord keeps
	// refusing for a reason the permission latch does not cover — an unknown
	// member, a bot no longer connected to voice — would otherwise be retried
	// every delay for the whole session.
	failures int
	// rejected records that the last attempt at want was refused, and unlike
	// failures it survives the budget refill a report brings. It is what
	// tells a re-request of a rejected state apart from a new one, so the
	// former waits out the delay instead of issuing an unpaced PATCH.
	rejected bool
}

// deafRetryLimit caps consecutive retries of one change. Past it the member
// waits for the next capture report rather than retrying on a timer.
const deafRetryLimit = 3

// stopTimer cancels a pending delayed change. Caller must hold c.mu.
func (m *deafMember) stopTimer() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
}

func newDeafController(m *Service, guildID snowflake.ID, filter *AllowFilter) *deafController {
	c := &deafController{
		guildID: guildID,
		setDeaf: m.ensureSpeakerDeaf,
		delay:   deafenDelay,
		members: map[snowflake.ID]*deafMember{},
	}
	if filter != nil {
		c.view, c.roleID = filter.view, filter.roleID
	}
	return c
}

// Watch starts following the raid's voice view for sources (source ID → its
// channel). The first report comes with the next refresh of the view.
func (c *deafController) Watch(sources map[snowflake.ID]snowflake.ID) {
	if c == nil || c.view == nil {
		return
	}
	report := func(view *viewProbe) {
		capturing := make(map[snowflake.ID]bool, len(sources))
		for sourceID, channelID := range sources {
			capturing[sourceID] = len(view.EnumerateCallers(channelID, c.roleID)) > 0
		}
		c.Observe(capturing)
	}
	c.view.watcher.Store(&report)
}

// Register enrols a bot with the state reconcileSpeakerDeaf already applied at
// join, so the controller does not re-issue a PATCH for a value it is already at.
func (c *deafController) Register(botID snowflake.ID, deaf bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.members[botID] = &deafMember{deaf: deaf, want: deaf}
}

// DeafenInBackground enrols a bot that does not capture and deafens it without
// waiting for Discord. A raid start must not wait for it: every member update
// in a guild queues on one rate limit, and the owner joins only after every
// speaker is set up. The change goes through apply, so Close waits for it
// before deciding what to undo.
func (c *deafController) DeafenInBackground(botID snowflake.ID) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	mem := &deafMember{want: true}
	c.members[botID] = mem
	if c.disabled {
		c.mu.Unlock()
		return
	}
	mem.inFlight = true
	c.applying.Add(1)
	c.mu.Unlock()
	c.apply(botID, true)
}

// Forget stops managing a bot that has left voice for good, such as one whose
// channel was deleted. Discord rejects a deaf change for a member out of voice,
// so a flag it holds stays set until the bot's next join repairs it.
func (c *deafController) Forget(botID snowflake.ID) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	mem, ok := c.members[botID]
	if !ok {
		return
	}
	mem.stopTimer()
	delete(c.members, botID)
	if mem.deaf {
		slog.Info("bot left voice server-deafened; its next join repairs it",
			slog.String("guildID", c.guildID.String()),
			slog.String("botID", botID.String()))
	}
}

// Observe drives every registered bot from the source → "is capturing" map.
func (c *deafController) Observe(capturing map[snowflake.ID]bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed || c.disabled {
		c.mu.Unlock()
		return
	}
	var undeafen []snowflake.ID
	for botID, mem := range c.members {
		want := !capturing[botID]
		// Every report restores the retry budget, because the raid is
		// still asking for this state — the limit exists to stop a chain that
		// has gone quiet, not one being re-requested.
		//
		// What a report must not do is issue the PATCH unpaced. Re-asking
		// for a state Discord has already rejected is a retry, however the
		// request arrived, and a report comes with every voice-state and
		// member event: taking the immediate path each time turns one stuck
		// member into a burst of rejected moderation requests. Only a genuinely
		// new desired state skips the delay, which is what keeps undeafening a
		// new speaker immediate.
		retrying := mem.rejected && want == mem.want
		mem.failures = 0
		mem.rejected = retrying
		mem.want = want
		if c.reconcileLocked(botID, mem, !retrying) {
			undeafen = append(undeafen, botID)
		}
	}
	c.mu.Unlock()

	for _, botID := range undeafen {
		c.apply(botID, false)
	}
}

// reconcileLocked drives one member toward mem.want under the asymmetric
// timing rule: undeafening is immediate, deafening waits out the delay.
// Returns true when the caller must run apply(botID, false) once c.mu is
// released — the only change issued without going through the timer.
//
// immediate is false on the retry path, so a rejected change backs off by a
// delay instead of spinning. Caller must hold c.mu.
func (c *deafController) reconcileLocked(botID snowflake.ID, mem *deafMember, immediate bool) bool {
	if c.closed || c.disabled || mem.inFlight {
		return false
	}
	if mem.want == mem.deaf {
		// Already correct. Cancel a pending move in the other direction.
		mem.stopTimer()
		mem.failures = 0
		return false
	}
	if mem.failures >= deafRetryLimit {
		mem.stopTimer()
		return false
	}
	if !mem.want && immediate {
		mem.stopTimer()
		mem.inFlight = true
		c.applying.Add(1)
		return true
	}
	if mem.timer != nil {
		return false // already counting down
	}
	id := botID
	mem.timer = time.AfterFunc(c.delay, func() { c.applyAfterDelay(id) })
	return false
}

// applyAfterDelay fires when a change has waited out c.delay: a bot idle for
// deafenDelay, or a retry of a change Discord rejected. It applies whatever
// the last capture report asked for rather than a value captured when the
// timer was armed, so an Observe that landed mid-PATCH is honoured here.
func (c *deafController) applyAfterDelay(botID snowflake.ID) {
	c.mu.Lock()
	mem, ok := c.members[botID]
	if !ok || c.closed || c.disabled || mem.inFlight || mem.timer == nil {
		c.mu.Unlock()
		return
	}
	mem.timer = nil
	if mem.want == mem.deaf {
		c.mu.Unlock()
		return
	}
	want := mem.want
	mem.inFlight = true
	c.applying.Add(1)
	c.mu.Unlock()
	c.apply(botID, want)
}

// apply issues the REST change off the caller's goroutine. Observe runs on the
// gateway event goroutine that refreshed the raid's voice view, and a PATCH
// must never stall event handling.
// The caller must have counted it in c.applying while still holding c.mu, so
// Close cannot miss a change it has already admitted.
//
// The member's recorded state is updated only after Discord accepts the change.
// Recording it optimistically would make Close try to undo a deafen that never
// happened, and would let a failed deafen masquerade as applied.
func (c *deafController) apply(botID snowflake.ID, deaf bool) {
	go func() {
		defer c.applying.Done()
		ctx, cancel := context.WithTimeout(context.Background(), deafApplyTimeout)
		defer cancel()
		err := c.setDeaf(ctx, c.guildID, botID, deaf)
		c.mu.Lock()
		var undeafen bool
		if mem, ok := c.members[botID]; ok {
			mem.inFlight = false
			if err == nil {
				mem.deaf = deaf
				mem.failures = 0
				mem.rejected = false
			} else {
				mem.failures++
				mem.rejected = true
			}
			// Re-read the desired state: Observe may have moved it while this
			// PATCH was in flight, and nothing else would revisit it.
			undeafen = c.reconcileLocked(botID, mem, err == nil)
		}
		c.mu.Unlock()
		if undeafen {
			c.apply(botID, false)
		}
		if err != nil {
			c.noteError(err)
			slog.WarnContext(ctx, "failed to apply dynamic server-deaf",
				slog.String("guildID", c.guildID.String()),
				slog.String("botID", botID.String()),
				slog.Bool("deaf", deaf),
				slog.Any("err", err))
		}
	}()
}

// deafInFlightWait caps how long closing the controller waits for deaf
// changes already in flight before deciding which bots to undeafen.
const deafInFlightWait = 5 * time.Second

// deafApplyTimeout caps a single deaf PATCH, including disgo's rate-limit wait.
const deafApplyTimeout = 10 * time.Second

// teardownUndeafenBudget caps all of a teardown's undeafens together. The
// guild refuses a new raid until teardown ends, so Discord stalling on every
// request must not hold it for N×deafApplyTimeout.
const teardownUndeafenBudget = 30 * time.Second

// undeafenInTurn runs each undeafen one at a time, each with its own
// deafApplyTimeout, and stops once teardownUndeafenBudget is spent. It returns
// how many it never reached.
func undeafenInTurn(undeafens []func(context.Context)) (skipped int) {
	budget, cancelBudget := context.WithTimeout(context.Background(), teardownUndeafenBudget)
	defer cancelBudget()
	for i, undeafen := range undeafens {
		if budget.Err() != nil {
			return len(undeafens) - i
		}
		ctx, cancel := context.WithTimeout(budget, deafApplyTimeout)
		undeafen(ctx)
		cancel()
	}
	return 0
}

// jsonErrMissingPermissions is Discord's error code for a request the bot is
// not allowed to make. Returned when the owner bot lacks DEAFEN_MEMBERS or
// does not outrank the target.
const jsonErrMissingPermissions rest.JSONErrorCode = 50013

// isPermissionError reports whether err is Discord refusing on authorisation
// grounds, as opposed to a transient failure worth retrying.
func isPermissionError(err error) bool {
	var restErr *rest.Error
	if !errors.As(err, &restErr) {
		return false
	}
	if restErr.Code == jsonErrMissingPermissions {
		return true
	}
	return restErr.Response != nil && restErr.Response.StatusCode == http.StatusForbidden
}

// noteError latches the controller off when Discord says the bot may not do
// this at all. Called from both the join-time reconcile and the dynamic path.
func (c *deafController) noteError(err error) {
	if c == nil || !isPermissionError(err) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.disabled {
		return
	}
	c.disabled = true
	for _, mem := range c.members {
		if mem.timer != nil {
			mem.timer.Stop()
			mem.timer = nil
		}
	}
	slog.Warn("server-deafen disabled for this session: the owner bot lacks DEAFEN_MEMBERS "+
		"or does not outrank the speakers; grant it and place its role above them to enable the optimisation",
		slog.String("guildID", c.guildID.String()))
}

// Close stops all pending deafens and undeafens every bot this controller left
// deafened, so a session never strands the flag on a member. It is the only
// teardown undeafen: every bot reconcileSpeakerDeaf deafens is registered here,
// in every mode. Safe to call more than once. ctx bounds only the wait for
// in-flight changes; the undeafens run under undeafenInTurn.
func (c *deafController) Close(ctx context.Context) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	for _, mem := range c.members {
		if mem.timer != nil {
			mem.timer.Stop()
			mem.timer = nil
		}
	}
	c.mu.Unlock()

	// Wait for applies already in flight before deciding what to undo. A
	// deafen whose timer fired moments before teardown has not yet recorded
	// itself, so snapshotting now would skip it and the PATCH would land after
	// Close returned — leaving the member deafened with nothing left to repair
	// it. Bounded by ctx: if an apply is wedged, undo what is known rather
	// than block teardown indefinitely.
	done := make(chan struct{})
	go func() {
		c.applying.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		slog.WarnContext(ctx, "timed out waiting for in-flight deafen changes; a flag may be left set",
			slog.String("guildID", c.guildID.String()))
	}

	c.mu.Lock()
	var restore []snowflake.ID
	for botID, mem := range c.members {
		if mem.deaf {
			restore = append(restore, botID)
		}
	}
	c.mu.Unlock()

	// One at a time: the undeafens queue on the guild's shared member-update
	// rate limit, and a deadline started early would be spent waiting.
	undeafens := make([]func(context.Context), 0, len(restore))
	for _, botID := range restore {
		undeafens = append(undeafens, func(reqCtx context.Context) {
			err := traceUndeafen(reqCtx, botID, func(ctx context.Context) error {
				return c.setDeaf(ctx, c.guildID, botID, false)
			})
			if err != nil {
				slog.WarnContext(ctx, "failed to undeafen bot on session close; next capture raid will repair it",
					slog.String("guildID", c.guildID.String()),
					slog.String("botID", botID.String()),
					slog.Any("err", err))
			}
		})
	}
	skipped := undeafenInTurn(undeafens)
	if skipped > 0 {
		slog.WarnContext(ctx, "teardown undeafen budget spent; bots left deafened until the next capture raid",
			slog.String("guildID", c.guildID.String()), slog.Int("skipped", skipped))
	}
}

// isDisabled reports whether the permission latch has tripped. Test-only.
func (c *deafController) isDisabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.disabled
}

// deafControllerOf recovers the concrete controller from the Setup's DeafSink.
//
// pipeline.DeafSink deliberately exposes only what pipelines need (Register /
// Observe / Close); reconcileSpeakerDeaf additionally reports permission
// failures through noteError, which is manager-internal. manager is the only
// implementer of DeafSink, so this assertion always succeeds — and every
// controller method is nil-safe, so a future second implementer degrades to
// "no dynamic deafening" rather than panicking.
func deafControllerOf(sink pipeline.DeafSink) *deafController {
	c, _ := sink.(*deafController)
	return c
}

// DeafenReadiness reports whether the owner bot can server-deafen the guild's
// speaker bots, and if not, why. Both fields are false/empty when everything is
// in order.
type DeafenReadiness struct {
	// MissingPermission is true when the owner bot lacks DEAFEN_MEMBERS.
	MissingPermission bool
	// OutrankedBy names the speaker bots whose highest role sits at or above
	// the owner bot's. Discord refuses a moderation action against those even
	// when the permission is granted.
	OutrankedBy []snowflake.ID
}

// OK reports whether deafening will work.
func (d DeafenReadiness) OK() bool {
	return !d.MissingPermission && len(d.OutrankedBy) == 0
}

// CheckDeafenReadiness evaluates, from cache only, whether this guild will get
// the server-deafen optimisation. A missing permission refuses the raid at
// start; an outranking speaker is only reported in the /start reply, so the
// operator learns about it rather than only from a log line they will never read.
//
// Answering from cache keeps /start free of extra REST round trips; a cache
// miss reports "fine" rather than crying wolf, since the runtime path degrades
// safely either way (see reconcileSpeakerDeaf).
func (m *Service) CheckDeafenReadiness(guildID snowflake.ID) DeafenReadiness {
	var out DeafenReadiness

	owner, ok := m.ownerClient.Caches.Member(guildID, m.ownerBotID)
	if !ok {
		return out
	}
	perms := m.ownerClient.Caches.MemberPermissions(owner)
	if !perms.Has(discord.PermissionAdministrator) && !perms.Has(discord.PermissionDeafenMembers) {
		out.MissingPermission = true
	}

	ownerTop, ok := m.topRolePosition(guildID, owner)
	if !ok {
		return out
	}
	speakers, err := m.snapshotSpeakers(guildID)
	if err != nil {
		return out
	}
	for _, sp := range speakers {
		if !sp.Enabled {
			continue
		}
		member, ok := m.ownerClient.Caches.Member(guildID, sp.ID)
		if !ok {
			continue
		}
		// Discord requires the actor's highest role to be strictly above the
		// target's; equal positions are refused too.
		if top, ok := m.topRolePosition(guildID, member); ok && top >= ownerTop {
			out.OutrankedBy = append(out.OutrankedBy, sp.ID)
		}
	}
	return out
}

// topRolePosition returns the highest role position held by member. The
// @everyone role is position 0 and is implicit, so a member with no other roles
// correctly reports 0.
func (m *Service) topRolePosition(guildID snowflake.ID, member discord.Member) (int, bool) {
	top := 0
	for _, roleID := range member.RoleIDs {
		role, ok := m.ownerClient.Caches.Role(guildID, roleID)
		if !ok {
			return 0, false
		}
		top = max(top, role.Position)
	}
	return top, true
}
