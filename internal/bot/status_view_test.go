package bot

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/manager"
)

const (
	viewTestAllyCode              = "WWS7KFDB"
	viewTestOwnerCh  snowflake.ID = 4101
	viewTestRole     snowflake.ID = 4102
)

func runningRaid(snowflake.ID) guild.Status {
	st := statusWithSpeakers(1, true)(testGuildID)
	st.OwnerUserID = fakeOwnerBotID
	st.BoundChannels[fakeOwnerBotID] = viewTestOwnerCh
	st.BoundChannels[speakerA] = viewTestOwnerCh + 10
	role := viewTestRole
	st.CallerRoleID = &role
	st.AllyCode = viewTestAllyCode
	st.Session = &guild.Session{Mode: guild.RaidModeGuildCaller, Speakers: []guild.Speaker{{ID: speakerA}}}
	return st
}

func raidFake(caller bool) *fakeManager {
	f := &fakeManager{hasActiveFn: func(snowflake.ID) bool { return true }, statusFn: runningRaid}
	if caller {
		f.hasCallerRoleFn = func(snowflake.ID, []snowflake.ID) bool { return true }
	}
	return f
}

func buttonIDs(components []discord.LayoutComponent) []string {
	var ids []string
	for _, c := range components {
		row, ok := c.(discord.ActionRowComponent)
		if !ok {
			continue
		}
		for _, ic := range row.Components {
			if b, ok := ic.(discord.ButtonComponent); ok && b.Style != discord.ButtonStyleLink {
				ids = append(ids, b.CustomID)
			}
		}
	}
	return ids
}

func TestStatus_EachViewerGetsTheirRowsAndButtons(t *testing.T) {
	t.Parallel()
	viewers := []struct {
		name        string
		perms       string
		caller      bool
		wantButtons []string
		wantCode    bool
	}{
		{"member", permNone, false, []string{"/status/show"}, false},
		{"caller", permNone, true, []string{"/status/show", "/status/mute/on"}, false},
		{"manager", permManage, false, []string{"/status/show", "/status/priority/on", "/status/callers", "/status/stop"}, true},
		{"manager who is a caller", permManage, true, []string{"/status/show", "/status/mute/on", "/status/priority/on", "/status/callers", "/status/stop"}, true},
		{"administrator", permAdmin, false, []string{"/status/show", "/status/priority/on", "/status/callers", "/status/stop"}, true},
	}
	for _, v := range viewers {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			h := newInteractionHarness(t, raidFake(v.caller))
			resp := h.dispatch(slashPayload(memberJSON(v.perms), "status"))
			if got := buttonIDs(messageComponents(t, resp)); !slices.Equal(got, v.wantButtons) {
				t.Errorf("buttons = %v, want %v", got, v.wantButtons)
			}
			content := messageContent(t, resp)
			if strings.Contains(content, viewTestAllyCode) != v.wantCode {
				t.Errorf("relay code shown = %v, want %v:\n%s", !v.wantCode, v.wantCode, content)
			}
			if v.wantCode {
				return
			}
			if !strings.HasPrefix(content, "🔴 A voice raid is running.\n") {
				t.Errorf("member summary does not say a raid is running:\n%s", content)
			}
			for _, detail := range []string{guild.RaidModeGuildCaller.Pretty(en), "<#", "<@"} {
				if strings.Contains(content, detail) {
					t.Errorf("member summary shows %q, which only managers see:\n%s", detail, content)
				}
			}
		})
	}
}

func TestStatus_WithoutARaidOnlyRefresh(t *testing.T) {
	t.Parallel()
	for _, perms := range []string{permNone, permManage} {
		f := &fakeManager{statusFn: statusWithSpeakers(1, true), hasCallerRoleFn: func(snowflake.ID, []snowflake.ID) bool { return true }}
		f.viewer = manager.ViewerVoice{ChannelID: viewTestOwnerCh}
		h := newInteractionHarness(t, f)
		resp := h.dispatch(slashPayload(memberJSON(perms), "status"))
		if got := buttonIDs(messageComponents(t, resp)); !slices.Equal(got, []string{"/status/show"}) {
			t.Errorf("perms %s: buttons = %v, want only refresh", perms, got)
		}
		if content := messageContent(t, resp); strings.Contains(content, "You are heard") {
			t.Errorf("perms %s: heard line shown with no raid:\n%s", perms, content)
		}
	}
}

