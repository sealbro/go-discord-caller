package guild

import (
	"fmt"
	"slices"
	"strings"

	"github.com/disgoorg/snowflake/v2"
)

// Status is the per-guild state managed exclusively by manager.Service.
// All mutations go through the manager; callers receive a value copy from GetStatus.
type Status struct {
	GuildID                  snowflake.ID
	GuildName                string                        // display name of this guild
	OwnerUserID              snowflake.ID                  // owner bot user ID; look up channel via BoundChannels[OwnerUserID]
	Speakers                 map[snowflake.ID]*Speaker     // speakerID -> speaker (Enabled carries per-guild state)
	BoundChannels            map[snowflake.ID]snowflake.ID // userID -> channelID
	CallerRoleID             *snowflake.ID                 // caller role: members whose voice is captured
	ManagerRoleID            *snowflake.ID                 // manager role: members who can setup/start/stop the bot
	AllyCode                 string                        // persistent relay code for this guild (always set after seeding)
	Session                  *Session                      // nil when no active session; in snapshots Cancel and Cleanup are always nil
	HostGuildName            string                        // set when this guild is a guest in another guild's relay session
	GuestGuildNames          []string                      // set when this guild is the host: names of connected guest guilds
	PriorityMode             bool                          // callers are relayed only while holding the priority key
	CaptureRoleLacksPriority bool                          // the capture role has no Priority Speaker permission
}

func NewStatus(guildID snowflake.ID, ownerUserID snowflake.ID) *Status {
	return &Status{
		GuildID:       guildID,
		OwnerUserID:   ownerUserID,
		Speakers:      make(map[snowflake.ID]*Speaker, 2),
		BoundChannels: make(map[snowflake.ID]snowflake.ID, 2),
	}
}

// HasActiveSession reports whether there is a running voice raid.
func (s Status) HasActiveSession() bool {
	return s.Session != nil
}

func (s Status) GetSortedSpeakers() []*Speaker {
	return slices.SortedFunc(func(yield func(*Speaker) bool) {
		for _, sp := range s.Speakers {
			if !yield(sp) {
				return
			}
		}
	}, func(a, b *Speaker) int { return strings.Compare(a.Username, b.Username) })
}

// SpeakerCounts splits the guild's speakers into those that would run in a
// raid (enabled and bound to a channel), disabled ones, and enabled ones with
// no channel. A disabled speaker counts as disabled whether or not it is bound,
// so the three always sum to len(Speakers).
func (s Status) SpeakerCounts() (ready, disabled, unbound int) {
	for _, sp := range s.Speakers {
		_, bound := s.BoundChannels[sp.ID]
		switch {
		case !sp.Enabled:
			disabled++
		case !bound:
			unbound++
		default:
			ready++
		}
	}
	return ready, disabled, unbound
}

// hasOwner reports whether the owner bot is known; a status built before the
// owner logged in has none to list.
func (s Status) hasOwner() bool { return s.OwnerUserID != 0 }

// botBreakdown is the " ✅ 2 ready · 🔇 1 disabled" tail of the bots header,
// counting the owner bot as ready when it has a channel. It is empty when every
// bot is ready, since the header count then says it all, and it leaves out
// categories with no bots.
func (s Status) botBreakdown(t func(string, ...any) string) string {
	ready, disabled, unbound := s.SpeakerCounts()
	if s.hasOwner() {
		if _, ok := s.BoundChannels[s.OwnerUserID]; ok {
			ready++
		} else {
			unbound++
		}
	}
	if disabled == 0 && unbound == 0 {
		return ""
	}
	var parts []string
	for _, c := range []struct {
		key string
		n   int
	}{{"status.speakers_ready", ready}, {"status.speakers_disabled", disabled}, {"status.speakers_unbound_count", unbound}} {
		if c.n > 0 {
			parts = append(parts, t(c.key, "Count", c.n))
		}
	}
	return " " + strings.Join(parts, " · ")
}

