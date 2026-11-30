package bot

import (
	"context"
	"errors"
	"log/slog"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/manager"
	"go.opentelemetry.io/otel/trace"
)

// handleSetup opens the interactive setup panel as an ephemeral message.
// Blocked while a voice raid is active or starting. Authorization handled by withAdmin middleware.
func (h *CommandHandlers) handleSetup(guildID snowflake.ID, loc *i18n.Localizer, _ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	if h.manager.SetupLocked(guildID) {
		return e.CreateMessage(ephemeral(loc.T("setup.blocked_active_raid")))
	}

	h.manager.EnsureGuildReady(guildID)
	msg, components := h.buildMainSetupMessage(guildID, loc)
	return e.CreateMessage(discord.MessageCreate{
		Content:    msg,
		Components: components,
		Flags:      discord.MessageFlagEphemeral,
	})
}

// handleStartVoiceRaid starts a new voice raid or joins an existing one as a guest.
// Uses deferred responses so the user gets real feedback on success/failure.
// Authorization handled by withManager middleware.
func (h *CommandHandlers) handleStartVoiceRaid(guildID snowflake.ID, loc *i18n.Localizer, data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	status := h.manager.GetStatus(guildID)
	if status.HasActiveSession() {
		return e.CreateMessage(ephemeral(loc.T("raid.already_active")))
	}

	var code ally.Code
	if raw, ok := data.OptString("code"); ok && raw != "" {
		normalized, valid := ally.NormalizeCode(raw)
		if !valid {
			return e.CreateMessage(ephemeral(loc.T("raid.invalid_code")))
		}
		code = normalized
	}
	hasCode := code != ""

	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}

	modeStr, _ := data.OptString("mode")
	priorityMode, priorityGiven := data.OptBool("priority")

	if hasCode && code != "" {
		var mode guild.RaidMode
		switch modeStr {
		case callerModeMany:
			mode = guild.RaidModeAllyCaller
		case callerModeOneMany:
			mode = guild.RaidModeOneManyAllyCaller
		default:
			mode = guild.RaidModeAllyListener
		}
		cmdCtx := e.Ctx
		ctx, cancelFunc := context.WithCancel(trace.ContextWithSpan(context.Background(), trace.SpanFromContext(cmdCtx)))
		go func() {
			h.manager.EnsureGuildReady(guildID)
			if warnings := h.manager.CheckGuildChannelAccess(guildID); len(warnings) > 0 {
				cancelFunc()
				h.followUp(e, loc.T("raid.join_blocked_permissions")+formatAccessWarnings(loc, warnings))
				return
			}
			skipped := formatSkippedSpeakers(loc, h.manager.SpeakersWithMissingChannel(guildID))
			if priorityGiven {
				h.manager.PriorityModeForNextRaid(guildID, priorityMode)
			}
			effectiveMode, err := h.manager.JoinSession(ctx, guildID, cancelFunc, mode, code)
			if err != nil {
				h.manager.ForgetPriorityModeRequest(guildID)
				cancelFunc()
				if errors.Is(err, context.Canceled) {
					slog.InfoContext(cmdCtx, "relay session join stopped while starting",
						slog.String("guildID", guildID.String()))
					h.followUp(e, loc.T("raid.stopped"))
					return
				}
				slog.WarnContext(cmdCtx, "failed to join relay session",
					slog.String("guildID", guildID.String()), slog.Any("err", err))
				if errors.Is(err, manager.ErrNoBoundSpeakers) {
					h.followUp(e, loc.T("raid.no_bound_speakers"))
					return
				}
				if errors.Is(err, manager.ErrNoCallerRole) {
					h.followUp(e, loc.T("raid.no_caller_role"))
					return
				}
				if errors.Is(err, manager.ErrNoDeafenPermission) {
					h.followUp(e, loc.T("raid.no_deafen_permission"))
					return
				}
				if errors.Is(err, manager.ErrJoinLockedOut) {
					h.followUp(e, loc.T("raid.join_locked_out"))
					return
				}
				if errors.Is(err, manager.ErrNoRelaySession) {
					h.followUp(e, loc.T("raid.join_no_session", "Code", code))
					return
				}
				// A raid that came up between the command's pre-check and here,
				// including one this very command raced with.
				if errors.Is(err, manager.ErrSessionExists) {
					h.followUp(e, loc.T("raid.already_active"))
					return
				}
				h.followUp(e, loc.T("raid.join_failed", "Code", code)+skipped)
				return
			}
			h.followUp(e, loc.T("raid.joined", "Code", code, "Mode", effectiveMode.Pretty(loc))+h.priorityLines(guildID, loc)+skipped)
		}()
		return nil
	}

	var mode guild.RaidMode
	switch modeStr {
	case callerModeMany:
		mode = guild.RaidModeGuildCaller
	case callerModeOneMany:
		mode = guild.RaidModeOneManyGuildCaller
	default:
		mode = guild.RaidModeOneCaller
	}

	cmdCtx := e.Ctx
	ctx, cancelFunc := context.WithCancel(trace.ContextWithSpan(context.Background(), trace.SpanFromContext(cmdCtx)))
	go func() {
		h.manager.EnsureGuildReady(guildID)
		if warnings := h.manager.CheckGuildChannelAccess(guildID); len(warnings) > 0 {
			cancelFunc()
			h.followUp(e, loc.T("raid.start_blocked_permissions")+formatAccessWarnings(loc, warnings))
			return
		}
		missing := h.manager.SpeakersWithMissingChannel(guildID)
		skipped := formatSkippedSpeakers(loc, missing)
		if priorityGiven {
			h.manager.PriorityModeForNextRaid(guildID, priorityMode)
		}
		relayCode, err := h.manager.StartVoiceRaid(ctx, guildID, cancelFunc, mode)
		if err != nil {
			h.manager.ForgetPriorityModeRequest(guildID)
			cancelFunc()
			if errors.Is(err, context.Canceled) {
				slog.InfoContext(cmdCtx, "voice raid stopped while starting",
					slog.String("guildID", guildID.String()))
				h.followUp(e, loc.T("raid.stopped"))
				return
			}
			slog.WarnContext(cmdCtx, "failed to start voice raid",
				slog.String("guildID", guildID.String()), slog.Any("err", err))
			if errors.Is(err, manager.ErrNoBoundSpeakers) {
				h.followUp(e, loc.T("raid.no_bound_speakers"))
				return
			}
			if errors.Is(err, manager.ErrSessionExists) {
				h.followUp(e, loc.T("raid.already_active"))
				return
			}
			if errors.Is(err, manager.ErrNoOwnerChannel) {
				h.followUp(e, loc.T("raid.no_owner_channel"))
				return
			}
			if errors.Is(err, manager.ErrNoCallerRole) {
				h.followUp(e, loc.T("raid.no_caller_role"))
				return
			}
			if errors.Is(err, manager.ErrNoDeafenPermission) {
				h.followUp(e, loc.T("raid.no_deafen_permission"))
				return
			}
			h.followUp(e, loc.T("raid.start_failed")+skipped)
			return
		}
		var msg string
		if relayCode != "" {
			msg = loc.T("raid.started_with_code", "Code", relayCode)
		} else {
			msg = loc.T("raid.started")
		}
		// A missing permission already refused the start, so what is left is the
		// role order: the raid works either way, and the tip is appended to the
		// success message rather than blocking it.
		if readiness := h.manager.CheckDeafenReadiness(guildID); !readiness.OK() {
			msg += "\n\n" + loc.T("raid.deafen_unavailable")
		}
		msg += h.speakersJoinedLine(loc, guildID, len(missing))
		msg += h.priorityLines(guildID, loc)
		msg += skipped
		slog.InfoContext(cmdCtx, "voice raid started")
		h.followUpWithStatusButton(e, loc, msg)
	}()

	return nil
}