func TestStatus_SetupLinkForAnAdministratorWhenSetupIsIncomplete(t *testing.T) {
	t.Parallel()
	incomplete := func(g snowflake.ID) guild.Status {
		st := runningRaid(g)
		st.CallerRoleID = nil
		return st
	}
	for _, c := range []struct {
		name   string
		perms  string
		status func(snowflake.ID) guild.Status
		want   bool
	}{
		{"admin, incomplete", permAdmin, incomplete, true},
		{"admin, complete", permAdmin, runningRaid, false},
		{"manager, incomplete", permManage, incomplete, false},
	} {
		f := raidFake(false)
		f.statusFn = c.status
		h := newInteractionHarness(t, f)
		got := slices.Contains(buttonIDs(messageComponents(t, h.dispatch(slashPayload(memberJSON(c.perms), "status")))), wizardRefreshID)
		if got != c.want {
			t.Errorf("%s: setup button = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestStatus_HeardLineGivesTheReason(t *testing.T) {
	t.Parallel()
	ownerCh := viewTestOwnerCh
	cases := []struct {
		name     string
		caller   bool
		priority bool
		voice    manager.ViewerVoice
		want     string // "" means no heard line
	}{
		{"heard", true, false, manager.ViewerVoice{ChannelID: ownerCh, InRaid: true, Captured: true}, "status.heard_yes"},
		{"priority mode", true, true, manager.ViewerVoice{ChannelID: ownerCh, InRaid: true, Captured: true}, "status.heard_priority"},
		{"muted", true, false, manager.ViewerVoice{ChannelID: ownerCh, InRaid: true, Captured: true, Muted: true}, "status.heard_no_muted"},
		{"not in voice", true, false, manager.ViewerVoice{}, "status.heard_no_voice"},
		{"outside the raid", true, false, manager.ViewerVoice{ChannelID: ownerCh + 50}, "status.heard_no_outside"},
		{"listen-only channel", true, false, manager.ViewerVoice{ChannelID: ownerCh, InRaid: true}, "status.heard_no_listen"},
		{"no role, relayed channel", false, false, manager.ViewerVoice{ChannelID: ownerCh, InRaid: true, Captured: true}, ""},
		{"no role, listen-only channel", false, false, manager.ViewerVoice{ChannelID: ownerCh, InRaid: true}, ""},
	}
	heardKeys := []string{"status.heard_yes", "status.heard_priority", "status.heard_no_muted", "status.heard_no_voice", "status.heard_no_outside", "status.heard_no_listen"}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := raidFake(c.caller)
			f.viewer = c.voice
			f.priorityLive = c.priority
			if c.priority {
				f.statusFn = func(g snowflake.ID) guild.Status {
					st := runningRaid(g)
					st.PriorityMode = true
					return st
				}
			}
			h := newInteractionHarness(t, f)
			content := messageContent(t, h.dispatch(slashPayload(memberJSON(permNone), "status")))
			for _, key := range heardKeys {
				text := en.T(key, "Role", "<@&"+viewTestRole.String()+">")
				if shown := strings.Contains(content, text); shown != (key == c.want) {
					t.Errorf("%s shown = %v, want %v:\n%s", key, shown, key == c.want, content)
				}
			}
		})
	}
}

