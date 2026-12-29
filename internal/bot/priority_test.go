package bot

import (
	"slices"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
	"github.com/sealbro/go-discord-caller/internal/manager"
)

const priorityOption = `{"name":"priority","type":5,"value":%s}`

func priorityOpt(v string) string { return strings.Replace(priorityOption, "%s", v, 1) }

// The option is gone from /start, but a form opened before the command update
// reaches a server can still send it, so the handler keeps honouring it.
func TestStartPriorityOptionFromAnOldForm(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		options []string
		want    []string
	}{
		{"option on is passed to the start", []string{priorityOpt("true")}, []string{"on"}},
		{"option off is passed to the start", []string{priorityOpt("false")}, []string{"off"}},
		{"no option leaves the setup default to the raid", nil, []string{"default"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{
				statusFn: statusWithSpeakers(1, true),
			}
			h := newInteractionHarness(t, m)
			h.dispatch(slashPayload(memberJSON(permManage), "start", tt.options...))
			h.followUp()
			m.mu.Lock()
			defer m.mu.Unlock()
			if !slices.Equal(m.priorityOptions, tt.want) {
				t.Errorf("priority option per start = %v, want %v", m.priorityOptions, tt.want)
			}
		})
	}
}

func TestStartReplyPriorityLines(t *testing.T) {
	t.Parallel()
	hint := en.T("raid.priority_mode_hint")
	tip := en.T("raid.priority_permission_tip", "Role", "<@&62>")
	for _, tt := range []struct {
		name              string
		on                bool
		lacking           bool
		wantHint, wantTip bool
	}{
		{"priority mode off", false, false, false, false},
		{"off, role lacks the permission: no tip", false, true, false, false},
		{"on, role has the permission", true, false, true, false},
		{"on, role lacks the permission", true, true, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{statusFn: statusWithSpeakers(1, true), priorityLive: tt.on, roleLacksPrio: tt.lacking}
			h := newInteractionHarness(t, m)
			h.dispatch(slashPayload(memberJSON(permManage), "start"))
			got := h.followUp()
			if strings.Contains(got, en.T("priority.desktop_only")) != tt.wantHint {
				t.Errorf("start reply %q: desktop-only note shown %v, want %v", got, !tt.wantHint, tt.wantHint)
			}
			if strings.Contains(got, hint) != tt.wantHint || strings.Contains(got, tip) != tt.wantTip {
				t.Errorf("start reply %q: hint %v (want %v), permission tip %v (want %v)",
					got, strings.Contains(got, hint), tt.wantHint, strings.Contains(got, tip), tt.wantTip)
			}
		})
	}
}

func TestSetupPriorityDefaultButton(t *testing.T) {
	t.Parallel()
	m := &fakeManager{statusFn: statusWithSpeakers(1, true)}
	h := newInteractionHarness(t, m)

	for _, want := range []bool{true, false} {
		resp := h.dispatch(componentPayload(memberJSON(permAdmin), "/setup/priority-default", componentBtn, ""))
		upd := wantUpdate(t, resp, mainMenuStart(en))
		if m.PriorityModeDefault(testGuildID) != want {
			t.Fatalf("default = %v after the click, want %v", !want, want)
		}
		label := en.T("btn.priority_default_off")
		if want {
			label = en.T("btn.priority_default_on")
		}
		if !componentsHaveLabel(*upd.Components, label) {
			t.Errorf("redrawn menu has no %q button", label)
		}
		if strings.Contains(*upd.Content, en.T("priority.desktop_only")) != want {
			t.Errorf("setup menu with the default %v: desktop-only note shown %v, want %v: %q", want, !want, want, *upd.Content)
		}
	}
}

