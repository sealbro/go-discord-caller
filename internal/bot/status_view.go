package bot

import (
	"fmt"
	"slices"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/manager"
)

// statusViewer is who is asking for /status. Rights add up: a manager who
// holds the caller role sees both parts.
type statusViewer struct {
	admin, manager, caller bool
	voice                  manager.ViewerVoice
}

func (h *CommandHandlers) statusViewerOf(guildID snowflake.ID, member *discord.ResolvedMember) statusViewer {
	v := statusViewer{
		admin:  h.isAdminAuthorized(member),
		caller: h.isCallerAuthorized(guildID, member),
	}
	v.manager = v.admin || h.isManagerAuthorized(guildID, member)
	if member != nil {
		v.voice = h.manager.ViewerVoice(guildID, member.User.ID)
	}
	return v
}

func (h *CommandHandlers) statusMessage(guildID snowflake.ID, loc *i18n.Localizer, member *discord.ResolvedMember) (string, []discord.LayoutComponent) {
	status := h.manager.GetStatus(guildID)
	v := h.statusViewerOf(guildID, member)
	return h.statusContent(status, v, loc), h.statusComponents(guildID, status, v, loc)
}

// statusContent is today's full status for managers, and a summary of the raid
// for everyone else, followed by what the viewer's own place in voice means.
// The relay code lets another server join the raid, so only managers see it.
func (h *CommandHandlers) statusContent(status guild.Status, v statusViewer, loc *i18n.Localizer) string {
	if !v.manager {
		return raidSummary(status, loc) + youLines(status, v, loc)
	}
	content := status.Render(loc)
	if status.Session == nil {
		return content
	}
	content += "\n" + loc.T("priority.desktop_only") + "\n"
	if lines := youLines(status, v, loc); lines != "" {
		content += "\n" + lines
	}
	return content
}

// raidSummary is what a member without a manager's rights sees of the raid.
func raidSummary(status guild.Status, loc *i18n.Localizer) string {
	if status.Session == nil {
		return fmt.Sprintf("**%s:** %s\n", loc.T("status.raid"), loc.T("status.raid_inactive"))
	}
	return fmt.Sprintf("**%s:** %s\n", loc.T("status.raid"), loc.T("status.summary_active",
		"Mode", status.Session.Mode.Pretty(loc), "N", len(raidChannels(status))))
}

// raidChannels returns the distinct channels the raid's bots are bound to.
func raidChannels(status guild.Status) []snowflake.ID {
	var channels []snowflake.ID
	add := func(botID snowflake.ID) {
		if chID, ok := status.BoundChannels[botID]; ok && !slices.Contains(channels, chID) {
			channels = append(channels, chID)
		}
	}
	add(status.OwnerUserID)
	for _, sp := range status.Session.Speakers {
		add(sp.ID)
	}
	return channels
}

