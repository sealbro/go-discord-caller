package manager

import (
	"errors"

	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
)

// Sentinel errors returned by session lifecycle methods.
// Callers can use errors.Is to distinguish expected conditions from unexpected
// failures and tailor their user-facing response accordingly.
var (
	// ErrNoActiveSession is returned when an operation requires an active voice
	// raid but none exists for the guild.
	ErrNoActiveSession = errors.New("no active voice raid in this server")

	// ErrSessionExists is returned when starting or joining a session while one
	// is already active in the guild.
	ErrSessionExists = errors.New("a voice raid is already active in this server")

	// ErrJoinLockedOut is returned when a guild has tried too many wrong relay
	// codes and must wait before joining a session again.
	ErrJoinLockedOut = ally.ErrJoinLockedOut

	// ErrNoRelaySession is returned when no running relay session has the
	// code: it is wrong, or the host has not started its raid yet.
	ErrNoRelaySession = ally.ErrNoSession

	// ErrNoGuildStatus is returned when operating on a guild that has not been
	// seeded yet.
	ErrNoGuildStatus = errors.New("no guild status found — seed the guild first")

	// ErrNoSpeakers is returned when speaker bots were configured for this
	// guild but none of them managed to join its bound channel — offline
	// gateway, missing channel permissions, or a voice timeout.
	ErrNoSpeakers = errors.New("no speakers joined: verify speaker channels are bound and bots are online in this guild")

	// ErrNoBoundSpeakers is returned when the guild has no speaker that is both
	// enabled AND bound to a voice channel, so no join was even attempted.
	// Distinct from ErrNoSpeakers because the remedy is completely different:
	// this one is "you never configured this server", not "something failed".
	//
	// A guest guild whose owner bot has a channel joins without speakers, so
	// for a guest it means nothing at all is bound — bindings are per-guild,
	// and the code carries none of the host's configuration.
	// CheckGuildChannelAccess cannot catch it first: it skips speakers with no
	// bound channel, so an entirely unbound guild passes the permission
	// pre-flight cleanly.
	ErrNoBoundSpeakers = errors.New("no speaker bots are configured in this server: run /setup → Bind Speakers to enable a speaker and pick its voice channel")

	// ErrNoOwnerChannel is returned when starting a raid while the owner bot has
	// no voice channel, either never bound or bound to one that was deleted.
	ErrNoOwnerChannel = errors.New("the owner bot has no voice channel: run /setup and pick one")

	// ErrChannelTaken is returned when binding a bot to a voice channel that
	// another bot in the guild is already bound to. A second bot there adds a
	// voice connection but no capture, since only one source per channel is wired.
	ErrChannelTaken = errors.New("another bot is already bound to this voice channel")

	// ErrNoCallerRole is returned when a session that captures voice is started
	// or joined before a caller role is bound. Without the role every user in
	// the captured channel would be relayed, including into other servers.
	ErrNoCallerRole = errors.New("no caller role is set: run /setup → Bind Roles and pick the role whose members are relayed")

	// ErrNoDeafenPermission is returned when starting or joining a session while
	// the owner bot lacks the Deafen Members permission in the guild. Speakers
	// that must not hear would keep decrypting every inbound packet.
	ErrNoDeafenPermission = errors.New("the owner bot lacks the Deafen Members permission in this server")
)

// ChannelTakenError is the ErrChannelTaken a bind returns, naming the bot that
// already holds the channel.
type ChannelTakenError struct {
	BotID snowflake.ID
}

func (e *ChannelTakenError) Error() string { return ErrChannelTaken.Error() }

func (e *ChannelTakenError) Is(target error) bool { return target == ErrChannelTaken }