// A priority button labelled only with its action ("Turn priority mode off")
// reads like a state, so a manager could not tell whether priority mode was
// on. Every label must name the current state before the action.
func TestPriorityButtonsNameTheCurrentState(t *testing.T) {
	t.Parallel()
	pairs := []struct{ on, off string }{
		{on: "btn.priority_turn_off", off: "btn.priority_turn_on"},
		{on: "btn.priority_default_on", off: "btn.priority_default_off"},
	}
	for _, p := range pairs {
		if got := en.T(p.on); !strings.Contains(got, "ON ·") {
			t.Errorf("%s = %q while priority is on, want it to say ON before the action", p.on, got)
		}
		if got := en.T(p.off); !strings.Contains(got, "OFF ·") {
			t.Errorf("%s = %q while priority is off, want it to say OFF before the action", p.off, got)
		}
	}
	for _, code := range i18n.SupportedBundleLocales() {
		loc := i18n.MustBundle().For(code, "")
		for _, p := range pairs {
			for _, key := range []string{p.on, p.off} {
				if got := loc.T(key); !strings.Contains(got, " · ") {
					t.Errorf("%s %s = %q, want the state, then \" · \", then the action", code, key, got)
				}
			}
		}
	}
}

func TestStatusPriorityButton(t *testing.T) {
	t.Parallel()
	always := func(snowflake.ID) bool { return true }
	running := func(g snowflake.ID) guild.Status {
		st := statusWithSpeakers(1, true)(g)
		st.Session = &guild.Session{}
		return st
	}

	t.Run("a manager switches the running raid only", func(t *testing.T) {
		m := &fakeManager{hasActiveFn: always, statusFn: running}
		h := newInteractionHarness(t, m)
		resp := h.dispatch(componentPayload(memberJSON(permManage), "/status/priority/on", componentBtn, ""))
		upd := wantUpdate(t, resp, "")
		if !slices.Equal(m.prioritySets, []bool{true}) || m.priorityDefault {
			t.Errorf("sets %v, default %v; want [true], unchanged", m.prioritySets, m.priorityDefault)
		}
		if !componentsHaveLabel(*upd.Components, en.T("btn.priority_turn_off")) {
			t.Error("status after switching on does not offer to switch off")
		}
	})
	t.Run("the capture role may look but not switch", func(t *testing.T) {
		m := &fakeManager{hasActiveFn: always, statusFn: running, hasCallerRoleFn: func(snowflake.ID, []snowflake.ID) bool { return true }}
		h := newInteractionHarness(t, m)
		wantEphemeral(t, h.dispatch(componentPayload(memberJSON(permNone), "/status/priority/on", componentBtn, "")), en.T("err.need_manager"))
		if len(m.prioritySets) != 0 {
			t.Errorf("non-manager switched priority mode: %v", m.prioritySets)
		}
	})
	t.Run("no raid, nothing to switch", func(t *testing.T) {
		m := &fakeManager{statusFn: statusWithSpeakers(1, true)}
		h := newInteractionHarness(t, m)
		wantEphemeral(t, h.dispatch(componentPayload(memberJSON(permManage), "/status/priority/on", componentBtn, "")), en.T("raid.none_active"))
	})
	t.Run("status offers the switch to managers during a raid", func(t *testing.T) {
		m := &fakeManager{hasActiveFn: always, statusFn: running}
		h := newInteractionHarness(t, m)
		resp := h.dispatch(slashPayload(memberJSON(permManage), "status"))
		if !componentsHaveLabel(messageComponents(t, resp), en.T("btn.priority_turn_on")) {
			t.Error("manager's /status during a raid has no priority switch")
		}
		if got := messageContent(t, resp); strings.Contains(got, en.T("priority.desktop_only")) {
			t.Errorf("/status with priority off and nothing suggested shows the desktop-only note: %q", got)
		}
	})
	t.Run("the phone note shows while priority mode is on", func(t *testing.T) {
		on := func(g snowflake.ID) guild.Status {
			st := running(g)
			st.PriorityMode = true
			return st
		}
		h := newInteractionHarness(t, &fakeManager{hasActiveFn: always, statusFn: on})
		if got := messageContent(t, h.dispatch(slashPayload(memberJSON(permManage), "status"))); !strings.Contains(got, en.T("priority.desktop_only")) {
			t.Errorf("manager's /status in priority mode lacks the desktop-only note: %q", got)
		}
	})
	t.Run("no switch without a raid or for a non-manager", func(t *testing.T) {
		idle := newInteractionHarness(t, &fakeManager{statusFn: statusWithSpeakers(1, true)})
		idleResp := idle.dispatch(slashPayload(memberJSON(permManage), "status"))
		if componentsHaveLabel(messageComponents(t, idleResp), en.T("btn.priority_turn_on")) {
			t.Error("switch offered with no raid running")
		}
		caller := newInteractionHarness(t, &fakeManager{hasActiveFn: always, statusFn: running, hasCallerRoleFn: func(snowflake.ID, []snowflake.ID) bool { return true }})
		callerResp := caller.dispatch(slashPayload(memberJSON(permNone), "status"))
		if componentsHaveLabel(messageComponents(t, callerResp), en.T("btn.priority_turn_on")) {
			t.Error("switch offered to a capture-role member who cannot use it")
		}
		for name, r := range map[string]interactionResponse{"no raid": idleResp, "non-manager": callerResp} {
			if strings.Contains(messageContent(t, r), en.T("priority.desktop_only")) {
				t.Errorf("%s: desktop-only note shown without the switch", name)
			}
		}
	})
}

