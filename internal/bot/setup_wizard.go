package bot

import (
	"log/slog"
	"sync"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/store"
)

// wizardTokenTTL is how long the bot can edit a wizard message after the last
// interaction on it: Discord accepts an interaction token for 15 minutes.
const wizardTokenTTL = 14 * time.Minute

const (
	wizardRoleID         = "/wizard/role"
	wizardOwnerChannelID = "/wizard/owner-channel"
	wizardRefreshID      = "/wizard/refresh"
	wizardStartID        = "/wizard/start"
	wizardFullSetupID    = "/speakers/menu"
)

const wizardSpeakerChannelRoute = "/wizard/speaker-channel/{speakerID}"

func wizardSpeakerChannelID(speakerID snowflake.ID) string {
	return "/wizard/speaker-channel/" + speakerID.String()
}

type wizardStep int

const (
	wizardStepRole wizardStep = iota + 1
	wizardStepOwnerChannel
	wizardStepSpeakers
	wizardStepReady
)

const wizardSteps = int(wizardStepReady)

// wizardMessage is the open wizard of one guild: how to edit its message from
// outside an interaction, which is how a joining speaker moves it on.
type wizardMessage struct {
	edit    func(discord.MessageUpdate) error
	loc     *i18n.Localizer
	expires time.Time
}

type setupWizards struct {
	mu      sync.Mutex
	byGuild map[snowflake.ID]*wizardMessage
}

// remember records the latest interaction on guildID's wizard, whose token is
// what a later edit uses.
func (w *setupWizards) remember(guildID snowflake.ID, loc *i18n.Localizer, edit func(discord.MessageUpdate) error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.byGuild == nil {
		w.byGuild = make(map[snowflake.ID]*wizardMessage)
	}
	msg := w.byGuild[guildID]
	if msg == nil {
		msg = &wizardMessage{}
		w.byGuild[guildID] = msg
	}
	msg.edit, msg.loc, msg.expires = edit, loc, time.Now().Add(wizardTokenTTL)
}

func (w *setupWizards) forget(guildID snowflake.ID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.byGuild, guildID)
}

// open returns guildID's wizard while its message can still be edited.
func (w *setupWizards) open(guildID snowflake.ID) (wizardMessage, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	msg := w.byGuild[guildID]
	if msg == nil {
		return wizardMessage{}, false
	}
	if time.Now().After(msg.expires) {
		delete(w.byGuild, guildID)
		return wizardMessage{}, false
	}
	return *msg, true
}

// wizardState is what the wizard derives from the guild's setup each time it
// renders, so it stays right however the setup changed meanwhile.
type wizardState struct {
	step    wizardStep
	ready   int            // enabled speakers with a channel
	unbound *guild.Speaker // a speaker that still needs a channel
}

// missing names what the wizard asks for, for the logs.
func (st wizardState) missing() string {
	switch {
	case st.step == wizardStepRole:
		return "caller_role"
	case st.step == wizardStepOwnerChannel:
		return "owner_channel"
	case st.step == wizardStepSpeakers && st.unbound != nil:
		return "speaker_channel"
	case st.step == wizardStepSpeakers:
		return "speaker"
	default:
		return "nothing"
	}
}

func (h *CommandHandlers) wizardState(guildID snowflake.ID) wizardState {
	status := h.manager.GetStatus(guildID)
	var st wizardState
	for _, sp := range status.GetSortedSpeakers() {
		_, bound := h.manager.GetBoundChannel(guildID, sp.ID)
		switch {
		case bound && sp.Enabled:
			st.ready++
		case !bound && st.unbound == nil:
			st.unbound = sp
		}
	}
	_, ownerBound := h.manager.GetBoundChannel(guildID, h.manager.OwnerBotID())
	switch {
	case status.CallerRoleID == nil:
		st.step = wizardStepRole
	case !ownerBound:
		st.step = wizardStepOwnerChannel
	case st.ready == 0:
		st.step = wizardStepSpeakers
	default:
		st.step = wizardStepReady
	}
	return st
}

// needsWizard reports whether a raid cannot start yet, which is when /setup
// opens the wizard instead of the full menu.
func (h *CommandHandlers) needsWizard(guildID snowflake.ID) bool {
	return h.wizardState(guildID).step != wizardStepReady
}

func botMention(id snowflake.ID) string { return "<@" + id.String() + ">" }