// youLines tells the viewer what their voice channel does in the raid and,
// for a caller or anyone in a relayed channel, whether they are heard. A
// viewer out of voice gets no channel line: a caller learns it from the heard
// line, and anyone else has nothing to be told.
func youLines(status guild.Status, v statusViewer, loc *i18n.Localizer) string {
	if status.Session == nil {
		return ""
	}
	var lines []string
	channel := "<#" + v.voice.ChannelID.String() + ">"
	switch {
	case v.voice.ChannelID == 0:
	case !v.voice.InRaid:
		lines = append(lines, loc.T("status.you_channel_outside", "Channel", channel))
	case v.voice.Captured:
		lines = append(lines, loc.T("status.you_channel_relayed", "Channel", channel))
	default:
		lines = append(lines, loc.T("status.you_channel_listen", "Channel", channel))
	}
	if heard := heardLine(status, v, loc); heard != "" {
		lines = append(lines, heard)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// heardLine answers "am I heard right now?" with the first reason that stops
// it. A member without the caller role is told only when they sit in a
// relayed channel, where the question comes up.
func heardLine(status guild.Status, v statusViewer, loc *i18n.Localizer) string {
	if !v.caller {
		if !v.voice.Captured || status.CallerRoleID == nil {
			return ""
		}
		return loc.T("status.heard_no_role", "Role", "<@&"+status.CallerRoleID.String()+">")
	}
	switch {
	case v.voice.Muted:
		return loc.T("status.heard_no_muted")
	case v.voice.ChannelID == 0:
		return loc.T("status.heard_no_voice")
	case !v.voice.InRaid:
		return loc.T("status.heard_no_outside")
	case !v.voice.Captured:
		return loc.T("status.heard_no_listen")
	case status.PriorityMode:
		return loc.T("status.heard_priority")
	default:
		return loc.T("status.heard_yes")
	}
}

// statusComponents offers a refresh to everyone; during a raid a caller gets
// Mute me / Unmute me, and a manager the priority switch, stop and the callers
// list. An administrator also gets the setup wizard when the setup is
// incomplete.
func (h *CommandHandlers) statusComponents(guildID snowflake.ID, status guild.Status, v statusViewer, loc *i18n.Localizer) []discord.LayoutComponent {
	buttons := []discord.ActionRowSubComponent{statusButton(loc)}
	if status.Session != nil && v.caller {
		mute := discord.NewSecondaryButton(loc.T("btn.mute_me"), "/status/mute/on")
		if v.voice.Muted {
			mute = discord.NewPrimaryButton(loc.T("btn.unmute_me"), "/status/mute/off")
		}
		buttons = append(buttons, mute)
	}
	if status.Session != nil && v.manager {
		priority := discord.NewSecondaryButton(loc.T("btn.priority_turn_on"), "/status/priority/on")
		if h.manager.PriorityMode(guildID) {
			priority = discord.NewPrimaryButton(loc.T("btn.priority_turn_off"), "/status/priority/off")
		}
		buttons = append(buttons, priority, discord.NewSecondaryButton(loc.T("btn.callers"), "/status/callers"), stopButton(loc))
	}
	rows := []discord.LayoutComponent{discord.NewActionRow(buttons...)}
	if v.admin && setupIncomplete(status) {
		rows = append(rows, discord.NewActionRow(discord.NewPrimaryButton(loc.T("btn.continue_setup"), wizardRefreshID)))
	}
	return rows
}

// setupIncomplete reports whether a raid cannot start, or would start with a
// bot left out, until someone with Administrator changes the setup.
func setupIncomplete(status guild.Status) bool {
	ready, _, unbound := status.SpeakerCounts()
	_, ownerBound := status.BoundChannels[status.OwnerUserID]
	return status.CallerRoleID == nil || ready == 0 || unbound > 0 || !ownerBound
}

// handleStatusButton redraws the message it sits on with the current status,
// so repeated clicks refresh one message instead of piling up new ones.
func (h *CommandHandlers) handleStatusButton(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	return h.redrawStatus(guildID, loc, e)
}

func (h *CommandHandlers) redrawStatus(guildID snowflake.ID, loc *i18n.Localizer, e *handler.ComponentEvent) error {
	content, components := h.statusMessage(guildID, loc, e.Member())
	return e.UpdateMessage(discord.NewMessageUpdate().WithContent(content).WithComponents(components...))
}

// handleMuteToggle mutes or unmutes the caller who pressed it, for the running
// raid only.
func (h *CommandHandlers) handleMuteToggle(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	if !h.isCallerAuthorized(guildID, e.Member()) {
		return e.CreateMessage(ephemeral(loc.T("err.need_caller")))
	}
	if !h.manager.SetCallerMuted(guildID, e.Member().User.ID, e.Vars["state"] == "on") {
		return e.CreateMessage(ephemeral(loc.T("raid.none_active")))
	}
	return h.redrawStatus(guildID, loc, e)
}

// handleCallersButton lists the raid's callers in this server, active and
// muted, for a manager. Other servers in the session are only counted: their
// members are not this server's to name.
func (h *CommandHandlers) handleCallersButton(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	if !h.isAdminAuthorized(e.Member()) && !h.isManagerAuthorized(guildID, e.Member()) {
		return e.CreateMessage(ephemeral(loc.T("err.need_manager")))
	}
	callers, ok := h.manager.RaidCallers(guildID)
	if !ok {
		return e.CreateMessage(ephemeral(loc.T("raid.none_active")))
	}
	msg := ephemeral(callersContent(callers, loc))
	msg.AllowedMentions = &discord.AllowedMentions{}
	return e.CreateMessage(msg)
}

func callersContent(callers manager.RaidCallers, loc *i18n.Localizer) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "**%s**\n", loc.T("callers.title"))
	fmt.Fprintf(&sb, "%s\n", loc.T("callers.active", "N", len(callers.Active), "Users", mentionList(callers.Active, loc)))
	fmt.Fprintf(&sb, "%s\n", loc.T("callers.muted", "N", len(callers.Muted), "Users", mentionList(callers.Muted, loc)))
	if len(callers.Allies) > 0 {
		fmt.Fprintf(&sb, "\n**%s**\n", loc.T("callers.allies_title"))
		for _, a := range callers.Allies {
			fmt.Fprintf(&sb, "- %s\n", loc.T("callers.ally_line",
				"Server", guild.EscapeMarkdown(a.GuildName), "Active", a.Active, "Muted", a.Muted))
		}
	}
	return sb.String()
}

func mentionList(ids []snowflake.ID, loc *i18n.Localizer) string {
	if len(ids) == 0 {
		return loc.T("callers.nobody")
	}
	mentions := make([]string, len(ids))
	for i, id := range ids {
		mentions[i] = "<@" + id.String() + ">"
	}
	return strings.Join(mentions, ", ")
}
