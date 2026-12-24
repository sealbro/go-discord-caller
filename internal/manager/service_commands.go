package manager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/store"
)

// seedConcurrency bounds how many guilds are seeded at once. Guilds have
// independent REST rate-limit buckets, so overlapping them is safe.
const seedConcurrency = 4

// seedGroup runs one seeding per guild at a time. A caller arriving while one is
// in flight waits for it instead of repeating its REST lookups.
type seedGroup struct {
	mu       sync.Mutex
	inFlight map[snowflake.ID]chan struct{}
}

func (g *seedGroup) do(guildID snowflake.ID, fn func()) {
	g.mu.Lock()
	if done, ok := g.inFlight[guildID]; ok {
		g.mu.Unlock()
		<-done
		return
	}
	if g.inFlight == nil {
		g.inFlight = make(map[snowflake.ID]chan struct{})
	}
	done := make(chan struct{})
	g.inFlight[guildID] = done
	g.mu.Unlock()

	defer func() {
		g.mu.Lock()
		delete(g.inFlight, guildID)
		g.mu.Unlock()
		close(done)
	}()
	fn()
}

// SeedExistingSpeakers registers any pool bots already in each guild and ensures
// every guild has a persistent relay code. Call on startup and when the owner
// bot joins a new guild.
func (m *Service) SeedExistingSpeakers(guildIDs []snowflake.ID) {
	sem := make(chan struct{}, seedConcurrency)
	var wg sync.WaitGroup
	for _, guildID := range guildIDs {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			m.seedGuild(guildID)
		}()
	}
	wg.Wait()
}

func (m *Service) seedGuild(guildID snowflake.ID) {
	m.seeding.do(guildID, func() {
		m.warmGuildCache(guildID)
		m.seedGuildSpeakers(guildID, m.ownerBotID)
	})
}

// EnsureGuildReady seeds a guild and warms its caches when the detached startup
// seeding has not reached it yet. Callers that inspect guild state must run this
// first: the permission and deafen pre-checks read the channel and member caches
// and report "nothing wrong" on a miss, so against an unseeded guild they pass
// silently instead of catching a misconfigured speaker.
func (m *Service) EnsureGuildReady(guildID snowflake.ID) {
	m.mu.RLock()
	_, seeded := m.statuses[guildID]
	m.mu.RUnlock()
	if seeded {
		return
	}
	m.seedGuild(guildID)
}

// HasAvailableToken reports whether the pool has at least one speaker bot
// that has not yet been added to the given guild.
func (m *Service) HasAvailableToken(guildID snowflake.ID) bool {
	_, ok := m.NextSpeakerID(guildID)
	return ok
}

// NextSpeakerID returns the Discord ApplicationID of the next pool speaker
// whose bot has NOT yet joined the guild.
func (m *Service) NextSpeakerID(guildID snowflake.ID) (snowflake.ID, bool) {
	m.mu.RLock()
	var registeredIDs map[snowflake.ID]struct{}
	if st := m.statuses[guildID]; st != nil {
		registeredIDs = make(map[snowflake.ID]struct{}, len(st.Speakers))
		for id := range st.Speakers {
			registeredIDs[id] = struct{}{}
		}
	}
	m.mu.RUnlock()

	for _, botUserID := range m.poolSvc.GetIDs() {
		if _, exists := registeredIDs[botUserID]; exists {
			continue // already registered
		}
		if m.isGuildMember(guildID, botUserID) {
			continue // already a guild member on Discord's side
		}
		return botUserID, true
	}
	return 0, false
}

// ToggleSpeaker enables or disables a speaker within a specific guild.
func (m *Service) ToggleSpeaker(guildID, speakerID snowflake.ID, enabled bool) error {
	m.toggleMu.Lock()
	defer m.toggleMu.Unlock()

	m.mu.Lock()
	st := m.statuses[guildID]
	if st == nil {
		m.mu.Unlock()
		return fmt.Errorf("toggle speaker: guild %s not registered", guildID)
	}
	sp, exists := st.Speakers[speakerID]
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("toggle speaker: speaker %s not registered in guild %s", speakerID, guildID)
	}
	sp.Enabled = enabled
	m.mu.Unlock()
	m.store.SetSpeakerEnabled(guildID, speakerID, enabled)
	return nil
}

// ForgetGuild stops the guild's raid and drops its state, stored setup included,
// after the owner bot leaves the server.
func (m *Service) ForgetGuild(ctx context.Context, guildID snowflake.ID) {
	if err := m.StopVoiceRaid(ctx, guildID); err != nil && !errors.Is(err, ErrNoActiveSession) {
		slog.Warn("failed to stop raid of a guild the bot left",
			slog.String("guildID", guildID.String()), slog.Any("err", err))
	}
	m.mu.Lock()
	delete(m.statuses, guildID)
	m.mu.Unlock()
	m.store.DeleteGuild(guildID)
}

