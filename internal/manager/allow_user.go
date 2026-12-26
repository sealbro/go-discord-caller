package manager

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/store"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// AllowFilter decides per frame whose audio a session captures: the members
// the session's voice view places in voice holding the caller role. It reads
// only the view, never the caches, so a frame costs an atomic load and a map
// lookup.
type AllowFilter struct {
	view *viewProbe
	// roleID is the guild's caller role when the raid started; zero when none
	// is bound, which admits nobody.
	roleID snowflake.ID
	// lastAdmitted is the unix-nano time of the last frame Admit let through.
	lastAdmitted atomic.Int64
	// priorityMode relays a caller only while priorityHeld has them.
	priorityMode atomic.Bool
	// priorityChosen is set once a manager picked priority mode for this raid,
	// at /start or with the switch, and silences the priority suggestion.
	priorityChosen atomic.Bool
	priorityHeld   sync.Map // user ID → struct{}: holding the priority key
}

// RoleID returns the caller role ID this filter was built for. Returns 0 when
// no caller role is configured.
func (f *AllowFilter) RoleID() snowflake.ID { return f.roleID }

// Check returns true if userID is allowed to send audio: in voice holding the
// caller role, not muted by themselves and, while priority mode is on, holding
// the priority key.
func (f *AllowFilter) Check(userID snowflake.ID) bool {
	if f.view.isMuted(userID) || !f.view.holdsRole(userID, f.roleID) {
		return false
	}
	if !f.priorityMode.Load() {
		return true
	}
	_, held := f.priorityHeld.Load(userID)
	return held
}

// Admit is Check for a frame that has arrived: it also records the arrival.
func (f *AllowFilter) Admit(userID snowflake.ID) bool {
	if !f.Check(userID) {
		return false
	}
	f.lastAdmitted.Store(time.Now().UnixNano())
	return true
}

// LastAdmitted returns when Admit last let a frame through, or the zero time.
func (f *AllowFilter) LastAdmitted() time.Time {
	n := f.lastAdmitted.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// buildAllowUserFilter creates the AllowFilter for a raid in guildID, answering
// from view. Call prefetchChannelMembers for each connection so members whose
// roles the caches lack are fetched before their first frame.
func (m *Service) buildAllowUserFilter(guildID snowflake.ID, view *viewProbe, opts StartOptions) *AllowFilter {
	priorityMode := m.store.PriorityModeDefault(guildID)
	if opts.PriorityMode != nil {
		priorityMode = *opts.PriorityMode
	}
	roleID, hasRole := m.store.GetBoundRole(guildID, store.RoleTypeCaller)
	if hasRole {
		rolePriority := capturePriorityState(m.ownerClient.Caches, guildID, roleID)
		m.metrics.Session.CapturePriorityChecked(context.Background(), guildID, rolePriority, priorityMode)
		slog.Info("role filter active",
			slog.String("guildID", guildID.String()),
			slog.String("roleID", roleID.String()),
			slog.String("rolePrioritySpeaker", rolePriority),
			slog.Bool("priorityMode", priorityMode),
		)
	}
	f := &AllowFilter{view: view, roleID: roleID}
	f.SetPriorityMode(priorityMode)
	f.priorityChosen.Store(opts.PriorityMode != nil)
	return f
}

// NotifyMemberUpdate brings the raid's view of voice, and with it the capture
// filter, up to date after a member's roles changed or they joined voice.
//
// Also nudges the auto-router (if any) so that a mid-session role grant /
// revoke on a user currently in a captured voice channel flips C(channel) and
// re-runs the cascade. Without this hop the router would only see the change
// when the user next moved between channels.
func (m *Service) NotifyMemberUpdate(guildID snowflake.ID, member discord.Member) {
	m.RefreshVoiceView(guildID)
	m.nudgeRouterFor(guildID, member.User.ID)
}

// membersFetched is NotifyMemberUpdate for a batch: one refresh covers them all.
func (m *Service) membersFetched(guildID snowflake.ID, members []discord.Member) {
	m.RefreshVoiceView(guildID)
	for _, member := range members {
		m.nudgeRouterFor(guildID, member.User.ID)
	}
}

func (m *Service) nudgeRouterFor(guildID, userID snowflake.ID) {
	m.mu.RLock()
	var router guild.AutoRouter
	if st := m.statuses[guildID]; st != nil && st.Session != nil {
		router = st.Session.AutoRouter
	}
	m.mu.RUnlock()

	if router == nil {
		return
	}
	// Look up the user's current voice channel from the cache; only nudge
	// the router when the user is in voice (a role change for someone not in
	// voice has no effect on per-channel caller counts).
	for vs := range m.ownerClient.Caches.VoiceStates(guildID) {
		if vs.UserID == userID && vs.ChannelID != nil {
			router.Debounce(*vs.ChannelID)
			return
		}
	}
}

// prefetchChannelMembers fetches full member data for every user currently in
// conn's voice channel and pre-populates the member cache with complete RoleIDs.
// Uses MemberChunkingManager.RequestMembers so the nonce is tracked and
// GUILD_MEMBERS_CHUNK responses are actually stored in the cache — bot.Client.RequestMembers
// sends the op with an empty nonce, causing HandleChunk to discard the response.
func (m *Service) prefetchChannelMembers(ctx context.Context, conn voice.Conn, botUserID, guildID snowflake.ID) {
	chID := conn.ChannelID()
	if chID == nil {
		return
	}
	var userIDs []snowflake.ID
	for vs := range m.ownerClient.Caches.VoiceStates(guildID) {
		if vs.ChannelID != nil && *vs.ChannelID == *chID && vs.UserID != botUserID {
			userIDs = append(userIDs, vs.UserID)
		}
	}
	if len(userIDs) == 0 {
		return
	}
	reqCtx, endPhase := startPhase(ctx, "voice.members.prefetch",
		botAttr(botUserID), attribute.Int("user.count", len(userIDs)))
	members, err := m.ownerClient.MemberChunkingManager.RequestMembers(reqCtx, guildID, false, userIDs...)
	endPhase(err)
	if err != nil {
		slog.WarnContext(ctx, "prefetchChannelMembers: RequestMembers failed", slog.Any("err", err))
		return
	}
	m.membersFetched(guildID, members)
}

// SetPriorityMode turns priority mode on or off for this raid.
func (f *AllowFilter) SetPriorityMode(on bool) { f.priorityMode.Store(on) }

// PriorityMode reports whether priority mode is on.
func (f *AllowFilter) PriorityMode() bool { return f.priorityMode.Load() }

// HandleSpeaking records whether userID holds the priority key, from the
// flags of a voice gateway speaking message. It runs on the gateway's listen
// goroutine, so it must not block.
func (f *AllowFilter) HandleSpeaking(userID snowflake.ID, flags voice.SpeakingFlags) {
	if flags&voice.SpeakingFlagPriority != 0 {
		f.priorityHeld.Store(userID, struct{}{})
		return
	}
	f.priorityHeld.Delete(userID)
}

// ClearPriority forgets that userID holds the priority key: a caller who
// leaves or moves channel sends no key-up the owner bot can hear.
func (f *AllowFilter) ClearPriority(userID snowflake.ID) { f.priorityHeld.Delete(userID) }

// sessionFilter returns the capture filter of guildID's running raid, or nil.
func (m *Service) sessionFilter(guildID snowflake.ID) *AllowFilter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if st := m.statuses[guildID]; st != nil && st.Session != nil {
		f, _ := st.Session.AllowFilter.(*AllowFilter)
		return f
	}
	return nil
}