// speakersJoinedLine reports how many of the speakers the raid tried are now in
// their channels, or nothing when the raid has already ended. Speakers whose
// bound channel is gone are listed separately and not tried, so they are left
// out of the total, which then matches the start log's candidate count.
func (h *CommandHandlers) speakersJoinedLine(loc *i18n.Localizer, guildID snowflake.ID, missingChannel int) string {
	status := h.manager.GetStatus(guildID)
	if status.Session == nil {
		return ""
	}
	ready, _, _ := status.SpeakerCounts()
	tried := max(ready-missingChannel, 0)
	return "\n" + loc.T("raid.speakers_joined", "Joined", len(status.Session.Speakers), "Count", tried)
}

// handleStopVoiceRaid stops the active voice raid.
// Uses a deferred response so the user gets real feedback on success/failure.
// Authorization handled by withManager middleware.
func (h *CommandHandlers) handleStopVoiceRaid(guildID snowflake.ID, loc *i18n.Localizer, _ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	// Deliberately no pre-check for an active session: during the seconds a
	// raid spends starting there is none to find, and the manager aborts that
	// start rather than leaving the operator to ask again once it is up.
	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}

	cmdCtx := e.Ctx
	go func() {
		if err := h.manager.StopVoiceRaid(cmdCtx, guildID); err != nil {
			if errors.Is(err, manager.ErrNoActiveSession) {
				h.followUp(e, loc.T("raid.none_active"))
				return
			}
			slog.WarnContext(cmdCtx, "failed to stop voice raid", slog.String("guildID", guildID.String()), slog.Any("err", err))
			h.followUp(e, loc.T("raid.stop_failed"))
			return
		}
		h.followUp(e, loc.T("raid.stopped"))
	}()

	return nil
}

