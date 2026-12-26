package bot

import (
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// BuildCommands returns the slash command list with localized descriptions
// (and option choice names) attached from the i18n bundle. Command names stay
// in English; only descriptions and option choices are localized.
//
// Top-level Description fields render in English (Discord shows these to users
// whose client locale is not present in DescriptionLocalizations). The
// per-locale Localizations map covers every other supported locale.
func BuildCommands(bundle *i18n.Bundle) []discord.ApplicationCommandCreate {
	def := bundle.For("", "")
	guildOnly := []discord.InteractionContextType{discord.InteractionContextTypeGuild}

	return []discord.ApplicationCommandCreate{
		discord.SlashCommandCreate{
			Name:                     "setup",
			Contexts:                 guildOnly,
			Description:              def.T("cmd.setup.description"),
			DescriptionLocalizations: bundle.DescriptionLocalizations("cmd.setup.description"),
		},
		discord.SlashCommandCreate{
			Name:                     "start",
			Contexts:                 guildOnly,
			Description:              def.T("cmd.start.description"),
			DescriptionLocalizations: bundle.DescriptionLocalizations("cmd.start.description"),
			Options: []discord.ApplicationCommandOption{
				discord.ApplicationCommandOptionString{
					Name:                     "mode",
					Description:              def.T("cmd.start.opt.mode.description"),
					DescriptionLocalizations: bundle.DescriptionLocalizations("cmd.start.opt.mode.description"),
					Required:                 false,
					Choices: []discord.ApplicationCommandOptionChoiceString{
						{Name: def.T("cmd.start.opt.mode.choice.one"), NameLocalizations: bundle.NameLocalizations("cmd.start.opt.mode.choice.one"), Value: callerModeOne},
						{Name: def.T("cmd.start.opt.mode.choice.many"), NameLocalizations: bundle.NameLocalizations("cmd.start.opt.mode.choice.many"), Value: callerModeMany},
						{Name: def.T("cmd.start.opt.mode.choice.one_many"), NameLocalizations: bundle.NameLocalizations("cmd.start.opt.mode.choice.one_many"), Value: callerModeOneMany},
					},
				},
				discord.ApplicationCommandOptionString{
					Name:                     "code",
					Description:              def.T("cmd.start.opt.code.description"),
					DescriptionLocalizations: bundle.DescriptionLocalizations("cmd.start.opt.code.description"),
					Required:                 false,
				},
			},
		},
		discord.SlashCommandCreate{
			Name:                     "stop",
			Contexts:                 guildOnly,
			Description:              def.T("cmd.stop.description"),
			DescriptionLocalizations: bundle.DescriptionLocalizations("cmd.stop.description"),
		},
		discord.SlashCommandCreate{
			Name:                     "status",
			Contexts:                 guildOnly,
			Description:              def.T("cmd.status.description"),
			DescriptionLocalizations: bundle.DescriptionLocalizations("cmd.status.description"),
		},
	}
}

// callerModeChoice is the value of the "mode" slash command option.
// It maps to different RaidModes depending on whether a relay code is supplied:
//   - no code (host): callerModeOne → RaidModeOneCaller, callerModeMany → RaidModeGuildCaller, callerModeOneMany → RaidModeOneManyGuildCaller
//   - with code (guest): callerModeOne → RaidModeAllyListener, callerModeMany → RaidModeAllyCaller, callerModeOneMany → RaidModeOneManyAllyCaller
const (
	callerModeOne     string = "one"
	callerModeMany    string = "many"
	callerModeOneMany string = "one_many"
)

// callerModes lists the mode choices in the order /start and /setup show them.
var callerModes = []string{callerModeOne, callerModeMany, callerModeOneMany}

func hostRaidMode(choice string) guild.RaidMode {
	switch choice {
	case callerModeMany:
		return guild.RaidModeGuildCaller
	case callerModeOneMany:
		return guild.RaidModeOneManyGuildCaller
	default:
		return guild.RaidModeOneCaller
	}
}

func guestRaidMode(choice string) guild.RaidMode {
	switch choice {
	case callerModeMany:
		return guild.RaidModeAllyCaller
	case callerModeOneMany:
		return guild.RaidModeOneManyAllyCaller
	default:
		return guild.RaidModeAllyListener
	}
}

// CommandHandlers wires all slash command and component routes to the manager service.
type CommandHandlers struct {
	manager ManagerService
	metrics *telemetry.BotMetrics
	bundle  *i18n.Bundle
	wizards setupWizards
	// addSpeakerPages are the Add Speaker pages waiting for their bot to join.
	addSpeakerPages setupWizards
	// guideURL is where Guide buttons link to; empty leaves them out.
	guideURL string
	// aboutURL is where the About button on a member's /status links to;
	// empty leaves it out.
	aboutURL string
}

// NewCommandHandlers creates a new CommandHandlers.
func NewCommandHandlers(m ManagerService, metrics *telemetry.BotMetrics, bundle *i18n.Bundle) *CommandHandlers {
	return &CommandHandlers{manager: m, metrics: metrics, bundle: bundle}
}

// SetGuideURL changes where Guide buttons link to; empty leaves them out.
func (h *CommandHandlers) SetGuideURL(url string) { h.guideURL = url }

// SetAboutURL changes where the About button on a member's /status links to;
// empty leaves it out.
func (h *CommandHandlers) SetAboutURL(url string) { h.aboutURL = url }

// buttonRow lays out buttons as one row and adds the Guide button when one is
// configured. It returns no row when there is nothing to show.
func (h *CommandHandlers) buttonRow(loc *i18n.Localizer, buttons ...discord.ActionRowSubComponent) []discord.LayoutComponent {
	if h.guideURL != "" {
		buttons = append(buttons, discord.NewLinkButton(loc.T("btn.guide"), h.guideURL))
	}
	if len(buttons) == 0 {
		return nil
	}
	return []discord.LayoutComponent{discord.NewActionRow(buttons...)}
}

// loc returns a localizer for guildID, picking the guild-pinned locale (if any)
// over the user's Discord client locale.
func (h *CommandHandlers) loc(guildID snowflake.ID, interactionLocale discord.Locale) *i18n.Localizer {
	return h.bundle.For(h.manager.GetLocale(guildID), interactionLocale)
}

// refusalRoleMenuID is the caller role select in the reply to a start refused
// for having no caller role.
const refusalRoleMenuID = "/start/bind-role"

// Register attaches all routes to the given router.
func (h *CommandHandlers) Register(r handler.Router) {
	r.SlashCommand("/setup", h.withAdmin(h.handleSetup))
	r.SlashCommand("/start", h.withManager(h.handleStartVoiceRaid))
	r.SlashCommand("/stop", h.withManager(h.handleStopVoiceRaid))
	r.SlashCommand("/status", h.withGuild(h.handleStatus))

	// Start message components
	r.ButtonComponent("/status/show", h.withMemberButton(h.handleStatusButton))
	r.ButtonComponent("/status/priority/{state}", h.withMemberButton(h.handlePriorityToggle))
	r.ButtonComponent("/status/stop", h.withMemberButton(h.handleStopButton))
	r.ButtonComponent("/status/mute/{state}", h.withMemberButton(h.handleMuteToggle))
	r.ButtonComponent("/status/callers", h.withMemberButton(h.handleCallersButton))
	r.SelectMenuComponent(refusalRoleMenuID, h.withGuildSelectMenu(h.handleRefusalRoleMenu))

	// First-run setup wizard
	r.SelectMenuComponent(wizardRoleID, h.withGuildSelectMenu(h.handleWizardRole))
	r.SelectMenuComponent(wizardOwnerChannelID, h.withGuildSelectMenu(h.handleWizardOwnerChannel))
	r.SelectMenuComponent(wizardSpeakerChannelRoute, h.withGuildSelectMenu(h.handleWizardSpeakerChannel))
	r.ButtonComponent(wizardRefreshID, h.withGuildButton(h.handleWizardRefresh))
	r.ButtonComponent(wizardStartID, h.withGuildButton(h.handleWizardStart))

	// Main setup menu components
	r.SelectMenuComponent("/setup/bind-role", h.withGuildSelectMenu(h.handleBindRoleMenu))
	r.SelectMenuComponent("/setup/bind-manager-role", h.withGuildSelectMenu(h.handleBindManagerRoleMenu))
	r.SelectMenuComponent("/setup/locale", h.withGuildSelectMenu(h.handleBindLocale))
	r.SelectMenuComponent("/owner/bind-channel", h.withGuildSelectMenu(h.handleBindOwnerChannel))
	r.ButtonComponent("/setup/reset-ally-code", h.withGuildButton(h.handleResetAllyCode))
	r.ButtonComponent("/setup/priority-default", h.withGuildButton(h.handlePriorityDefault))
	r.SelectMenuComponent(defaultModeMenuID, h.withGuildSelectMenu(h.handleDefaultMode))
	r.ButtonComponent("/roles/menu", h.withGuildButton(h.handleRolesMenu))
	r.ButtonComponent("/speakers/page/{page}", h.withGuildButton(h.handleSpeakersPage))
	r.ButtonComponent("/speakers/menu", h.withGuildButton(h.handleMainMenu))

	// Speaker page components (page number is embedded in the custom ID)
	r.ButtonComponent("/speakers/toggle/{speakerID}/{page}", h.withGuildButton(h.handleToggleSpeaker))
	r.ButtonComponent("/speakers/add", h.withGuildButton(h.handleAddSpeakerButton))
	r.SelectMenuComponent("/speakers/bind-channel/{speakerID}/{page}", h.withGuildSelectMenu(h.handleBindChannel))
}
