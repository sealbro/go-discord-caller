package manager

import (
	"context"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

const suggestTestFirstCaller snowflake.ID = 7401

// suggestRaid starts a One shot caller raid, owner plus one speaker, with
// callers in the owner's channel and muted of them muted.
func suggestRaid(t *testing.T, callers, muted int, opts ...StartOption) *callerRoleFixture {
	t.Helper()
	f := withCallerRole(newCallerRoleFixture(t))
	f.caches.AddRole(discord.Role{ID: roleTestCallerRoleID, GuildID: testGuildID, Permissions: discord.PermissionSpeak | discord.PermissionPrioritySpeaker})
	for i := range callers {
		putInVoice(f, suggestTestFirstCaller+snowflake.ID(i), roleTestChannels[testGuildID][0], false, roleTestCallerRoleID)
	}
	_, cancel, err := startHostRaid(t, f, opts...)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		_ = f.m.StopVoiceRaid(context.Background(), testGuildID)
		cancel()
	})
	for i := range muted {
		f.m.SetCallerMuted(testGuildID, suggestTestFirstCaller+snowflake.ID(i), true)
	}
	return f
}

// Two callers per bot, the owner counted, is where the suggestion starts: the
// fixture's raid has the owner and one speaker, so four callers.
func TestSuggestPriority_TwoCallersPerBot(t *testing.T) {
	for _, tt := range []struct {
		name           string
		callers, muted int
		want           bool
	}{
		{"one short", 3, 0, false},
		{"exactly two per bot", 4, 0, true},
		{"muted callers do not count", 5, 2, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := suggestRaid(t, tt.callers, tt.muted)
			got, ok := f.m.SuggestPriority(testGuildID)
			if ok != tt.want {
				t.Fatalf("suggested = %v, want %v (got %+v)", ok, tt.want, got)
			}
			if ok && (got.Callers != tt.callers-tt.muted || got.Bots != 2) {
				t.Errorf("suggestion = %+v, want %d callers for 2 bots", got, tt.callers-tt.muted)
			}
		})
	}
}

func TestSuggestPriority_QuietOncePriorityIsDecided(t *testing.T) {
	t.Run("no raid", func(t *testing.T) {
		f := withCallerRole(newCallerRoleFixture(t))
		if _, ok := f.m.SuggestPriority(testGuildID); ok {
			t.Error("suggested with no raid running")
		}
	})
	t.Run("priority already on", func(t *testing.T) {
		f := suggestRaid(t, 6, 0)
		f.m.sessionFilter(testGuildID).SetPriorityMode(true)
		if _, ok := f.m.SuggestPriority(testGuildID); ok {
			t.Error("suggested priority mode while it is on")
		}
	})
	t.Run("a manager switched it off during the raid", func(t *testing.T) {
		f := suggestRaid(t, 6, 0)
		f.m.SetPriorityMode(testGuildID, false)
		if _, ok := f.m.SuggestPriority(testGuildID); ok {
			t.Error("suggested priority mode after a manager turned it off")
		}
	})
	t.Run("started with priority off on purpose", func(t *testing.T) {
		f := suggestRaid(t, 6, 0, WithPriorityMode(false))
		if _, ok := f.m.SuggestPriority(testGuildID); ok {
			t.Error("suggested priority mode after /start chose it off")
		}
	})
}

func TestSuggestPriority_NamesARoleWithoutPrioritySpeaker(t *testing.T) {
	f := suggestRaid(t, 4, 0)
	if got, _ := f.m.SuggestPriority(testGuildID); got.RoleLacksPriority != 0 {
		t.Errorf("RoleLacksPriority = %d for a role that has Priority Speaker", got.RoleLacksPriority)
	}
	f.caches.AddRole(discord.Role{ID: roleTestCallerRoleID, GuildID: testGuildID, Permissions: discord.PermissionSpeak})
	if got, _ := f.m.SuggestPriority(testGuildID); got.RoleLacksPriority != roleTestCallerRoleID {
		t.Errorf("RoleLacksPriority = %d, want the capture role %d", got.RoleLacksPriority, roleTestCallerRoleID)
	}
}
