package manager

import (
	"slices"

	"github.com/disgoorg/snowflake/v2"
)

const (
	// broadCallerRolePercent is the share of a capture channel's members
	// holding the caller role past which the role is called too broad: then
	// most of that channel is relayed, listeners included.
	broadCallerRolePercent = 60
	// broadCallerRoleMinMembers keeps a channel of two, where both may well
	// be callers, from being warned.
	broadCallerRoleMinMembers = 3
)

// CallerRoleBreadth counts the members in one channel a raid relays.
type CallerRoleBreadth struct {
	ChannelID snowflake.ID
	// Holders hold the caller role, muted or not.
	Holders int
	// Members are everyone there except bots.
	Members int
}

func (b CallerRoleBreadth) tooBroad() bool {
	return b.Members >= broadCallerRoleMinMembers && b.Holders*100 > b.Members*broadCallerRolePercent
}

// broaderThan reports whether more of b's members hold the role than of o's,
// the larger channel first on a tie.
func (b CallerRoleBreadth) broaderThan(o CallerRoleBreadth) bool {
	if share, other := b.Holders*o.Members, o.Holders*b.Members; share != other {
		return share > other
	}
	return b.Members > o.Members
}

// CallerRoleTooBroad reports the capture channel of guildID's raid where the
// largest share of members hold the caller role, when that share is past
// broadCallerRolePercent of at least broadCallerRoleMinMembers members.
func (m *Service) CallerRoleTooBroad(guildID snowflake.ID) (CallerRoleBreadth, bool) {
	f := m.sessionFilter(guildID)
	if f == nil || f.roleID == 0 {
		return CallerRoleBreadth{}, false
	}
	view := f.view.view.Load()
	var broadest CallerRoleBreadth
	found := false
	for _, channelID := range f.view.sortedCaptureChannels() {
		b := CallerRoleBreadth{ChannelID: channelID}
		for _, member := range view.channels[channelID] {
			b.Members++
			if slices.Contains(member.roles, f.roleID) {
				b.Holders++
			}
		}
		if b.tooBroad() && (!found || b.broaderThan(broadest)) {
			broadest, found = b, true
		}
	}
	return broadest, found
}
