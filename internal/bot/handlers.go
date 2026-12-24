package bot

import (
	"context"
	"log/slog"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/manager"
)

// GuildCommandSyncer empties one guild's own slash-command set, leaving the
// global commands.
// Implemented by Bot.syncGuildCommands; may be nil when command registration is
// out of scope for the caller (the E2E harness drives handlers directly and
// never invites the bot to a new guild).
type GuildCommandSyncer func(ctx context.Context, guildID snowflake.ID)

// EventListeners returns all event listeners to register with the owner bot client.
// Called by the production bot and by the E2E harness so both use identical handler logic.
// speakerJoined, if given, runs after a joining bot has been registered as a speaker.
func EventListeners(managerSvc ManagerService, syncGuild GuildCommandSyncer, speakerJoined ...func(guildID, userID snowflake.ID)) []bot.EventListener {
	return []bot.EventListener{
		bot.NewListenerFunc(onReady(managerSvc, newReadyGuard())),
		bot.NewListenerFunc(onGuildJoin(managerSvc, syncGuild)),
		bot.NewListenerFunc(onGuildLeave(managerSvc)),
		bot.NewListenerFunc(onGuildMemberAdd(managerSvc, speakerJoined)),
		bot.NewListenerFunc(onGuildMemberLeave(managerSvc)),
		bot.NewListenerFunc(onGuildMemberUpdate(managerSvc)),
		bot.NewListenerFunc(onGuildChannelDelete(managerSvc)),
		bot.NewListenerFunc(onGuildRoleDelete(managerSvc)),
		bot.NewListenerFunc(onVoiceJoin(managerSvc)),
		bot.NewListenerFunc(onVoiceLeave(managerSvc)),
		bot.NewListenerFunc(onVoiceMove(managerSvc)),
		bot.NewListenerFunc(onVoiceStateUpdate(managerSvc)),
		bot.NewListenerFunc(onGuildAvailable(managerSvc)),
		bot.NewListenerFunc(onGuildReady(managerSvc)),
	}
}

// onReady is called when the bot has connected and is ready.
// It seeds the speaker list with any pool bots already joined to each guild.
func onReady(m ManagerService, guard *readyGuard) func(*events.Ready) {
	return func(e *events.Ready) {
		slog.Info("bot is ready", slog.String("username", e.User.Username))

		allowed, tripped := guard.admit()
		if tripped {
			slog.Error("gateway keeps re-identifying; skipping guild seeding until it settles",
				slog.String("username", e.User.Username),
				slog.Duration("window", guard.window),
			)
		}
		if !allowed {
			return
		}

		guildIDs := make([]snowflake.ID, 0, len(e.Guilds))
		for _, g := range e.Guilds {
			guildIDs = append(guildIDs, g.ID)
		}

		go m.SeedExistingSpeakers(guildIDs)
	}
}

// onGuildJoin is called when the owner bot is added to a new guild.
// It clears any guild copies of the slash commands, seeds speakers, and ensures
// the guild has a persistent relay code.
//
// GuildJoin fires only for genuinely new guilds. GuildAvailable, by contrast,
// fires for every guild on every gateway reconnect, so syncing there would
// call the REST API for every guild on each reconnect.
func onGuildJoin(m ManagerService, syncGuild GuildCommandSyncer) func(*events.GuildJoin) {
	return func(e *events.GuildJoin) {
		if syncGuild != nil {
			go syncGuild(context.Background(), e.GuildID)
		}
		go m.SeedExistingSpeakers([]snowflake.ID{e.GuildID})
	}
}

// onGuildLeave is called when the owner bot is removed from a guild. It does
// not fire for a guild that merely becomes unavailable during an outage.
func onGuildLeave(m ManagerService) func(*events.GuildLeave) {
	return func(e *events.GuildLeave) {
		go m.ForgetGuild(context.Background(), e.GuildID)
	}
}

