package bot

import (
	"fmt"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/guild"
)

func TestStartUsesSetupDefaultMode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, saved, option, code string
		want                      guild.RaidMode
	}{
		{"saved default when /start names none", callerModeMany, "", "", guild.RaidModeGuildCaller},
		{"saved star default", callerModeOneMany, "", "", guild.RaidModeOneManyGuildCaller},
		{"/start option beats the saved default", callerModeOneMany, callerModeOne, "", guild.RaidModeOneCaller},
		{"a guest join ignores the host-side default", callerModeMany, "", "CODE2345", guild.RaidModeAllyListener},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var joinedAs []guild.RaidMode
			m := &fakeManager{defaultMode: tt.saved}
			m.joinFn = func(mode guild.RaidMode, _ ally.Code) (guild.RaidMode, error) {
				joinedAs = append(joinedAs, mode)
				return mode, nil
			}
			h := newInteractionHarness(t, m)
			var opts []string
			if tt.option != "" {
				opts = append(opts, stringOption("mode", tt.option))
			}
			if tt.code != "" {
				opts = append(opts, stringOption("code", tt.code))
			}
			h.dispatch(slashPayload(memberJSON(permManage), "start", opts...))
			h.followUp()

			m.mu.Lock()
			got := append(append([]guild.RaidMode(nil), m.startModes...), joinedAs...)
			m.mu.Unlock()
			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("raid started as %v, want [%v]", got, tt.want)
			}
		})
	}
}

func TestSetupDefaultModeMenu(t *testing.T) {
	t.Parallel()
	pick := func(who, value string) string {
		return componentPayload(who, defaultModeMenuID, componentText, fmt.Sprintf(`"values":[%q]`, value))
	}

	t.Run("nothing saved marks One shot caller", func(t *testing.T) {
		t.Parallel()
		ready := newWizardServer().withRole().withOwnerChannel().withSpeaker(wizardSpeaker1, boundChannel+1)
		h := newInteractionHarness(t, ready.manager())
		resp := h.dispatch(slashPayload(memberJSON(permAdmin), "setup"))
		if got := defaultModeMarked(t, messageComponents(t, resp)); got != callerModeOne {
			t.Errorf("marked default = %q, want %q", got, callerModeOne)
		}
	})

	t.Run("a pick is saved and shown as the default", func(t *testing.T) {
		t.Parallel()
		m := &fakeManager{}
		h := newInteractionHarness(t, m)
		for _, choice := range []string{callerModeMany, callerModeOneMany, callerModeOne} {
			upd := wantUpdate(t, h.dispatch(pick(memberJSON(permAdmin), choice)), mainMenuStart(en))
			if got := m.DefaultMode(testGuildID); got != choice {
				t.Fatalf("saved default = %q after picking %q", got, choice)
			}
			if got := defaultModeMarked(t, *upd.Components); got != choice {
				t.Errorf("redrawn menu marks %q, want %q", got, choice)
			}
		}
	})

	t.Run("an unknown value is refused", func(t *testing.T) {
		t.Parallel()
		m := &fakeManager{defaultMode: callerModeMany}
		h := newInteractionHarness(t, m)
		wantEphemeral(t, h.dispatch(pick(memberJSON(permAdmin), "bogus")), en.T("err.unexpected_data_type"))
		if got := m.DefaultMode(testGuildID); got != callerModeMany {
			t.Errorf("saved default = %q, want it left at %q", got, callerModeMany)
		}
	})

	t.Run("needs Administrator", func(t *testing.T) {
		t.Parallel()
		m := &fakeManager{}
		h := newInteractionHarness(t, m)
		wantEphemeral(t, h.dispatch(pick(memberJSON(permManage), callerModeMany)), en.T("err.need_admin"))
		if got := m.DefaultMode(testGuildID); got != "" {
			t.Errorf("a manager saved the default %q", got)
		}
	})
}

// defaultModeMarked returns the value marked as default in the main setup
// page's default-mode select, failing when the select is missing.
func defaultModeMarked(t *testing.T, components []discord.LayoutComponent) string {
	t.Helper()
	for _, c := range components {
		row, ok := c.(discord.ActionRowComponent)
		if !ok {
			continue
		}
		for _, ic := range row.Components {
			menu, ok := ic.(discord.StringSelectMenuComponent)
			if !ok || menu.CustomID != defaultModeMenuID {
				continue
			}
			for _, opt := range menu.Options {
				if opt.Default {
					return opt.Value
				}
			}
			return ""
		}
	}
	t.Fatal("main setup page has no default-mode select")
	return ""
}