// Render returns a human-readable, localized summary of the status. Pass a
// localizer obtained from internal/i18n. A nil loc uses English fallbacks
// (useful for logs and tests).
func (s Status) Render(loc Translator) string {
	t := func(key string, args ...any) string {
		if loc == nil {
			return englishStatusFallback(key, args...)
		}
		return loc.T(key, args...)
	}

	var sb strings.Builder

	if s.GuildName != "" {
		fmt.Fprintf(&sb, "**%s:** %s\n", t("status.guild"), EscapeMarkdown(s.GuildName))
	}

	if s.CallerRoleID != nil {
		fmt.Fprintf(&sb, "**%s:** <@&%s>\n", t("status.capture_role"), s.CallerRoleID)
	} else {
		fmt.Fprintf(&sb, "**%s:** %s\n", t("status.capture_role"), t("status.capture_role_required"))
	}

	if s.ManagerRoleID != nil {
		fmt.Fprintf(&sb, "**%s:** <@&%s>\n", t("status.manager_role"), s.ManagerRoleID)
	} else {
		fmt.Fprintf(&sb, "**%s:** %s\n", t("status.manager_role"), t("status.not_set"))
	}

	speakers := s.GetSortedSpeakers()
	botCount := len(speakers)
	if s.hasOwner() {
		botCount++
	}

	fmt.Fprintf(&sb, "\n**%s**%s\n", t("status.bots_header", "Count", botCount), s.botBreakdown(t))
	unbound := t("status.unbound")
	if s.hasOwner() {
		bound := unbound
		if chID, ok := s.BoundChannels[s.OwnerUserID]; ok {
			bound = fmt.Sprintf("<#%s>", chID)
		}
		fmt.Fprintf(&sb, "- 🎙️ <@%s> → %s\n", s.OwnerUserID, bound)
	}
	for _, sp := range speakers {
		enabled := "🔊"
		if !sp.Enabled {
			enabled = "🔇"
		}
		bound := unbound
		if chID, ok := s.BoundChannels[sp.ID]; ok {
			bound = fmt.Sprintf("<#%s>", chID)
		}
		fmt.Fprintf(&sb, "- %s <@%s> → %s\n", enabled, sp.ID, bound)
	}

	if s.AllyCode != "" {
		fmt.Fprintf(&sb, "\n**%s:** `%s`\n", t("status.ally_code"), s.AllyCode)
	}

	raidLabel := t("status.raid")
	if s.Session != nil {
		if s.Session.IsGuest {
			host := s.Session.AllyCode
			if s.HostGuildName != "" {
				host = fmt.Sprintf("%s (`%s`)", EscapeMarkdown(s.HostGuildName), s.Session.AllyCode)
			}
			fmt.Fprintf(&sb, "\n**%s:** %s\n", raidLabel,
				t("status.raid_guest", "Count", len(s.Session.Speakers), "Host", host))
		} else if len(s.GuestGuildNames) > 0 {
			fmt.Fprintf(&sb, "\n**%s:** %s\n", raidLabel,
				t("status.raid_active_with_guests", "Count", len(s.Session.Speakers), "Guests", strings.Join(escapeAll(s.GuestGuildNames), ", ")))
		} else {
			fmt.Fprintf(&sb, "\n**%s:** %s\n", raidLabel,
				t("status.raid_active", "Count", len(s.Session.Speakers)))
		}
		fmt.Fprintf(&sb, "**%s:** %s\n", t("status.raid_mode"), s.Session.Mode.Pretty(loc))
		if !s.Session.StartedAt.IsZero() {
			fmt.Fprintf(&sb, "**%s:** <t:%d:R>\n", t("status.raid_started"), s.Session.StartedAt.Unix())
		}
		if s.PriorityMode {
			fmt.Fprintf(&sb, "\n**%s:** %s\n", t("status.priority_mode"), t("status.priority_mode_on"))
			if s.CaptureRoleLacksPriority && s.CallerRoleID != nil {
				fmt.Fprintf(&sb, "%s\n", t("status.priority_no_permission", "Role", "<@&"+s.CallerRoleID.String()+">"))
			}
		} else {
			fmt.Fprintf(&sb, "\n**%s:** %s\n", t("status.priority_mode"), t("status.priority_mode_off"))
		}
	} else {
		fmt.Fprintf(&sb, "\n**%s:** %s\n", raidLabel, t("status.raid_inactive"))
	}

	return sb.String()
}

// englishStatusFallback renders status labels using en.yaml-equivalent strings
// when no localizer is supplied. Keep keys in sync with en.yaml.
func englishStatusFallback(key string, args ...any) string {
	count := -1
	host := ""
	guests := ""
	role := ""
	for i := 0; i+1 < len(args); i += 2 {
		name, _ := args[i].(string)
		switch name {
		case "Count":
			if n, ok := args[i+1].(int); ok {
				count = n
			}
		case "Host":
			host, _ = args[i+1].(string)
		case "Guests":
			guests, _ = args[i+1].(string)
		case "Role":
			role, _ = args[i+1].(string)
		}
	}
	switch key {
	case "status.guild":
		return "Guild"
	case "status.capture_role":
		return "Capture Role"
	case "status.manager_role":
		return "Manager Role"
	case "status.not_set":
		return "not set"
	case "status.capture_role_required":
		return "⚠️ not set — required: voice raids cannot start"
	case "status.unbound":
		return "unbound"
	case "status.speakers_ready":
		return fmt.Sprintf("✅ %d ready", count)
	case "status.speakers_disabled":
		return fmt.Sprintf("🔇 %d disabled", count)
	case "status.speakers_unbound_count":
		return fmt.Sprintf("⚠️ %d unbound", count)
	case "status.ally_code":
		return "Ally Code"
	case "status.raid":
		return "Voice Raid"
	case "status.raid_mode":
		return "Mode"
	case "status.raid_started":
		return "Started"
	case "status.priority_mode":
		return "Priority mode"
	case "status.priority_mode_on":
		return "on: callers are heard only while holding Push to Talk (Priority)"
	case "status.priority_mode_off":
		return "off: callers are heard whenever they speak"
	case "status.raid_inactive":
		return "⚫ inactive"
	case "status.bots_header":
		return fmt.Sprintf("Bots (%d):", count)
	case "status.raid_active":
		return fmt.Sprintf("🔴 active (%d speakers joined)", count)
	case "status.raid_active_with_guests":
		return fmt.Sprintf("🔴 active (%d speakers joined) — guests: %s", count, guests)
	case "status.raid_guest":
		return fmt.Sprintf("🔴 guest relay → %s (%d speakers joined)", host, count)
	case "status.priority_no_permission":
		return fmt.Sprintf("⚠️ %s lacks **Priority Speaker**: callers may not be heard. Grant it in Server Settings → Roles.", role)
	}
	return key
}

// markdownEscaper neutralises everything Discord renders in a message, so a
// server name chosen by someone else cannot show up as a link, mention or
// formatting.
var markdownEscaper = strings.NewReplacer(
	`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`,
	"<", `\<`, ">", `\>`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`, "#", `\#`,
)

// EscapeMarkdown neutralises Discord markdown in text someone else chose.
func EscapeMarkdown(s string) string { return markdownEscaper.Replace(s) }

func escapeAll(names []string) []string {
	escaped := make([]string, len(names))
	for i, name := range names {
		escaped[i] = EscapeMarkdown(name)
	}
	return escaped
}