// RemoveSpeaker removes a speaker from a guild's status when they leave the server.
func (m *Service) RemoveSpeaker(guildID, userID snowflake.ID) {
	m.unbindRemovedBot(guildID, userID)

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.statuses[guildID]
	if st == nil {
		return
	}
	if _, isSpeaker := st.Speakers[userID]; !isSpeaker {
		return
	}
	delete(st.Speakers, userID)
	slog.Info("speaker removed from guild",
		slog.String("userID", userID.String()),
		slog.String("guildID", guildID.String()),
	)
}

// TrySeedMember checks whether a newly-joined guild member is an unregistered
// pool speaker bot and registers it if so.
func (m *Service) TrySeedMember(guildID, newUserID snowflake.ID) {
	newSpeaker, err := m.newSpeaker(guildID, newUserID)
	if err != nil {
		return // not a pool bot or user unresolvable
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.statuses[guildID]
	if st == nil {
		return
	}
	existing, exists := st.Speakers[newUserID]
	if !exists {
		st.Speakers[newUserID] = newSpeaker
		slog.Info("member-join: registered speaker bot",
			slog.String("username", newSpeaker.Username),
			slog.String("guildID", guildID.String()),
		)
		return
	}
	// Refresh username, preserve per-guild Enabled state.
	existing.Username = newSpeaker.Username
	slog.Info("member-join: refreshed speaker username",
		slog.String("username", newSpeaker.Username),
		slog.String("guildID", guildID.String()),
	)
}

// OwnerBotID returns the owner bot's user ID.
func (m *Service) OwnerBotID() snowflake.ID { return m.ownerBotID }

// BindChannel binds a voice channel to a user (speaker or owner) in a guild.
// It returns a *ChannelTakenError (an ErrChannelTaken) when another bot in the guild already uses it.
func (m *Service) BindChannel(guildID, userID, channelID snowflake.ID) error {
	m.bindMu.Lock()
	defer m.bindMu.Unlock()
	for _, botID := range append([]snowflake.ID{m.ownerBotID}, m.poolSvc.GetIDs()...) {
		if botID == userID {
			continue
		}
		if bound, ok := m.store.GetBoundChannel(guildID, botID); ok && bound == channelID {
			return &ChannelTakenError{BotID: botID}
		}
	}
	m.store.BindChannel(guildID, userID, channelID)
	return nil
}

// UnbindChannel removes the channel binding for a user in a guild.
func (m *Service) UnbindChannel(guildID, userID snowflake.ID) {
	m.store.UnbindChannel(guildID, userID)
}

// GetBoundChannel returns the bound voice channel for a user in a guild.
func (m *Service) GetBoundChannel(guildID, userID snowflake.ID) (snowflake.ID, bool) {
	return m.store.GetBoundChannel(guildID, userID)
}

// BindRole sets a Discord role binding of the given type for the guild.
func (m *Service) BindRole(guildID snowflake.ID, roleType store.RoleType, roleID snowflake.ID) {
	m.store.BindRole(guildID, roleType, roleID)
	slog.Info("role bound",
		slog.String("type", string(roleType)),
		slog.String("guildID", guildID.String()),
		slog.String("roleID", roleID.String()),
	)
}

// UnbindRole removes a role binding of the given type for the guild.
func (m *Service) UnbindRole(guildID snowflake.ID, roleType store.RoleType) {
	m.store.UnbindRole(guildID, roleType)
	slog.Info("role unbound",
		slog.String("type", string(roleType)),
		slog.String("guildID", guildID.String()),
	)
}

// ResetAllyCode replaces the guild's relay code with a fresh one and returns it.
func (m *Service) ResetAllyCode(guildID snowflake.ID) string {
	code := m.store.ResetAllyCode(guildID)
	slog.Info("ally code reset", slog.String("guildID", guildID.String()))
	return code
}

// BindLocale pins the bot's response language for guildID. Pass "" to clear.
func (m *Service) BindLocale(guildID snowflake.ID, locale string) {
	m.store.BindLocale(guildID, locale)
	slog.Info("locale bound",
		slog.String("guildID", guildID.String()),
		slog.String("locale", locale),
	)
}

// UnbindLocale clears the pinned locale for guildID, reverting to per-user.
func (m *Service) UnbindLocale(guildID snowflake.ID) {
	m.store.UnbindLocale(guildID)
	slog.Info("locale unbound", slog.String("guildID", guildID.String()))
}

// SetPriorityModeDefault saves guildID's /setup default for priority mode.
func (m *Service) SetPriorityModeDefault(guildID snowflake.ID, on bool) {
	m.store.SetPriorityModeDefault(guildID, on)
}

// PriorityModeDefault reports guildID's /setup default; off unless set.
func (m *Service) PriorityModeDefault(guildID snowflake.ID) bool {
	return m.store.PriorityModeDefault(guildID)
}

// SetDefaultMode saves the /start mode choice raids in guildID use when /start
// names none; "" clears it.
func (m *Service) SetDefaultMode(guildID snowflake.ID, mode string) {
	m.store.SetDefaultMode(guildID, mode)
}

// DefaultMode returns guildID's saved /start mode choice, or "" if none is set.
func (m *Service) DefaultMode(guildID snowflake.ID) string {
	return m.store.DefaultMode(guildID)
}

// GetLocale returns the pinned locale for guildID, or "" if none is set.
func (m *Service) GetLocale(guildID snowflake.ID) string {
	if loc, ok := m.store.GetLocale(guildID); ok {
		return loc
	}
	return ""
}

// HasManagerRole reports whether any of the supplied role IDs matches the
// configured manager role for the guild.
func (m *Service) HasManagerRole(guildID snowflake.ID, memberRoleIDs []snowflake.ID) bool {
	managerRoleID, ok := m.store.GetBoundRole(guildID, store.RoleTypeManager)
	if !ok {
		return false
	}
	return slices.Contains(memberRoleIDs, managerRoleID)
}

// HasCallerRole reports whether any of the supplied role IDs matches the
// configured caller role for the guild. With no caller role bound nobody is a
// caller.
func (m *Service) HasCallerRole(guildID snowflake.ID, memberRoleIDs []snowflake.ID) bool {
	callerRoleID, ok := m.store.GetBoundRole(guildID, store.RoleTypeCaller)
	return ok && slices.Contains(memberRoleIDs, callerRoleID)
}

func (m *Service) hasBoundCallerRole(guildID snowflake.ID) bool {
	_, ok := m.store.GetBoundRole(guildID, store.RoleTypeCaller)
	return ok
}

// GetStatus returns a safe, enriched value snapshot of the guild status.
// The returned value is fully owned by the caller; no locking required after return.
func (m *Service) GetStatus(guildID snowflake.ID) guild.Status {
	m.mu.RLock()
	snap := m.snapshotLocked(guildID)
	m.mu.RUnlock()

	m.enrichBindings(&snap, guildID)
	m.enrichRelayInfo(&snap, guildID)
	snap.PriorityMode = snap.Session != nil && m.PriorityMode(guildID)
	if snap.PriorityMode {
		_, snap.CaptureRoleLacksPriority = m.CaptureRoleWithoutPriority(guildID)
	}
	return snap
}

// enrichBindings populates channel bindings, role bindings, and guild metadata
// on the snapshot. Store has its own lock; no manager lock needed.
func (m *Service) enrichBindings(snap *guild.Status, guildID snowflake.ID) {
	for spID := range snap.Speakers {
		if chID, ok := m.store.GetBoundChannel(guildID, spID); ok {
			snap.BoundChannels[spID] = chID
		}
	}
	if roleID, ok := m.store.GetBoundRole(guildID, store.RoleTypeCaller); ok {
		snap.CallerRoleID = &roleID
	}
	if managerRoleID, ok := m.store.GetBoundRole(guildID, store.RoleTypeManager); ok {
		snap.ManagerRoleID = &managerRoleID
	}
	snap.OwnerUserID = m.ownerBotID
	if chID, ok := m.store.GetBoundChannel(guildID, m.ownerBotID); ok {
		snap.BoundChannels[m.ownerBotID] = chID
	}
	if code, ok := m.store.GetAllyCode(guildID); ok {
		snap.AllyCode = code
	}
	if cachedGuild, ok := m.ownerClient.Caches.Guild(guildID); ok {
		snap.GuildName = cachedGuild.Name
	}
}

// enrichRelayInfo populates relay session info (host/guest guild names) on the snapshot.
func (m *Service) enrichRelayInfo(snap *guild.Status, guildID snowflake.ID) {
	if snap.Session == nil {
		return
	}
	relaySess, ok := m.sessions.GetByGuild(guildID)
	if !ok {
		return
	}
	if snap.Session.IsGuest {
		if hostGuild, ok := m.ownerClient.Caches.Guild(relaySess.HostGuildID); ok {
			snap.HostGuildName = hostGuild.Name
		}
	} else {
		for _, guestID := range relaySess.GuestGuildIDs() {
			name := guestID.String()
			if g, ok := m.ownerClient.Caches.Guild(guestID); ok {
				name = g.Name
			}
			snap.GuestGuildNames = append(snap.GuestGuildNames, name)
		}
	}
}

// SetupLocked reports whether the guild's raid settings must not change now:
// while a raid is active, and also while one is starting or being torn down,
// since neither of those is an active session yet both act on the bindings.
func (m *Service) SetupLocked(guildID snowflake.ID) bool {
	return m.HasActiveSession(guildID) || m.starting.busy(guildID)
}

// HasActiveSession reports whether there is a running voice raid for the guild.
func (m *Service) HasActiveSession(guildID snowflake.ID) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := m.statuses[guildID]
	return st != nil && st.HasActiveSession()
}