func (h *CommandHandlers) buildWizardMessage(guildID snowflake.ID, loc *i18n.Localizer) (string, []discord.LayoutComponent) {
	st := h.wizardState(guildID)
	header := loc.T("wizard.title", "Step", int(st.step), "Steps", wizardSteps) + "\n"
	footer := h.buttonRow(loc, discord.NewSecondaryButton(loc.T("btn.full_setup"), wizardFullSetupID))[0]

	switch st.step {
	case wizardStepRole:
		return header + loc.T("wizard.role"), []discord.LayoutComponent{
			discord.NewActionRow(discord.NewRoleSelectMenu(wizardRoleID, loc.T("setup.select_caller_role")).WithMinValues(1)),
			footer,
		}
	case wizardStepOwnerChannel:
		return header + loc.T("wizard.owner_channel", "Bot", botMention(h.manager.OwnerBotID())), []discord.LayoutComponent{
			discord.NewActionRow(discord.NewChannelSelectMenu(wizardOwnerChannelID, loc.T("setup.bind_caller_placeholder")).
				WithChannelTypes(discord.ChannelTypeGuildVoice).WithMinValues(1)),
			footer,
		}
	case wizardStepSpeakers:
		if st.unbound != nil {
			return header + loc.T("wizard.speaker_channel", "Bot", botMention(st.unbound.ID)), []discord.LayoutComponent{
				discord.NewActionRow(discord.NewChannelSelectMenu(wizardSpeakerChannelID(st.unbound.ID),
					loc.T("setup.bind_speaker_placeholder", "Username", st.unbound.Username)).
					WithChannelTypes(discord.ChannelTypeGuildVoice).WithMinValues(1)),
				footer,
			}
		}
		var buttons []discord.ActionRowSubComponent
		text := loc.T("wizard.invite")
		if botID, ok := h.manager.NextSpeakerID(guildID); ok {
			buttons = append(buttons,
				discord.NewLinkButton(loc.T("btn.invite"), installURL(botID, guildID)),
				discord.NewSecondaryButton(loc.T("btn.wizard_refresh"), wizardRefreshID),
			)
		} else {
			text = loc.T("wizard.no_more_speakers")
		}
		components := []discord.LayoutComponent{footer}
		if len(buttons) > 0 {
			components = append([]discord.LayoutComponent{discord.NewActionRow(buttons...)}, components...)
		}
		return header + text, components
	default:
		return header + loc.T("wizard.ready", "Ready", st.ready), h.buttonRow(loc,
			discord.NewSuccessButton(loc.T("btn.wizard_start"), wizardStartID),
			discord.NewSecondaryButton(loc.T("btn.full_setup"), wizardFullSetupID),
		)
	}
}

// openWizard answers /setup or /start with the wizard.
func (h *CommandHandlers) openWizard(guildID snowflake.ID, loc *i18n.Localizer, e *handler.CommandEvent) error {
	h.wizards.forget(guildID)
	msg, components := h.buildWizardMessage(guildID, loc)
	if err := e.CreateMessage(discord.MessageCreate{Content: msg, Components: components, Flags: discord.MessageFlagEphemeral}); err != nil {
		return err
	}
	h.wizards.remember(guildID, loc, editResponse(e.UpdateInteractionResponse))
	slog.InfoContext(e.Ctx, "setup wizard opened",
		slog.String("guildID", guildID.String()),
		slog.String("command", e.Data.CommandName()),
		slog.String("missing", h.wizardState(guildID).missing()))
	return nil
}

// showWizard redraws the wizard on the message a component of it was used on.
func (h *CommandHandlers) showWizard(guildID snowflake.ID, loc *i18n.Localizer, e *handler.ComponentEvent) error {
	msg, components := h.buildWizardMessage(guildID, loc)
	if err := e.UpdateMessage(discord.NewMessageUpdate().WithContent(msg).WithComponents(components...)); err != nil {
		return err
	}
	h.wizards.remember(guildID, loc, editResponse(e.UpdateInteractionResponse))
	return nil
}

func editResponse(update func(discord.MessageUpdate, ...rest.RequestOpt) (*discord.Message, error)) func(discord.MessageUpdate) error {
	return func(u discord.MessageUpdate) error {
		_, err := update(u)
		return err
	}
}

// SpeakerJoined moves guildID's open wizard, and its open Add Speaker page, on
// when a speaker bot joins the server, so the admin does not have to press
// anything.
func (h *CommandHandlers) SpeakerJoined(guildID, userID snowflake.ID) {
	sp, registered := h.manager.GetStatus(guildID).Speakers[userID]
	if !registered || h.manager.SetupLocked(guildID) {
		return
	}
	if wiz, ok := h.wizards.open(guildID); ok {
		msg, components := h.buildWizardMessage(guildID, wiz.loc)
		if err := wiz.edit(discord.NewMessageUpdate().WithContent(msg).WithComponents(components...)); err != nil {
			slog.Warn("failed to update setup wizard after a speaker joined",
				slog.String("guildID", guildID.String()), slog.Any("err", err))
		}
	}
	if page, ok := h.addSpeakerPages.open(guildID); ok {
		h.addSpeakerPages.forget(guildID)
		msg, components := h.buildSpeakerAddedMessage(guildID, page.loc, sp)
		if err := page.edit(discord.NewMessageUpdate().WithContent(msg).WithComponents(components...)); err != nil {
			slog.Warn("failed to update the add speaker page after a speaker joined",
				slog.String("guildID", guildID.String()), slog.Any("err", err))
		}
	}
}

