package manager

import (
	"slices"

	"github.com/disgoorg/snowflake/v2"
)

// ViewerVoice is where a member is in voice, seen from guildID's running raid.
type ViewerVoice struct {
	// ChannelID is the member's voice channel; zero when not in voice.
	ChannelID snowflake.ID
	// InRaid reports whether a bot of the raid is in that channel.
	InRaid bool
	// Captured reports whether the raid relays callers in that channel.
	Captured bool
	// Muted reports whether the member muted themselves for the raid.
	Muted bool
}

// RaidCallers lists the callers of guildID's raid in the channels it relays.
// Members of other servers in the session are only counted, never named.
type RaidCallers struct {
	Active []snowflake.ID
	Muted  []snowflake.ID
	Allies []AllyCallers
}

// AllyCallers counts the callers of another server in the same session.
type AllyCallers struct {
	GuildName     string
	Active, Muted int
}

// SetCallerMuted mutes or unmutes userID for guildID's running raid: a muted
// caller is not relayed, and counts as absent for the router and the deaf
// controller. It reports false when no raid is running, and then changes
// nothing. The next raid starts with nobody muted.
func (m *Service) SetCallerMuted(guildID, userID snowflake.ID, muted bool) bool {
	f := m.sessionFilter(guildID)
	if f == nil {
		return false
	}
	f.view.setMuted(userID, muted)
	m.RefreshVoiceView(guildID)
	m.nudgeRouterFor(guildID, userID)
	return true
}

// ViewerVoice reports where userID is in voice relative to guildID's raid.
// Without a raid only ChannelID is set.
func (m *Service) ViewerVoice(guildID, userID snowflake.ID) ViewerVoice {
	var v ViewerVoice
	if vs, ok := m.ownerClient.Caches.VoiceState(guildID, userID); ok && vs.ChannelID != nil {
		v.ChannelID = *vs.ChannelID
	}
	f := m.sessionFilter(guildID)
	if f == nil {
		return v
	}
	v.Muted = f.view.isMuted(userID)
	if v.ChannelID == 0 {
		return v
	}
	v.Captured = f.view.captures(v.ChannelID)
	v.InRaid = v.Captured || slices.Contains(m.raidChannels(guildID), v.ChannelID)
	return v
}

// raidChannels returns the channels the bots of guildID's raid are bound to.
func (m *Service) raidChannels(guildID snowflake.ID) []snowflake.ID {
	m.mu.RLock()
	var botIDs []snowflake.ID
	if st := m.statuses[guildID]; st != nil && st.Session != nil {
		botIDs = append(botIDs, m.ownerBotID)
		for _, sp := range st.Session.Speakers {
			botIDs = append(botIDs, sp.ID)
		}
	}
	m.mu.RUnlock()
	channels := make([]snowflake.ID, 0, len(botIDs))
	for _, botID := range botIDs {
		if chID, ok := m.store.GetBoundChannel(guildID, botID); ok {
			channels = append(channels, chID)
		}
	}
	return channels
}

// RaidCallers lists guildID's callers in the channels its raid relays, and
// counts those of every other server in the same session. It reports false
// when no raid is running.
func (m *Service) RaidCallers(guildID snowflake.ID) (RaidCallers, bool) {
	f := m.sessionFilter(guildID)
	if f == nil {
		return RaidCallers{}, false
	}
	var rc RaidCallers
	for _, channelID := range f.view.sortedCaptureChannels() {
		active, muted := f.view.callersIn(channelID, f.roleID)
		rc.Active = append(rc.Active, active...)
		rc.Muted = append(rc.Muted, muted...)
	}
	slices.Sort(rc.Active)
	slices.Sort(rc.Muted)
	for _, allyID := range m.sessionPeers(guildID) {
		af := m.sessionFilter(allyID)
		if af == nil {
			continue
		}
		counts := AllyCallers{GuildName: allyID.String()}
		if g, ok := m.ownerClient.Caches.Guild(allyID); ok {
			counts.GuildName = g.Name
		}
		for _, channelID := range af.view.sortedCaptureChannels() {
			active, muted := af.view.callersIn(channelID, af.roleID)
			counts.Active += len(active)
			counts.Muted += len(muted)
		}
		rc.Allies = append(rc.Allies, counts)
	}
	return rc, true
}

// sessionPeers returns the other servers in guildID's relay session, host
// first.
func (m *Service) sessionPeers(guildID snowflake.ID) []snowflake.ID {
	sess, ok := m.sessions.GetByGuild(guildID)
	if !ok {
		return nil
	}
	var peers []snowflake.ID
	for _, id := range append([]snowflake.ID{sess.HostGuildID}, sess.GuestGuildIDs()...) {
		if id != guildID && !slices.Contains(peers, id) {
			peers = append(peers, id)
		}
	}
	return peers
}