func TestMuteButton(t *testing.T) {
	t.Parallel()
	t.Run("a caller mutes and unmutes themselves", func(t *testing.T) {
		f := raidFake(true)
		f.viewer = manager.ViewerVoice{ChannelID: viewTestOwnerCh, InRaid: true, Captured: true}
		h := newInteractionHarness(t, f)
		upd := wantUpdate(t, h.dispatch(componentPayload(memberJSON(permNone), "/status/mute/on", componentBtn, "")), "")
		if !slices.Contains(buttonIDs(*upd.Components), "/status/mute/off") || !strings.Contains(*upd.Content, en.T("status.heard_no_muted")) {
			t.Errorf("after muting the status does not offer Unmute me or say why: %v\n%s", buttonIDs(*upd.Components), *upd.Content)
		}
		upd = wantUpdate(t, h.dispatch(componentPayload(memberJSON(permNone), "/status/mute/off", componentBtn, "")), "")
		if !slices.Equal(f.muteSets, []bool{true, false}) {
			t.Errorf("mute calls = %v, want [true false]", f.muteSets)
		}
		if !strings.Contains(*upd.Content, en.T("status.heard_yes")) {
			t.Errorf("after unmuting the caller is not told they are heard:\n%s", *upd.Content)
		}
	})
	t.Run("a member without the caller role cannot press it", func(t *testing.T) {
		f := raidFake(false)
		h := newInteractionHarness(t, f)
		wantEphemeral(t, h.dispatch(componentPayload(memberJSON(permManage), "/status/mute/on", componentBtn, "")), en.T("err.need_caller"))
		if len(f.muteSets) != 0 {
			t.Errorf("a non-caller changed the mute state: %v", f.muteSets)
		}
	})
	t.Run("no raid, nothing to mute", func(t *testing.T) {
		f := &fakeManager{statusFn: statusWithSpeakers(1, true), hasCallerRoleFn: func(snowflake.ID, []snowflake.ID) bool { return true }}
		h := newInteractionHarness(t, f)
		wantEphemeral(t, h.dispatch(componentPayload(memberJSON(permNone), "/status/mute/on", componentBtn, "")), en.T("raid.none_active"))
	})
}

func TestCallersButton(t *testing.T) {
	t.Parallel()
	const active, muted = snowflake.ID(4201), snowflake.ID(4202)
	callers := manager.RaidCallers{
		Active: []snowflake.ID{active},
		Muted:  []snowflake.ID{muted},
		Allies: []manager.AllyCallers{{GuildName: "Ally *one*", Active: 3, Muted: 1}},
	}
	t.Run("a manager sees this server's callers and only counts for allies", func(t *testing.T) {
		f := raidFake(false)
		f.callers = callers
		h := newInteractionHarness(t, f)
		resp := h.dispatch(componentPayload(memberJSON(permManage), "/status/callers", componentBtn, ""))
		msg, ok := resp.data.(discord.MessageCreate)
		if !ok {
			t.Fatalf("response data is %T, want a new message", resp.data)
		}
		if msg.Flags&discord.MessageFlagEphemeral == 0 {
			t.Error("the callers list is not ephemeral")
		}
		if msg.AllowedMentions == nil || len(msg.AllowedMentions.Parse) != 0 || len(msg.AllowedMentions.Users) != 0 {
			t.Errorf("the callers list may ping the callers it names: %+v", msg.AllowedMentions)
		}
		for _, want := range []string{
			"🟢 Active (1): <@" + active.String() + ">",
			"🔇 Muted (1): <@" + muted.String() + ">",
			`Ally \*one\*: 3 active · 1 muted`,
		} {
			if !strings.Contains(msg.Content, want) {
				t.Errorf("callers list lacks %q:\n%s", want, msg.Content)
			}
		}
	})
	t.Run("a caller cannot list them", func(t *testing.T) {
		f := raidFake(true)
		f.callers = callers
		h := newInteractionHarness(t, f)
		wantEphemeral(t, h.dispatch(componentPayload(memberJSON(permNone), "/status/callers", componentBtn, "")), en.T("err.need_manager"))
	})
	t.Run("no raid, nobody to list", func(t *testing.T) {
		h := newInteractionHarness(t, &fakeManager{statusFn: statusWithSpeakers(1, true)})
		wantEphemeral(t, h.dispatch(componentPayload(memberJSON(permManage), "/status/callers", componentBtn, "")), en.T("raid.none_active"))
	})
}