func (h *CommandHandlers) handleWizardRole(guildID snowflake.ID, loc *i18n.Localizer, data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	if h.manager.SetupLocked(guildID) {
		return e.CreateMessage(ephemeral(loc.T("setup.blocked_active_raid")))
	}
	roleData, ok := data.(discord.RoleSelectMenuInteractionData)
	if !ok {
		return e.CreateMessage(ephemeral(loc.T("err.unexpected_data_type")))
	}
	roles := roleData.Roles()
	if len(roles) == 0 {
		return h.showWizard(guildID, loc, e)
	}
	if !isBindableRole(guildID, roles[0]) {
		return e.CreateMessage(ephemeral(loc.T("err.role_not_bindable")))
	}
	h.manager.BindRole(guildID, store.RoleTypeCaller, roles[0].ID)
	return h.showWizard(guildID, loc, e)
}

func (h *CommandHandlers) handleWizardOwnerChannel(guildID snowflake.ID, loc *i18n.Localizer, data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	if h.manager.SetupLocked(guildID) {
		return e.CreateMessage(ephemeral(loc.T("setup.blocked_active_raid")))
	}
	channelData, ok := data.(discord.ChannelSelectMenuInteractionData)
	if !ok {
		return e.CreateMessage(ephemeral(loc.T("err.unexpected_data_type")))
	}
	return h.bindWizardChannel(guildID, loc, channelData, e, h.manager.OwnerBotID())
}

func (h *CommandHandlers) handleWizardSpeakerChannel(guildID snowflake.ID, loc *i18n.Localizer, data discord.SelectMenuInteractionData, e *handler.ComponentEvent) error {
	if h.manager.SetupLocked(guildID) {
		return e.CreateMessage(ephemeral(loc.T("setup.blocked_active_raid")))
	}
	channelData, ok := data.(discord.ChannelSelectMenuInteractionData)
	if !ok {
		return e.CreateMessage(ephemeral(loc.T("err.unexpected_data_type")))
	}
	speakerID, err := snowflake.Parse(e.Vars["speakerID"])
	if err != nil {
		return e.CreateMessage(ephemeral(loc.T("err.invalid_speaker_id")))
	}
	sp, registered := h.manager.GetStatus(guildID).Speakers[speakerID]
	if !registered {
		return e.CreateMessage(ephemeral(loc.T("err.speaker_not_found")))
	}
	if !sp.Enabled {
		if err := h.manager.ToggleSpeaker(guildID, speakerID, true); err != nil {
			return e.CreateMessage(ephemeral(loc.T("err.toggle_failed")))
		}
	}
	return h.bindWizardChannel(guildID, loc, channelData, e, speakerID)
}

func (h *CommandHandlers) bindWizardChannel(guildID snowflake.ID, loc *i18n.Localizer, data discord.ChannelSelectMenuInteractionData, e *handler.ComponentEvent, botID snowflake.ID) error {
	if channels := data.Channels(); len(channels) > 0 {
		if err := h.manager.BindChannel(guildID, botID, channels[0].ID); err != nil {
			return h.bindChannelError(loc, e, err)
		}
	}
	return h.showWizard(guildID, loc, e)
}

func (h *CommandHandlers) handleWizardRefresh(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	return h.showWizard(guildID, loc, e)
}

// handleWizardStart starts the first raid in Many callers mode, where every
// channel hears every other, so a new server hears the relay working at once.
func (h *CommandHandlers) handleWizardStart(guildID snowflake.ID, loc *i18n.Localizer, _ discord.ButtonInteractionData, e *handler.ComponentEvent) error {
	if h.manager.SetupLocked(guildID) {
		return e.CreateMessage(ephemeral(loc.T("raid.already_active")))
	}
	h.wizards.forget(guildID)
	if err := e.UpdateMessage(discord.NewMessageUpdate().
		WithContent(loc.T("wizard.starting")).
		ClearComponents()); err != nil {
		return err
	}
	h.startHostRaid(e, e.Ctx, guildID, loc, guild.RaidModeGuildCaller, nil)
	return nil
}