// onGuildMemberAdd is called whenever a new member joins a guild.
// If the member is an unregistered pool speaker bot it is automatically
// registered, mirroring the startup seeding logic in SeedExistingSpeakers.
func onGuildMemberAdd(m ManagerService, speakerJoined []func(guildID, userID snowflake.ID)) func(*events.GuildMemberJoin) {
	return func(e *events.GuildMemberJoin) {
		if !e.Member.User.Bot {
			return
		}

		go func() {
			m.TrySeedMember(e.GuildID, e.Member.User.ID)
			for _, notify := range speakerJoined {
				notify(e.GuildID, e.Member.User.ID)
			}
		}()
	}
}

// onGuildMemberLeave is called whenever a member leaves a guild.
// If the leaving member is a registered speaker bot it is removed from the guild status.
func onGuildMemberLeave(m ManagerService) func(leave *events.GuildMemberLeave) {
	return func(e *events.GuildMemberLeave) {
		if !e.User.Bot {
			return
		}

		go m.RemoveSpeaker(e.GuildID, e.User.ID)
	}
}

// onGuildChannelDelete unbinds the bots bound to a deleted channel, so a raid
// never waits out a join to a channel that no longer exists.
func onGuildChannelDelete(m ManagerService) func(*events.GuildChannelDelete) {
	return func(e *events.GuildChannelDelete) {
		go m.ChannelDeleted(e.GuildID, e.ChannelID)
	}
}

func onGuildRoleDelete(m ManagerService) func(*events.RoleDelete) {
	return func(e *events.RoleDelete) {
		m.RoleDeleted(e.GuildID, e.RoleID)
	}
}

// onGuildMemberUpdate is called whenever a guild member is updated (e.g. role change).
// It overwrites the cache entry and pushes the new allow decision into the active
// session's AllowFilter so the next audio frame sees the updated role immediately.
func onGuildMemberUpdate(m ManagerService) func(*events.GuildMemberUpdate) {
	return func(e *events.GuildMemberUpdate) {
		if m.IsBot(e.Member.User) {
			return
		}
		e.Client().Caches.MemberCache().Put(e.GuildID, e.Member.User.ID, e.Member)
		m.NotifyMemberUpdate(e.GuildID, e.Member)
	}
}

// onVoiceJoin is called whenever a user joins a voice channel.
// It refreshes the member cache with the full member object from the event
// (VOICE_STATE_UPDATE payloads can carry partial members without RoleIDs, so
// we overwrite whatever disgo stored with the authoritative data from this event).
func onVoiceJoin(m ManagerService) func(*events.GuildVoiceJoin) {
	return func(e *events.GuildVoiceJoin) {
		if m.IsBot(e.Member.User) {
			return
		}
		guildID := e.VoiceState.GuildID

		// Always overwrite the cache entry with the full member (including RoleIDs)
		// so the AllowFilter fallback sees accurate role data for both humans and bots.
		e.Client().Caches.MemberCache().Put(guildID, e.Member.User.ID, e.Member)
		m.NotifyMemberUpdate(guildID, e.Member)

		allowed := m.HasCallerRole(guildID, e.Member.RoleIDs)
		slog.Log(context.Background(), voiceLogLevel(m, guildID), "user joined voice channel",
			slog.String("channelID", e.VoiceState.ChannelID.String()),
			slog.Bool("allowedToSpeak", allowed),
		)

		// Trigger an auto-route recompute on the channel the user joined.
		// The router owns both source-mode routing AND mixer pause state
		// (cascade ∧ listener check folded together — Plan §3.6 final).
		if e.VoiceState.ChannelID != nil {
			m.AutoRoute(guildID, *e.VoiceState.ChannelID)
		}
	}
}

