package manager

import (
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// callersPerBot is how many callers a raid's bots carry before priority mode
// is suggested: past it, overlapping voices crowd every channel.
const callersPerBot = 2

// PrioritySuggestion is why a raid would be easier to follow in priority mode.
type PrioritySuggestion struct {
	// Callers are the unmuted callers in the channels the raid relays.
	Callers int
	// Bots are the owner bot and the speakers that joined the raid.
	Bots int
	// RoleLacksPriority is the capture role when it lacks Priority Speaker,
	// which priority mode needs; zero otherwise.
	RoleLacksPriority snowflake.ID
}

// SuggestPriority reports whether guildID's raid has at least callersPerBot
// callers for each of its bots while priority mode is off. It stays quiet once
// a manager switched priority mode during the raid: they made their choice.
func (m *Service) SuggestPriority(guildID snowflake.ID) (PrioritySuggestion, bool) {
	m.mu.RLock()
	var f *AllowFilter
	speakers := 0
	if st := m.statuses[guildID]; st != nil && st.Session != nil {
		f, _ = st.Session.AllowFilter.(*AllowFilter)
		speakers = len(st.Session.Speakers)
	}
	m.mu.RUnlock()
	if f == nil || f.PriorityMode() || f.priorityChosen.Load() {
		return PrioritySuggestion{}, false
	}
	s := PrioritySuggestion{Bots: 1 + speakers}
	for _, channelID := range f.view.sortedCaptureChannels() {
		active, _ := f.view.callersIn(channelID, f.roleID)
		s.Callers += len(active)
	}
	if s.Callers < callersPerBot*s.Bots {
		return PrioritySuggestion{}, false
	}
	if capturePriorityState(m.ownerClient.Caches, guildID, f.roleID) == telemetry.RolePriorityNo {
		s.RoleLacksPriority = f.roleID
	}
	return s, true
}