// SetPriorityMode turns priority mode on or off for guildID's running raid,
// for that raid only; the /setup default is not changed. It reports false when
// no raid is running, and then changes nothing.
func (m *Service) SetPriorityMode(guildID snowflake.ID, on bool) bool {
	f := m.sessionFilter(guildID)
	if f == nil {
		return false
	}
	f.SetPriorityMode(on)
	f.priorityChosen.Store(true)
	return true
}

// CaptureRoleWithoutPriority returns guildID's capture role when its raid runs
// in priority mode and the role lacks Discord's Priority Speaker permission.
func (m *Service) CaptureRoleWithoutPriority(guildID snowflake.ID) (snowflake.ID, bool) {
	if !m.PriorityMode(guildID) {
		return 0, false
	}
	roleID, ok := m.store.GetBoundRole(guildID, store.RoleTypeCaller)
	if !ok {
		return 0, false
	}
	return roleID, capturePriorityState(m.ownerClient.Caches, guildID, roleID) == telemetry.RolePriorityNo
}

// PriorityMode reports whether priority mode is on for guildID's raid.
func (m *Service) PriorityMode(guildID snowflake.ID) bool {
	f := m.sessionFilter(guildID)
	return f != nil && f.PriorityMode()
}

// ClearPriority forgets that userID holds the priority key in guildID's raid.
func (m *Service) ClearPriority(guildID, userID snowflake.ID) {
	if f := m.sessionFilter(guildID); f != nil {
		f.ClearPriority(userID)
	}
}

// capturePriorityState reports whether holders of the capture role have the
// Priority Speaker permission through that role or @everyone; channel
// overwrites are not read.
func capturePriorityState(caches cache.Caches, guildID, roleID snowflake.ID) string {
	role, ok := caches.Role(guildID, roleID)
	if !ok {
		return telemetry.RolePriorityUnknown
	}
	perms := role.Permissions
	if everyone, ok := caches.Role(guildID, guildID); ok {
		perms |= everyone.Permissions
	}
	if perms.Has(discord.PermissionPrioritySpeaker) || perms.Has(discord.PermissionAdministrator) {
		return telemetry.RolePriorityYes
	}
	return telemetry.RolePriorityNo
}

// StartOptions are the choices /start makes for one raid. The zero value
// takes the guild's /setup defaults.
type StartOptions struct {
	// PriorityMode, when set, replaces the guild's /setup default for this raid.
	PriorityMode *bool
}

// StartOption sets one of a raid's StartOptions.
type StartOption func(*StartOptions)

// WithPriorityMode starts the raid with priority mode on or off, whatever the
// guild's /setup default.
func WithPriorityMode(on bool) StartOption {
	return func(o *StartOptions) { o.PriorityMode = &on }
}

// ApplyStartOptions folds opts into StartOptions.
func ApplyStartOptions(opts []StartOption) StartOptions {
	var o StartOptions
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// observePriorityMode is an OTel observable callback that emits
// gdc_session_priority_mode for every guild with a running raid.
func (m *Service) observePriorityMode(_ context.Context, o metric.Observer) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for guildID, st := range m.statuses {
		if st.Session == nil {
			continue
		}
		if f, ok := st.Session.AllowFilter.(*AllowFilter); ok && f != nil {
			m.metrics.Session.ObservePriorityMode(o, guildID, f.PriorityMode())
		}
	}
	return nil
}
