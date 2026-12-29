package manager

import (
	"context"
	"testing"

	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
)

const breadthTestFirstMember snowflake.ID = 7501

// seats is who sits in one voice channel.
type seats struct{ holders, listeners int }

// breadthRaid starts a raid with owner and speaker in the fixture's two
// channels. One shot caller relays the owner's channel only, Squad callers
// both.
func breadthRaid(t *testing.T, mode guild.RaidMode, owner, speaker seats, muted int) *callerRoleFixture {
	t.Helper()
	f := withCallerRole(newCallerRoleFixture(t))
	next := breadthTestFirstMember
	for i, occ := range []seats{owner, speaker} {
		channelID := roleTestChannels[testGuildID][i]
		for range occ.holders {
			putInVoice(f, next, channelID, false, roleTestCallerRoleID)
			next++
		}
		for range occ.listeners {
			putInVoice(f, next, channelID, false, viewTestOtherRole)
			next++
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := f.m.StartVoiceRaid(ctx, testGuildID, cancel, mode); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		_ = f.m.StopVoiceRaid(context.Background(), testGuildID)
		cancel()
	})
	for i := range muted {
		f.m.SetCallerMuted(testGuildID, breadthTestFirstMember+snowflake.ID(i), true)
	}
	return f
}

func TestCallerRoleTooBroad_AnyChannelPastSixtyPercent(t *testing.T) {
	one, squad := guild.RaidModeOneCaller, guild.RaidModeGuildCaller
	ownerCh, speakerCh := roleTestChannels[testGuildID][0], roleTestChannels[testGuildID][1]
	for _, tt := range []struct {
		name           string
		mode           guild.RaidMode
		owner, speaker seats
		muted          int
		want           *CallerRoleBreadth
	}{
		{"exactly 60 percent", one, seats{3, 2}, seats{}, 0, nil},
		{"past 60 percent", one, seats{4, 2}, seats{}, 0, &CallerRoleBreadth{ownerCh, 4, 6}},
		{"two members are too few", one, seats{2, 0}, seats{}, 0, nil},
		{"three members are enough", one, seats{3, 0}, seats{}, 0, &CallerRoleBreadth{ownerCh, 3, 3}},
		{"one channel is enough while the raid as a whole is not", squad, seats{3, 0}, seats{0, 3}, 0, &CallerRoleBreadth{ownerCh, 3, 3}},
		{"the raid as a whole is not enough", squad, seats{2, 0}, seats{3, 2}, 0, nil},
		{"the broadest channel is named", squad, seats{4, 2}, seats{3, 0}, 0, &CallerRoleBreadth{speakerCh, 3, 3}},
		{"channels the raid does not relay are left out", one, seats{2, 0}, seats{3, 0}, 0, nil},
		{"muted callers still hold the role", one, seats{4, 2}, seats{}, 3, &CallerRoleBreadth{ownerCh, 4, 6}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := breadthRaid(t, tt.mode, tt.owner, tt.speaker, tt.muted)
			got, ok := f.m.CallerRoleTooBroad(testGuildID)
			switch {
			case tt.want == nil && ok:
				t.Errorf("warned about %+v, want no warning", got)
			case tt.want != nil && (!ok || got != *tt.want):
				t.Errorf("CallerRoleTooBroad = %+v, %v; want %+v", got, ok, *tt.want)
			}
		})
	}
}

func TestCallerRoleTooBroad_NoRaid(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	for i := range 6 {
		putInVoice(f, breadthTestFirstMember+snowflake.ID(i), roleTestChannels[testGuildID][0], false, roleTestCallerRoleID)
	}
	if got, ok := f.m.CallerRoleTooBroad(testGuildID); ok {
		t.Errorf("warned with no raid running: %+v", got)
	}
}