// componentsHaveLabel reports whether any button in components is labelled label.
func componentsHaveLabel(components []discord.LayoutComponent, label string) bool {
	for _, c := range components {
		row, ok := c.(discord.ActionRowComponent)
		if !ok {
			continue
		}
		for _, ic := range row.Components {
			if b, ok := ic.(discord.ButtonComponent); ok && b.Label == label {
				return true
			}
		}
	}
	return false
}

// messageComponents returns the components of a created or updated message.
func messageComponents(t *testing.T, r interactionResponse) []discord.LayoutComponent {
	t.Helper()
	switch d := r.data.(type) {
	case discord.MessageCreate:
		return d.Components
	case discord.MessageUpdate:
		if d.Components == nil {
			return nil
		}
		return *d.Components
	default:
		t.Fatalf("response data is %T, want a message", r.data)
		return nil
	}
}

func TestStartOptionOrder(t *testing.T) {
	t.Parallel()
	for _, c := range BuildCommands(i18n.MustBundle()) {
		cmd, ok := c.(discord.SlashCommandCreate)
		if !ok || cmd.Name != "start" {
			continue
		}
		var got []string
		for _, o := range cmd.Options {
			got = append(got, o.OptionName())
		}
		if want := []string{"mode", "code"}; !slices.Equal(got, want) {
			t.Errorf("/start options = %v, want %v", got, want)
		}
		return
	}
	t.Fatal("no /start command built")
}

// A raid with two callers or more per bot is offered priority mode at start,
// with what callers need first and a one-press switch; a smaller raid is not.
func TestStartReplySuggestsPriority(t *testing.T) {
	t.Parallel()
	suggest := en.T("priority.suggest", "Callers", 8, "Bots", 4)
	setup := en.T("priority.suggest_setup")
	tip := en.T("raid.priority_permission_tip", "Role", "<@&62>")
	for _, tt := range []struct {
		name        string
		suggestion  *manager.PrioritySuggestion
		wantSuggest bool
		wantTip     bool
	}{
		{"few callers", nil, false, false},
		{"two callers per bot", &manager.PrioritySuggestion{Callers: 8, Bots: 4}, true, false},
		{"role lacks Priority Speaker", &manager.PrioritySuggestion{Callers: 8, Bots: 4, RoleLacksPriority: 62}, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{statusFn: statusWithSpeakers(1, true)}
			if tt.suggestion != nil {
				m.suggestion, m.suggest = *tt.suggestion, true
			}
			h := newInteractionHarness(t, m)
			h.dispatch(slashPayload(memberJSON(permManage), "start"))
			got := h.followUp()
			for _, line := range []string{suggest, setup, en.T("priority.desktop_only")} {
				if strings.Contains(got, line) != tt.wantSuggest {
					t.Errorf("start reply %q: line %q shown %v, want %v", got, line, !tt.wantSuggest, tt.wantSuggest)
				}
			}
			if strings.Contains(got, tip) != tt.wantTip {
				t.Errorf("start reply %q: permission tip shown %v, want %v", got, !tt.wantTip, tt.wantTip)
			}
			want := []string{"/status/show", stopButtonID}
			if tt.wantSuggest {
				want = []string{"/status/show", "/priority/on", stopButtonID}
			}
			if buttons := <-h.buttons; !slices.Equal(buttons, want) {
				t.Errorf("start reply buttons = %v, want %v", buttons, want)
			}
		})
	}
}