// handleStatus responds with an ephemeral snapshot of the guild's configuration and
// session state. Authorization handled by withManagerOrCaller middleware; the
// relay code lets another server join the raid, so only managers see it.
func (h *CommandHandlers) handleStatus(guildID snowflake.ID, loc *i18n.Localizer, _ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	return e.CreateMessage(discord.MessageCreate{
		Content:    h.statusContent(guildID, loc, e.Member()),
		Components: h.statusComponents(guildID, loc, e.Member()),
		Flags:      discord.MessageFlagEphemeral,
	})
}

// handleStatusButton answers a click with the current status as its own
// message, leaving the message that carries the button as it was.
func (h *CommandHandlers) handleStatusButton(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	msg := ephemeral(h.statusContent(guildID, loc, e.Member()))
	msg.Components = h.statusComponents(guildID, loc, e.Member())
	return e.CreateMessage(msg)
}

// statusComponents offers managers the priority-mode switch while a raid runs.
func (h *CommandHandlers) statusComponents(guildID snowflake.ID, loc *i18n.Localizer, member *discord.ResolvedMember) []discord.LayoutComponent {
	if !h.manager.HasActiveSession(guildID) || !h.isManagerAuthorized(guildID, member) {
		return nil
	}
	button := discord.NewSecondaryButton(loc.T("btn.priority_turn_on"), "/status/priority/on")
	if h.manager.PriorityMode(guildID) {
		button = discord.NewPrimaryButton(loc.T("btn.priority_turn_off"), "/status/priority/off")
	}
	return []discord.LayoutComponent{discord.NewActionRow(button)}
}

// handlePriorityToggle switches priority mode for the running raid only; the
// /setup default stays as it is.
func (h *CommandHandlers) handlePriorityToggle(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	if !h.isManagerAuthorized(guildID, e.Member()) {
		return e.CreateMessage(ephemeral(loc.T("err.need_manager")))
	}
	if !h.manager.HasActiveSession(guildID) {
		return e.CreateMessage(ephemeral(loc.T("raid.none_active")))
	}
	h.manager.SetPriorityMode(guildID, e.Vars["state"] == "on")
	components := h.statusComponents(guildID, loc, e.Member())
	return e.UpdateMessage(discord.NewMessageUpdate().
		WithContent(h.statusContent(guildID, loc, e.Member())).
		WithComponents(components...))
}

func (h *CommandHandlers) statusContent(guildID snowflake.ID, loc *i18n.Localizer, member *discord.ResolvedMember) string {
	status := h.manager.GetStatus(guildID)
	if !h.isManagerAuthorized(guildID, member) {
		status.AllyCode = ""
	}
	return status.Render(loc)
}

func statusButtonRow(loc *i18n.Localizer) discord.LayoutComponent {
	return discord.NewActionRow(discord.NewSecondaryButton(loc.T("btn.status"), "/status/show"))
}

// followUpWithStatusButton is followUp with a button that shows the status.
func (h *CommandHandlers) followUpWithStatusButton(e *handler.CommandEvent, loc *i18n.Localizer, content string) {
	msg := ephemeral(content)
	msg.Components = []discord.LayoutComponent{statusButtonRow(loc)}
	if _, err := e.CreateFollowupMessage(msg); err != nil {
		slog.Warn("failed to send follow-up message", slog.Any("err", err))
	}
}

// priorityHint tells the manager what callers must do while priority mode is on.
// priorityLines explains priority mode in the reply to a raid start, and warns
// when the capture role cannot send the priority key.
func (h *CommandHandlers) priorityLines(guildID snowflake.ID, loc *i18n.Localizer) string {
	status := h.manager.GetStatus(guildID)
	if !status.PriorityMode {
		return ""
	}
	lines := "\n\n" + loc.T("raid.priority_mode_hint")
	if status.CaptureRoleLacksPriority && status.CallerRoleID != nil {
		lines += "\n" + loc.T("raid.priority_permission_tip", "Role", "<@&"+status.CallerRoleID.String()+">")
	}
	return lines
}

// followUp sends an ephemeral follow-up message after a deferred response.
func (h *CommandHandlers) followUp(e *handler.CommandEvent, content string) {
	if _, err := e.CreateFollowupMessage(ephemeral(content)); err != nil {
		slog.Warn("failed to send follow-up message", slog.Any("err", err))
	}
}
