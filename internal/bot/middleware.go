package bot

import (
	"context"
	"log/slog"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// guildCommandHandler is a slash command handler that receives a validated guild ID and localizer.
type guildCommandHandler func(guildID snowflake.ID, loc *i18n.Localizer, data discord.SlashCommandInteractionData, e *handler.CommandEvent) error

// withGuild wraps a handler to validate the guild context and create an OTel span.
func (h *CommandHandlers) withGuild(fn guildCommandHandler) func(discord.SlashCommandInteractionData, *handler.CommandEvent) error {
	return func(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
		guildID, errMsg := requireGuild(h.bundle.For("", e.Locale()), e.GuildID())
		if errMsg != nil {
			return e.CreateMessage(*errMsg)
		}
		loc := h.loc(guildID, e.Locale())

		ctx, span := telemetry.Tracer.Start(e.Ctx, "discord.command",
			trace.WithAttributes(
				attribute.String("command", data.CommandName()),
				attribute.String("guild.id", guildID.String()),
			),
		)
		// Recorded before fn runs: a handler that never returns records no
		// completion, so without this the invocation leaves no trace at all.
		h.metrics.RecordCommandStart(ctx, data.CommandName(), guildID.String())

		start := time.Now()
		e.Ctx = ctx
		err := fn(guildID, loc, data, e)
		duration := time.Since(start).Seconds()

		h.metrics.RecordCommand(ctx, data.CommandName(), guildID.String(), duration)

		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()

		return err
	}
}

// logCommandRefused records why a command ended at a refusal, which the member
// sees only as an ephemeral reply.
func logCommandRefused(ctx context.Context, guildID snowflake.ID, command, reason string) {
	slog.InfoContext(ctx, "command refused",
		slog.String("guildID", guildID.String()),
		slog.String("command", command),
		slog.String("reason", reason))
}

// withManager wraps a handler to require Manage Server permission or the manager role.
func (h *CommandHandlers) withManager(fn guildCommandHandler) func(discord.SlashCommandInteractionData, *handler.CommandEvent) error {
	return h.withGuild(func(guildID snowflake.ID, loc *i18n.Localizer, data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
		if !h.isManagerAuthorized(guildID, e.Member()) {
			logCommandRefused(e.Ctx, guildID, data.CommandName(), "need_manager")
			return e.CreateMessage(ephemeral(loc.T("err.need_manager")))
		}
		return fn(guildID, loc, data, e)
	})
}

// withAdmin wraps a handler to require Administrator permission.
func (h *CommandHandlers) withAdmin(fn guildCommandHandler) func(discord.SlashCommandInteractionData, *handler.CommandEvent) error {
	return h.withGuild(func(guildID snowflake.ID, loc *i18n.Localizer, data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
		if !h.isAdminAuthorized(e.Member()) {
			logCommandRefused(e.Ctx, guildID, data.CommandName(), "need_admin")
			return e.CreateMessage(ephemeral(loc.T("err.need_admin")))
		}
		return fn(guildID, loc, data, e)
	})
}

// guildButtonHandler is a button component handler that receives a validated guild ID and localizer.
type guildButtonHandler func(guildID snowflake.ID, loc *i18n.Localizer, data discord.ButtonInteractionData, e *handler.ComponentEvent) error

// withGuildButton wraps a button component handler to validate the guild context
// and require Administrator permission. The check repeats on every click: an
// ephemeral panel outlives the role that opened it.
func (h *CommandHandlers) withGuildButton(fn guildButtonHandler) func(discord.ButtonInteractionData, *handler.ComponentEvent) error {
	return func(data discord.ButtonInteractionData, e *handler.ComponentEvent) error {
		guildID, errMsg := requireGuild(h.bundle.For("", e.Locale()), e.GuildID())
		if errMsg != nil {
			return e.CreateMessage(*errMsg)
		}
		loc := h.loc(guildID, e.Locale())
		if !h.isAdminAuthorized(e.Member()) {
			return e.CreateMessage(ephemeral(loc.T("err.need_admin")))
		}
		h.manager.EnsureGuildReady(guildID)
		return fn(guildID, loc, data, e)
	}
}

// guildSelectMenuHandler is a select menu component handler that receives a validated guild ID and localizer.
type guildSelectMenuHandler func(guildID snowflake.ID, loc *i18n.Localizer, data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error

// withGuildSelectMenu wraps a select menu component handler to validate the guild
// context and require Administrator permission on every interaction.
func (h *CommandHandlers) withGuildSelectMenu(fn guildSelectMenuHandler) func(discord.SelectMenuInteractionData, *handler.ComponentEvent) error {
	return func(data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
		guildID, errMsg := requireGuild(h.bundle.For("", e.Locale()), e.GuildID())
		if errMsg != nil {
			return e.CreateMessage(*errMsg)
		}
		loc := h.loc(guildID, e.Locale())
		if !h.isAdminAuthorized(e.Member()) {
			return e.CreateMessage(ephemeral(loc.T("err.need_admin")))
		}
		h.manager.EnsureGuildReady(guildID)
		return fn(guildID, loc, data, e)
	}
}

// isAdminAuthorized reports whether the member has Administrator permission.
// The manager role is deliberately not enough: it is configured through the
// setup panel, so honouring it here would let managers rewrite their own access.
func (h *CommandHandlers) isAdminAuthorized(member *discord.ResolvedMember) bool {
	if member == nil {
		return false
	}
	return member.Permissions.Has(discord.PermissionAdministrator)
}

// isManagerAuthorized reports whether the member has Manage Server permission
// or holds the guild's configured manager role.
func (h *CommandHandlers) isManagerAuthorized(guildID snowflake.ID, member *discord.ResolvedMember) bool {
	if member == nil {
		return false
	}
	if member.Permissions.Has(discord.PermissionManageGuild) {
		return true
	}
	return h.manager.HasManagerRole(guildID, member.Member.RoleIDs)
}

// isCallerAuthorized reports whether the member holds the guild's capture role.
func (h *CommandHandlers) isCallerAuthorized(guildID snowflake.ID, member *discord.ResolvedMember) bool {
	if member == nil {
		return false
	}
	return h.manager.HasCallerRole(guildID, member.Member.RoleIDs)
}

// withMemberButton wraps a button handler that anyone in the guild may press.
// The handler checks the rights its action needs, on every press.
func (h *CommandHandlers) withMemberButton(fn guildButtonHandler) func(discord.ButtonInteractionData, *handler.ComponentEvent) error {
	return func(data discord.ButtonInteractionData, e *handler.ComponentEvent) error {
		guildID, errMsg := requireGuild(h.bundle.For("", e.Locale()), e.GuildID())
		if errMsg != nil {
			return e.CreateMessage(*errMsg)
		}
		return fn(guildID, h.loc(guildID, e.Locale()), data, e)
	}
}
