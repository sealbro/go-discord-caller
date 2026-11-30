package bot

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/i18n"
)

const priorityOption = `{"name":"priority","type":5,"value":%s}`

func priorityOpt(v string) string { return strings.Replace(priorityOption, "%s", v, 1) }

func TestStartPriorityOption(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		options  []string
		startErr error
		want     []bool
		forgets  int
	}{
		{"option on is requested for the raid", []string{priorityOpt("true")}, nil, []bool{true}, 0},
		{"option off is requested for the raid", []string{priorityOpt("false")}, nil, []bool{false}, 0},
		{"no option leaves the setup default to the raid", nil, nil, nil, 0},
		{"a failed start drops the request", []string{priorityOpt("true")}, errors.New("boom"), []bool{true}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &fakeManager{
				statusFn: statusWithSpeakers(1, true),
				startFn:  func(guild.RaidMode) (ally.Code, error) { return "", tt.startErr },
			}
			h := newInteractionHarness(t, m)
			h.dispatch(slashPayload(memberJSON(permManage), "start", tt.options...))
			h.followUp()
			m.mu.Lock()
			defer m.mu.Unlock()
			if !slices.Equal(m.priorityRequests, tt.want) || m.priorityForgets != tt.forgets {
				t.Errorf("requests %v, forgets %d; want %v, %d", m.priorityRequests, m.priorityForgets, tt.want, tt.forgets)
			}
		})
	}
}

func TestStartReplyPriorityLines(t *testing.T) {
	t.Parallel()
	role := snowflake.ID(62)
	hint := en.T("raid.priority_mode_hint")
	tip := en.T("raid.priority_permission_tip", "Role", "<@&62>")
	for _, tt := range []struct {
		name              string
		on, lacks         bool
		wantHint, wantTip bool
	}{
		{"priority mode off", false, false, false, false},
		{"off, role lacks the permission: no tip", false, true, false, false},
		{"on, role has the permission", true, false, true, false},
		{"on, role lacks the permission", true, true, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var started atomic.Bool
			m := &fakeManager{
				startFn: func(guild.RaidMode) (ally.Code, error) { started.Store(true); return "", nil },
				statusFn: func(g snowflake.ID) guild.Status {
					st := statusWithSpeakers(1, true)(g)
					st.CallerRoleID = &role
					if started.Load() {
						st.Session = &guild.Session{}
						st.PriorityMode = tt.on
						st.CaptureRoleLacksPriority = tt.lacks
					}
					return st
				},
			}
			h := newInteractionHarness(t, m)
			h.dispatch(slashPayload(memberJSON(permManage), "start"))
			got := h.followUp()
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
	})
	t.Run("no switch without a raid or for a non-manager", func(t *testing.T) {
		idle := newInteractionHarness(t, &fakeManager{statusFn: statusWithSpeakers(1, true)})
		if componentsHaveLabel(messageComponents(t, idle.dispatch(slashPayload(memberJSON(permManage), "status"))), en.T("btn.priority_turn_on")) {
			t.Error("switch offered with no raid running")
		}
		caller := newInteractionHarness(t, &fakeManager{hasActiveFn: always, statusFn: running, hasCallerRoleFn: func(snowflake.ID, []snowflake.ID) bool { return true }})
		if componentsHaveLabel(messageComponents(t, caller.dispatch(slashPayload(memberJSON(permNone), "status"))), en.T("btn.priority_turn_on")) {
			t.Error("switch offered to a capture-role member who cannot use it")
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
		if want := []string{"mode", "priority", "code"}; !slices.Equal(got, want) {
			t.Errorf("/start options = %v, want %v", got, want)
		}
		return
	}
	t.Fatal("no /start command built")
}
