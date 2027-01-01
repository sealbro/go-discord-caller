package bot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/manager"
	"github.com/sealbro/go-discord-caller/internal/store"
	"go.opentelemetry.io/otel/trace"
)

// handleSetup opens the interactive setup panel as an ephemeral message.
// Blocked while a voice raid is active or starting. Authorization handled by withAdmin middleware.
func (h *CommandHandlers) handleSetup(guildID snowflake.ID, loc *i18n.Localizer, _ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	if h.manager.SetupLocked(guildID) {
		return e.CreateMessage(ephemeral(loc.T("setup.blocked_active_raid")))
	}

	h.manager.EnsureGuildReady(guildID)
	if h.needsWizard(guildID) {
		return h.openWizard(guildID, loc, e)
	}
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
		logCommandRefused(e.Ctx, guildID, data.CommandName(), "raid_active")
		return e.CreateMessage(ephemeral(loc.T("raid.already_active")))
	}

	var code ally.Code
	if raw, ok := data.OptString("code"); ok && raw != "" {
		normalized, valid := ally.NormalizeCode(raw)
		if !valid {
			logCommandRefused(e.Ctx, guildID, data.CommandName(), "invalid_code")
			return e.CreateMessage(ephemeral(loc.T("raid.invalid_code")))
		}
		code = normalized
	}
	hasCode := code != ""

	// An administrator on a server that cannot host a raid yet gets the setup
	// wizard instead of one refusal per missing piece; it ends in a start.
	if !hasCode && h.isAdminAuthorized(e.Member()) {
		h.manager.EnsureGuildReady(guildID)
		if h.needsWizard(guildID) {
			return h.openWizard(guildID, loc, e)
		}
	}

	if err := e.DeferCreateMessage(true); err != nil {
		return err
	}

	modeStr, _ := data.OptString("mode")
	var startOpts []manager.StartOption
	if on, given := data.OptBool("priority"); given {
		startOpts = append(startOpts, manager.WithPriorityMode(on))
	}

	if hasCode && code != "" {
		mode := guestRaidMode(modeStr)
		cmdCtx := e.Ctx
		ctx, cancelFunc := context.WithCancel(trace.ContextWithSpan(context.Background(), trace.SpanFromContext(cmdCtx)))
		go func() {
			h.manager.EnsureGuildReady(guildID)
			if warnings := h.manager.CheckGuildChannelAccess(guildID); len(warnings) > 0 {
				cancelFunc()
				h.logAccessRefusal(cmdCtx, "failed to join relay session", guildID, warnings)
				h.followUpRefusal(e, loc, loc.T("raid.join_blocked_permissions")+formatAccessWarnings(loc, warnings))
				return
			}
			skipped := formatSkippedSpeakers(loc, h.manager.SpeakersWithMissingChannel(guildID))
			effectiveMode, err := h.manager.JoinSession(ctx, guildID, cancelFunc, mode, code, startOpts...)
			if err != nil {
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
					h.followUpNoBoundSpeakers(e, loc, guildID)
					return
				}
				if errors.Is(err, manager.ErrNoCallerRole) {
					h.followUpNoCallerRole(e, loc)
					return
				}
				if errors.Is(err, manager.ErrNoDeafenPermission) {
					h.followUpRefusal(e, loc, loc.T("raid.no_deafen_permission"))
					return
				}
				if errors.Is(err, manager.ErrNoOwnerChannel) {
					h.followUpRefusal(e, loc, loc.T("raid.no_owner_channel"))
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
			h.followUpWithRaidButtons(e, guildID, loc, loc.T("raid.joined", "Code", code, "Mode", effectiveMode.Pretty(loc))+h.priorityLines(guildID, loc)+h.idleStopLine(loc)+skipped)
		}()
		return nil
	}

	if modeStr == "" {
		modeStr = h.manager.DefaultMode(guildID)
	}
	mode := hostRaidMode(modeStr)

	h.startHostRaid(e, e.Ctx, guildID, loc, mode, startOpts)
	return nil
}