// onVoiceLeave is called whenever a user leaves a voice channel.
func onVoiceLeave(m ManagerService) func(*events.GuildVoiceLeave) {
	return func(e *events.GuildVoiceLeave) {
		guildID := e.VoiceState.GuildID

		if e.Member.User.Bot {
			// Reconnect the bot to its bound channel if a session is active.
			if m.HasActiveSession(guildID) {
				go m.ReconnectBotChannel(context.Background(), guildID, e.Member.User.ID, manager.RejoinLeftVoice)
			}
			return
		}

		slog.Log(context.Background(), voiceLogLevel(m, guildID), "user left voice channel",
			slog.String("guildID", guildID.String()),
		)
		m.ClearPriority(guildID, e.Member.User.ID)

		// Trigger an auto-route recompute on the channel the user vacated.
		// e.VoiceState.ChannelID is nil after a leave (no channel); the
		// pre-event channel lives on e.OldVoiceState. The router pauses the
		// destination's mixer if this was the last listener.
		if e.OldVoiceState.ChannelID != nil {
			m.AutoRoute(guildID, *e.OldVoiceState.ChannelID)
		}
	}
}

// onVoiceMove is called whenever a user moves between voice channels.
func onVoiceMove(m ManagerService) func(*events.GuildVoiceMove) {
	return func(e *events.GuildVoiceMove) {
		guildID := e.VoiceState.GuildID

		if e.Member.User.Bot {
			// Delegate bot-move business logic to the manager: it checks whether the
			// bot was displaced from its bound channel and reconnects if needed.
			m.OnBotVoiceMove(context.Background(), guildID, e.Member.User.ID, e.VoiceState.ChannelID)
			return
		}

		m.ClearPriority(guildID, e.Member.User.ID)

		// Auto-route both channels: the source channel loses a caller, the
		// destination gains one. The router debounces, so two same-instant
		// triggers on different channels still collapse to one Recompute per
		// channel after the window. Pause state for both channels is also
		// updated as part of the same Recompute.
		if e.OldVoiceState.ChannelID != nil {
			m.AutoRoute(guildID, *e.OldVoiceState.ChannelID)
		}
		if e.VoiceState.ChannelID != nil {
			m.AutoRoute(guildID, *e.VoiceState.ChannelID)
		}
	}
}

// onVoiceStateUpdate refreshes the raid's view of voice after every change,
// including the ones no other handler reacts to: a bot leaving, a mute. A
// human joining is left to onVoiceJoin, which refreshes once it has cached the
// full member.
func onVoiceStateUpdate(m ManagerService) func(*events.GuildVoiceStateUpdate) {
	return func(e *events.GuildVoiceStateUpdate) {
		if humanJoin(m, e) {
			return
		}
		m.RefreshVoiceView(e.VoiceState.GuildID)
	}
}

// humanJoin reports whether disgo follows e with a GuildVoiceJoin that
// onVoiceJoin acts on.
func humanJoin(m ManagerService, e *events.GuildVoiceStateUpdate) bool {
	return e.OldVoiceState.ChannelID == nil && e.VoiceState.ChannelID != nil && !m.IsBot(e.Member.User)
}

// onGuildAvailable and onGuildReady refresh the raid's view after a gateway
// reconnect has rebuilt the guild's voice states and members from scratch, and
// unbind the roles deleted while the bot was not connected.
func onGuildAvailable(m ManagerService) func(*events.GuildAvailable) {
	return func(e *events.GuildAvailable) {
		m.PruneDeletedRoles(e.GuildID)
		m.RefreshVoiceView(e.GuildID)
	}
}

func onGuildReady(m ManagerService) func(*events.GuildReady) {
	return func(e *events.GuildReady) {
		m.PruneDeletedRoles(e.GuildID)
		m.RefreshVoiceView(e.GuildID)
	}
}

// voiceLogLevel keeps voice traffic from guilds without a raid out of the INFO
// log, whose volume would otherwise grow with every guild the bot is in.
func voiceLogLevel(m ManagerService, guildID snowflake.ID) slog.Level {
	if m.HasActiveSession(guildID) {
		return slog.LevelInfo
	}
	return slog.LevelDebug
}
