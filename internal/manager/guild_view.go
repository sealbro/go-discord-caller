package manager

import (
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
)

// guildView is one guild's voice occupancy as a raid sees it: the non-bot
// members the owner bot's caches place in each channel, with their roles.
// Published whole and never changed afterwards.
type guildView struct {
	channels map[snowflake.ID][]viewMember
	roles    map[snowflake.ID][]snowflake.ID // member in voice → their roles
}

type viewMember struct {
	id    snowflake.ID
	roles []snowflake.ID
}

// viewProbe is the router's VoiceProbe and the capture filter's source. It
// answers from the last guildView the service published, so neither reads
// the caches itself.
type viewProbe struct {
	refreshMu sync.Mutex // orders build+publish, so an older build never replaces a newer one
	view      atomic.Pointer[guildView]
	// watcher, when set, is told of every published view, in publish order.
	watcher atomic.Pointer[func(*viewProbe)]
	// muted holds the callers who muted themselves for this raid. It lives
	// with the view so the capture filter, the router and the deaf controller
	// all see a muted caller as absent.
	muted sync.Map // user ID → struct{}
	// captureChannels are the channels whose callers the raid relays, as the
	// pipeline handed them to the deaf controller.
	captureChannels atomic.Pointer[map[snowflake.ID]struct{}]
}

func (p *viewProbe) HasListeners(channelID snowflake.ID) bool {
	return len(p.view.Load().channels[channelID]) > 0
}

// EnumerateCallers returns the members in channelID who hold roleID and have
// not muted themselves for the raid. Nobody holds role 0, which stands for "no
// caller role bound".
func (p *viewProbe) EnumerateCallers(channelID, roleID snowflake.ID) []snowflake.ID {
	active, _ := p.callersIn(channelID, roleID)
	return active
}

// callersIn splits the members in channelID who hold roleID into those relayed
// and those who muted themselves.
func (p *viewProbe) callersIn(channelID, roleID snowflake.ID) (active, muted []snowflake.ID) {
	for _, member := range p.view.Load().channels[channelID] {
		if !slices.Contains(member.roles, roleID) {
			continue
		}
		if p.isMuted(member.id) {
			muted = append(muted, member.id)
		} else {
			active = append(active, member.id)
		}
	}
	return active, muted
}

func (p *viewProbe) isMuted(userID snowflake.ID) bool {
	_, muted := p.muted.Load(userID)
	return muted
}

func (p *viewProbe) setMuted(userID snowflake.ID, muted bool) {
	if muted {
		p.muted.Store(userID, struct{}{})
		return
	}
	p.muted.Delete(userID)
}

func (p *viewProbe) recordCaptureChannels(sources map[snowflake.ID]snowflake.ID) {
	channels := make(map[snowflake.ID]struct{}, len(sources))
	for _, channelID := range sources {
		channels[channelID] = struct{}{}
	}
	p.captureChannels.Store(&channels)
}

// captures reports whether the raid relays callers in channelID.
func (p *viewProbe) captures(channelID snowflake.ID) bool {
	channels := p.captureChannels.Load()
	if channels == nil {
		return false
	}
	_, ok := (*channels)[channelID]
	return ok
}

// sortedCaptureChannels returns the channels whose callers the raid relays.
func (p *viewProbe) sortedCaptureChannels() []snowflake.ID {
	channels := p.captureChannels.Load()
	if channels == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(*channels))
}

// holdsRole reports whether userID is in voice holding roleID.
func (p *viewProbe) holdsRole(userID, roleID snowflake.ID) bool {
	return slices.Contains(p.view.Load().roles[userID], roleID)
}

// openGuildView publishes a first view of guildID for a raid and keeps it
// current through RefreshVoiceView until closeGuildView. It refuses while
// another raid's view is open: replacing it would leave that raid reading a
// view nothing refreshes.
func (m *Service) openGuildView(guildID snowflake.ID) (*viewProbe, error) {
	p := &viewProbe{}
	p.view.Store(m.buildGuildView(guildID))
	if _, taken := m.views.LoadOrStore(guildID, p); taken {
		return nil, ErrSessionExists
	}
	return p, nil
}

// closeGuildView stops refreshing p, if it is still guildID's open view.
func (m *Service) closeGuildView(guildID snowflake.ID, p *viewProbe) {
	m.views.CompareAndDelete(guildID, p)
}

// closeRaidView closes the view session's raid opened at its start.
func (m *Service) closeRaidView(session *guild.Session) {
	if f, ok := session.AllowFilter.(*AllowFilter); ok {
		m.closeGuildView(session.GuildID, f.view)
	}
}

// RefreshVoiceView republishes guildID's view from the owner bot's caches.
// Event handlers call it after every voice-state or member change; it is a
// no-op for a guild without a raid.
func (m *Service) RefreshVoiceView(guildID snowflake.ID) {
	v, ok := m.views.Load(guildID)
	if !ok {
		return
	}
	p := v.(*viewProbe)
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()
	p.view.Store(m.buildGuildView(guildID))
	if w := p.watcher.Load(); w != nil {
		(*w)(p)
	}
}

func (m *Service) buildGuildView(guildID snowflake.ID) *guildView {
	caches := m.ownerClient.Caches
	view := &guildView{channels: map[snowflake.ID][]viewMember{}, roles: map[snowflake.ID][]snowflake.ID{}}
	for vs := range caches.VoiceStates(guildID) {
		if vs.ChannelID == nil {
			continue
		}
		member, ok := caches.Member(guildID, vs.UserID)
		if !ok || m.IsBot(member.User) {
			continue
		}
		roles := slices.Clone(member.RoleIDs)
		view.roles[vs.UserID] = roles
		view.channels[*vs.ChannelID] = append(view.channels[*vs.ChannelID], viewMember{id: vs.UserID, roles: roles})
	}
	return view
}