// startHostRaid starts a raid hosted by guildID and reports the outcome as a
// follow-up to e, which has already been answered or deferred.
func (h *CommandHandlers) startHostRaid(e interactionReply, cmdCtx context.Context, guildID snowflake.ID, loc *i18n.Localizer, mode guild.RaidMode, startOpts []manager.StartOption) {
	ctx, cancelFunc := context.WithCancel(trace.ContextWithSpan(context.Background(), trace.SpanFromContext(cmdCtx)))
	go func() {
		h.manager.EnsureGuildReady(guildID)
		if warnings := h.manager.CheckGuildChannelAccess(guildID); len(warnings) > 0 {
			cancelFunc()
			h.logAccessRefusal(cmdCtx, "failed to start voice raid", guildID, warnings)
			h.followUpRefusal(e, loc, loc.T("raid.start_blocked_permissions")+formatAccessWarnings(loc, warnings))
			return
		}
		missing := h.manager.SpeakersWithMissingChannel(guildID)
		skipped := formatSkippedSpeakers(loc, missing)
		relayCode, err := h.manager.StartVoiceRaid(ctx, guildID, cancelFunc, mode, startOpts...)
		if err != nil {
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
				h.followUpNoBoundSpeakers(e, loc, guildID)
				return
			}
			if errors.Is(err, manager.ErrSessionExists) {
				h.followUp(e, loc.T("raid.already_active"))
				return
			}
			if errors.Is(err, manager.ErrNoOwnerChannel) {
				h.followUpNoOwnerChannel(e, loc)
				return
			}
			if errors.Is(err, manager.ErrNoCallerRole) {
				h.followUpNoCallerRole(e, loc)
				return
			}
			if errors.Is(err, manager.ErrNoDeafenPermission) {
				h.followUpRefusal(e, loc, loc.T("raid.no_deafen_permission"))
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
		msg += h.raidModeLine(loc, guildID)
		// A missing permission already refused the start, so what is left is the
		// role order: the raid works either way, and the tip is appended to the
		// success message rather than blocking it.
		if readiness := h.manager.CheckDeafenReadiness(guildID); !readiness.OK() {
			msg += "\n\n" + loc.T("raid.deafen_unavailable")
		}
		msg += h.speakersJoinedLine(loc, guildID, len(missing))
		if warning := h.callerRoleWarning(guildID, loc); warning != "" {
			msg += "\n\n" + warning
		}
		msg += h.priorityLines(guildID, loc)
		msg += h.idleStopLine(loc)
		msg += skipped
		slog.InfoContext(cmdCtx, "voice raid started")
		h.followUpWithRaidButtons(e, guildID, loc, msg)
	}()
}

var errMissingChannelPermissions = errors.New("missing channel permissions")

// idleStopLine says when an idle raid will stop by itself, so the stop is never
// a surprise. Part minutes round up: the watcher never stops earlier.
func (h *CommandHandlers) idleStopLine(loc *i18n.Localizer) string {
	timeout := h.manager.SessionIdleTimeout()
	if timeout <= 0 {
		return ""
	}
	minutes := int((timeout + time.Minute - 1) / time.Minute)
	return "\n\n" + loc.T("raid.idle_stop", "Count", minutes)
}

func (h *CommandHandlers) logAccessRefusal(ctx context.Context, msg string, guildID snowflake.ID, denied []manager.ChannelAccessWarning) {
	ownerID := h.manager.OwnerBotID()
	ownerDenied := slices.ContainsFunc(denied, func(w manager.ChannelAccessWarning) bool { return w.BotID == ownerID })
	speakersDenied := len(denied)
	if ownerDenied {
		speakersDenied--
	}
	slog.WarnContext(ctx, msg,
		slog.String("guildID", guildID.String()),
		slog.Any("err", errMissingChannelPermissions),
		slog.Bool("ownerDenied", ownerDenied),
		slog.Int("speakersDenied", speakersDenied))
}

// raidModeLine names the mode the raid runs in, which /start may have taken
// from the server's default, or nothing when the raid has already ended.
func (h *CommandHandlers) raidModeLine(loc *i18n.Localizer, guildID snowflake.ID) string {
	status := h.manager.GetStatus(guildID)
	if status.Session == nil {
		return ""
	}
	return fmt.Sprintf("\n**%s:** %s", loc.T("status.raid_mode"), status.Session.Mode.Pretty(loc))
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
	go h.followUp(e, h.stopRaid(cmdCtx, guildID, loc))

	return nil
}

// stopRaid stops the guild's raid and returns the reply for whoever asked.
func (h *CommandHandlers) stopRaid(ctx context.Context, guildID snowflake.ID, loc *i18n.Localizer) string {
	err := h.manager.StopVoiceRaid(ctx, guildID)
	switch {
	case err == nil:
		return loc.T("raid.stopped")
	case errors.Is(err, manager.ErrNoActiveSession):
		return loc.T("raid.none_active")
	default:
		slog.WarnContext(ctx, "failed to stop voice raid", slog.String("guildID", guildID.String()), slog.Any("err", err))
		return loc.T("raid.stop_failed")
	}
}

// handleStopButton stops the raid from a start or status message and replaces
// that message with the outcome, since its buttons no longer apply.
func (h *CommandHandlers) handleStopButton(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	if !h.isManagerAuthorized(guildID, e.Member()) {
		return e.CreateMessage(ephemeral(loc.T("err.need_manager")))
	}
	if err := e.DeferUpdateMessage(); err != nil {
		return err
	}
	ctx := e.Ctx
	go func() {
		reply := h.stopRaid(ctx, guildID, loc)
		update := discord.NewMessageUpdate().WithContent(reply).ClearComponents()
		if _, err := e.UpdateInteractionResponse(update); err != nil {
			slog.Warn("failed to update message after stop", slog.Any("err", err))
		}
	}()
	return nil
}

// handleStatus responds with an ephemeral status shaped by who is asking: see
// statusViewer.
func (h *CommandHandlers) handleStatus(guildID snowflake.ID, loc *i18n.Localizer, _ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	content, components := h.statusMessage(guildID, loc, e.Member())
	return e.CreateMessage(discord.MessageCreate{
		Content:    content,
		Components: components,
		Flags:      discord.MessageFlagEphemeral,
	})
}

// handlePriorityToggle switches priority mode for the running raid only; the
// /setup default stays as it is.
func (h *CommandHandlers) handlePriorityToggle(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	if !h.isManagerAuthorized(guildID, e.Member()) {
		return e.CreateMessage(ephemeral(loc.T("err.need_manager")))
	}
	if !h.manager.SetPriorityMode(guildID, e.Vars["state"] == "on") {
		return e.CreateMessage(ephemeral(loc.T("raid.none_active")))
	}
	return h.redrawStatus(guildID, loc, e)
}

func statusButton(loc *i18n.Localizer) discord.ButtonComponent {
	return discord.NewSecondaryButton(loc.T("btn.status"), "/status/show")
}

func stopButton(loc *i18n.Localizer) discord.ButtonComponent {
	return discord.NewDangerButton(loc.T("btn.stop"), "/status/stop")
}

// followUpWithRaidButtons is followUp with buttons to show the status and to
// stop the raid that just started or was joined.
func (h *CommandHandlers) followUpWithRaidButtons(e interactionReply, guildID snowflake.ID, loc *i18n.Localizer, content string) {
	msg := ephemeral(content)
	buttons := []discord.ActionRowSubComponent{statusButton(loc)}
	if _, suggested := h.manager.SuggestPriority(guildID); suggested {
		buttons = append(buttons, discord.NewPrimaryButton(loc.T("btn.priority_turn_on"), "/priority/on"))
	}
	buttons = append(buttons, stopButton(loc))
	msg.Components = []discord.LayoutComponent{discord.NewActionRow(buttons...)}
	if _, err := e.CreateFollowupMessage(msg); err != nil {
		slog.Warn("failed to send follow-up message", slog.Any("err", err))
	}
}

// priorityLines explains priority mode in the reply to a raid start, and warns
// when the capture role cannot send the priority key. With priority off, it
// suggests it when the raid has more callers than its bots carry well.
func (h *CommandHandlers) priorityLines(guildID snowflake.ID, loc *i18n.Localizer) string {
	if !h.manager.PriorityMode(guildID) {
		if suggestion := h.prioritySuggestion(guildID, loc); suggestion != "" {
			return "\n\n" + suggestion + "\n" + loc.T("priority.desktop_only")
		}
		return ""
	}
	lines := "\n\n" + loc.T("raid.priority_mode_hint") + "\n" + loc.T("priority.desktop_only")
	if role, lacks := h.manager.CaptureRoleWithoutPriority(guildID); lacks {
		lines += "\n" + loc.T("raid.priority_permission_tip", "Role", "<@&"+role.String()+">")
	}
	return lines
}

// prioritySuggestion suggests priority mode for guildID's raid, with the
// keybind callers set first and a warning when the capture role lacks Priority
// Speaker; empty when the raid does not need it.
func (h *CommandHandlers) prioritySuggestion(guildID snowflake.ID, loc *i18n.Localizer) string {
	s, ok := h.manager.SuggestPriority(guildID)
	if !ok {
		return ""
	}
	lines := loc.T("priority.suggest", "Callers", s.Callers, "Bots", s.Bots) + "\n" + loc.T("priority.suggest_setup")
	if s.RoleLacksPriority != 0 {
		lines += "\n" + loc.T("raid.priority_permission_tip", "Role", "<@&"+s.RoleLacksPriority.String()+">")
	}
	return lines
}

// callerRoleWarning asks managers to keep the caller role to those who should
// be heard, naming a relayed channel where most members hold it; empty when
// none does.
func (h *CommandHandlers) callerRoleWarning(guildID snowflake.ID, loc *i18n.Localizer) string {
	b, tooBroad := h.manager.CallerRoleTooBroad(guildID)
	if !tooBroad {
		return ""
	}
	return loc.T("raid.caller_role_broad", "Holders", b.Holders, "Members", b.Members, "Channel", "<#"+b.ChannelID.String()+">")
}

// followUpNoCallerRole refuses a raid that has no caller role. An administrator
// gets a role select in the reply to bind one without opening /setup. Anyone
// else only gets the hint, since binding roles needs Administrator.
func (h *CommandHandlers) followUpNoCallerRole(e interactionReply, loc *i18n.Localizer) {
	if !h.isAdminAuthorized(e.Member()) {
		h.followUpRefusal(e, loc, loc.T("raid.no_caller_role"))
		return
	}
	rows := []discord.LayoutComponent{
		discord.NewActionRow(discord.NewRoleSelectMenu(refusalRoleMenuID, loc.T("setup.select_caller_role")).WithMinValues(1)),
	}
	h.followUpComponents(e, loc.T("raid.no_caller_role_pick"), append(rows, h.buttonRow(loc)...)...)
}

// followUpNoBoundSpeakers refuses a raid with no speaker ready to join. An
// administrator gets the button that fixes it: an invite when no speaker bot is
// in the server yet, otherwise the Bind Speakers page.
func (h *CommandHandlers) followUpNoBoundSpeakers(e interactionReply, loc *i18n.Localizer, guildID snowflake.ID) {
	if !h.isAdminAuthorized(e.Member()) {
		h.followUpRefusal(e, loc, loc.T("raid.no_bound_speakers"))
		return
	}
	if len(h.manager.GetStatus(guildID).Speakers) == 0 {
		if botID, ok := h.manager.NextSpeakerID(guildID); ok {
			h.followUpComponents(e, loc.T("raid.no_speakers_invite"),
				h.buttonRow(loc, discord.NewLinkButton(loc.T("btn.invite"), installURL(botID, guildID)))...)
			return
		}
		h.followUpRefusal(e, loc, loc.T("raid.no_bound_speakers"))
		return
	}
	h.followUpComponents(e, loc.T("raid.no_bound_speakers"),
		h.buttonRow(loc, discord.NewPrimaryButton(loc.T("btn.bind_speakers"), "/speakers/page/0"))...)
}

// interactionReply is an answered or deferred interaction that can still send
// follow-up messages: a slash command or a component.
type interactionReply interface {
	CreateFollowupMessage(discord.MessageCreate, ...rest.RequestOpt) (*discord.Message, error)
	Member() *discord.ResolvedMember
}

// followUpNoOwnerChannel refuses a raid whose owner bot has no channel. An
// administrator can continue in the setup wizard, which asks for it.
func (h *CommandHandlers) followUpNoOwnerChannel(e interactionReply, loc *i18n.Localizer) {
	if !h.isAdminAuthorized(e.Member()) {
		h.followUpRefusal(e, loc, loc.T("raid.no_owner_channel"))
		return
	}
	h.followUpComponents(e, loc.T("raid.no_owner_channel"),
		h.buttonRow(loc, discord.NewPrimaryButton(loc.T("btn.continue_setup"), wizardRefreshID))...)
}

// followUpRefusal sends a refusal the reader can fix by setting the server up,
// with a link to the setup guide when one is configured.
func (h *CommandHandlers) followUpRefusal(e interactionReply, loc *i18n.Localizer, content string) {
	h.followUpComponents(e, content, h.buttonRow(loc)...)
}

func (h *CommandHandlers) followUpComponents(e interactionReply, content string, rows ...discord.LayoutComponent) {
	msg := ephemeral(content)
	msg.Components = rows
	if _, err := e.CreateFollowupMessage(msg); err != nil {
		slog.Warn("failed to send follow-up message", slog.Any("err", err))
	}
}

// handleRefusalRoleMenu binds the caller role picked in a refused start's reply
// and replaces the reply, whose select no longer applies.
func (h *CommandHandlers) handleRefusalRoleMenu(guildID snowflake.ID, loc *i18n.Localizer, data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	if h.manager.SetupLocked(guildID) {
		return e.CreateMessage(ephemeral(loc.T("setup.blocked_active_raid")))
	}
	roleData, ok := data.(discord.RoleSelectMenuInteractionData)
	if !ok {
		return e.CreateMessage(ephemeral(loc.T("err.unexpected_data_type")))
	}
	roles := roleData.Roles()
	if len(roles) == 0 {
		return e.CreateMessage(ephemeral(loc.T("raid.no_caller_role_pick")))
	}
	if !isBindableRole(guildID, roles[0]) {
		return e.CreateMessage(ephemeral(loc.T("err.role_not_bindable")))
	}
	h.manager.BindRole(guildID, store.RoleTypeCaller, roles[0].ID)
	return e.UpdateMessage(discord.NewMessageUpdate().
		WithContent(loc.T("raid.caller_role_bound", "Role", "<@&"+roles[0].ID.String()+">")).
		ClearComponents())
}

// followUp sends an ephemeral follow-up message after a deferred response.
func (h *CommandHandlers) followUp(e interactionReply, content string) {
	if _, err := e.CreateFollowupMessage(ephemeral(content)); err != nil {
		slog.Warn("failed to send follow-up message", slog.Any("err", err))
	}
}