// Only managers see the suggestion in /status, next to their priority switch.
func TestStatusSuggestsPriorityToManagers(t *testing.T) {
	t.Parallel()
	m := raidFake(true)
	m.suggestion, m.suggest = manager.PrioritySuggestion{Callers: 9, Bots: 3}, true
	h := &CommandHandlers{manager: m}
	status := runningRaid(testGuildID)
	suggest := en.T("priority.suggest", "Callers", 9, "Bots", 3)
	for _, tt := range []struct {
		name string
		v    statusViewer
		want bool
	}{
		{"manager", statusViewer{manager: true}, true},
		{"caller", statusViewer{caller: true}, false},
		{"member", statusViewer{}, false},
	} {
		got := h.statusContent(status, tt.v, en)
		if strings.Contains(got, suggest) != tt.want || strings.Contains(got, en.T("priority.suggest_setup")) != tt.want ||
			strings.Contains(got, en.T("priority.desktop_only")) != tt.want {
			t.Errorf("%s: suggestion shown %v, want %v:\n%s", tt.name, !tt.want, tt.want, got)
		}
	}
	if got := en.T("priority.suggest", "Callers", 9, "Bots", 3); !strings.Contains(got, "9 callers for 3 bots") {
		t.Errorf("suggestion text %q does not carry the counts", got)
	}
}

// When most members of a relayed channel hold the capture role, the start
// reply and a manager's /status name the channel and say to keep the role to
// shot callers.
func TestCallerRoleTooBroadIsWarned(t *testing.T) {
	t.Parallel()
	warning := en.T("raid.caller_role_broad", "Holders", 9, "Members", 10, "Channel", "<#63>")
	if !strings.Contains(warning, "9 of 10 members in <#63>") {
		t.Errorf("warning %q does not carry the counts and the channel", warning)
	}
	for _, tooBroad := range []bool{false, true} {
		m := &fakeManager{statusFn: statusWithSpeakers(1, true)}
		m.breadth, m.tooBroad = manager.CallerRoleBreadth{ChannelID: 63, Holders: 9, Members: 10}, tooBroad
		h := newInteractionHarness(t, m)
		h.dispatch(slashPayload(memberJSON(permManage), "start"))
		if got := h.followUp(); strings.Contains(got, warning) != tooBroad {
			t.Errorf("too broad %v: start reply shows the warning %v:\n%s", tooBroad, !tooBroad, got)
		}
		<-h.buttons
	}

	m := raidFake(true)
	m.breadth, m.tooBroad = manager.CallerRoleBreadth{ChannelID: 63, Holders: 9, Members: 10}, true
	h := &CommandHandlers{manager: m}
	for _, tt := range []struct {
		name string
		v    statusViewer
		want bool
	}{
		{"manager", statusViewer{manager: true}, true},
		{"caller", statusViewer{caller: true}, false},
		{"member", statusViewer{}, false},
	} {
		if got := h.statusContent(runningRaid(testGuildID), tt.v, en); strings.Contains(got, warning) != tt.want {
			t.Errorf("%s: /status shows the warning %v, want %v:\n%s", tt.name, !tt.want, tt.want, got)
		}
	}
	m.tooBroad = false
	if got := h.statusContent(runningRaid(testGuildID), statusViewer{manager: true}, en); strings.Contains(got, warning) {
		t.Errorf("/status warns while the role is not too broad:\n%s", got)
	}
}