// A missing or mis-typed translation renders as its key. Every viewer row and
// the callers list are drawn in every locale, so none of them may show one.
func TestStatusTextRendersInEveryLocale(t *testing.T) {
	t.Parallel()
	callers := manager.RaidCallers{Active: []snowflake.ID{4201}, Allies: []manager.AllyCallers{{GuildName: "Ally", Active: 1}}}
	role := viewTestRole
	status := runningRaid(testGuildID)
	status.CallerRoleID = &role
	voices := []manager.ViewerVoice{
		{}, {ChannelID: viewTestOwnerCh + 50}, {ChannelID: viewTestOwnerCh, InRaid: true},
		{ChannelID: viewTestOwnerCh, InRaid: true, Captured: true}, {ChannelID: viewTestOwnerCh, InRaid: true, Captured: true, Muted: true},
	}
	h := &CommandHandlers{}
	for _, code := range i18n.SupportedBundleLocales() {
		loc := i18n.MustBundle().For(code, "")
		texts := []string{raidSummary(status, loc), callersContent(callers, loc), callersContent(manager.RaidCallers{}, loc)}
		for _, voice := range voices {
			for _, caller := range []bool{true, false} {
				texts = append(texts, h.statusContent(status, statusViewer{caller: caller, voice: voice}, loc))
			}
		}
		for _, text := range texts {
			if raw := rawKey.FindString(text); raw != "" {
				t.Errorf("%s: %q renders as its key:\n%s", code, raw, text)
			}
		}
	}
}

var rawKey = regexp.MustCompile(`\b(status|callers|btn|err)\.[a-z_]+\b`)

func TestStatus_Layout(t *testing.T) {
	t.Parallel()
	h := &CommandHandlers{manager: raidFake(false)}
	status := runningRaid(testGuildID)
	relayed := manager.ViewerVoice{ChannelID: viewTestOwnerCh, InRaid: true, Captured: true}
	summary := "🔴 A voice raid is running.\n"
	intro := "\nℹ️ This bot relays callers' voices between the raid's voice channels. Your voice is not relayed. To be relayed, ask the server administrators for the capture role.\n"
	managerView := status.Render(en)
	cases := []struct {
		name string
		v    statusViewer
		want string
	}{
		{"member in a relayed channel: only the raid line and the intro", statusViewer{voice: relayed}, summary + intro},
		{"member out of voice: the summary and the intro", statusViewer{}, summary + intro},
		{"caller out of voice: told once, by the heard line", statusViewer{caller: true},
			summary + "🔴 **You are heard:** no, you are not in a voice channel\n"},
		{"manager out of voice: no line about their own voice", statusViewer{manager: true}, managerView},
		{"manager in voice: their lines after a blank line", statusViewer{manager: true, caller: true, voice: relayed},
			managerView + "\n🟢 **You are heard:** yes\n"},
		{"caller outside the raid: told once, by the heard line", statusViewer{caller: true, voice: manager.ViewerVoice{ChannelID: 9}},
			summary + "🔴 **You are heard:** no, your channel is not part of the raid\n"},
	}
	for _, c := range cases {
		if got := h.statusContent(status, c.v, en); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
	priority := runningRaid(testGuildID)
	priority.PriorityMode = true
	if got, want := h.statusContent(priority, statusViewer{manager: true}, en), priority.Render(en)+"\n"+en.T("priority.desktop_only")+"\n"; got != want {
		t.Errorf("manager in priority mode:\n got %q\nwant %q", got, want)
	}
	idle := statusWithSpeakers(1, true)(testGuildID)
	if got, want := h.statusContent(idle, statusViewer{}, en), "⚫ No voice raid is running.\n"+intro; got != want {
		t.Errorf("member without a raid is not told what the bot does:\n got %q\nwant %q", got, want)
	}
}

func TestStatus_AboutButtonForMembersOnly(t *testing.T) {
	t.Parallel()
	const about = "https://example.org/about"
	aboutLink := func(components []discord.LayoutComponent) string {
		for _, c := range components {
			for _, ic := range c.(discord.ActionRowComponent).Components {
				if b, ok := ic.(discord.ButtonComponent); ok && b.Style == discord.ButtonStyleLink && b.Label == en.T("btn.about") {
					return b.URL
				}
			}
		}
		return ""
	}
	status := runningRaid(testGuildID)
	for _, c := range []struct {
		name string
		url  string
		v    statusViewer
		want string
	}{
		{"member", about, statusViewer{}, about},
		{"member, no URL set", "", statusViewer{}, ""},
		{"caller", about, statusViewer{caller: true}, ""},
		{"manager", about, statusViewer{manager: true}, ""},
	} {
		h := &CommandHandlers{manager: raidFake(false)}
		h.SetAboutURL(c.url)
		if got := aboutLink(h.statusComponents(testGuildID, status, c.v, en)); got != c.want {
			t.Errorf("%s: About link = %q, want %q", c.name, got, c.want)
		}
	}
}
