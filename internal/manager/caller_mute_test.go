package manager

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/ally"
	"github.com/sealbro/go-discord-caller/internal/guild"
)

const (
	muteTestCallerA snowflake.ID = 7301
	muteTestCallerB snowflake.ID = 7302
	muteTestMember  snowflake.ID = 7303
	muteTestGuestA  snowflake.ID = 7304
	muteTestGuestB  snowflake.ID = 7305
	muteTestElsewh  snowflake.ID = 7306
	muteTestOtherCh snowflake.ID = 7390
)

func startMuteTestRaid(t *testing.T, f *callerRoleFixture, mode guild.RaidMode) (ally.Code, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	code, err := f.m.StartVoiceRaid(ctx, testGuildID, cancel, mode)
	if err != nil {
		cancel()
		t.Fatalf("start: %v", err)
	}
	return code, cancel
}

func stopMuteTestRaid(t *testing.T, f *callerRoleFixture, guildID snowflake.ID) {
	t.Helper()
	if err := f.m.StopVoiceRaid(context.Background(), guildID); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

func TestSetCallerMuted_NoRaidChangesNothing(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	if f.m.SetCallerMuted(testGuildID, muteTestCallerA, true) {
		t.Fatal("muting reported success with no raid running")
	}
}

func TestSetCallerMuted_FilterDropsTheMutedCallerOnly(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	ownerCh := roleTestChannels[testGuildID][0]
	putInVoice(f, muteTestCallerA, ownerCh, false, roleTestCallerRoleID)
	putInVoice(f, muteTestCallerB, ownerCh, false, roleTestCallerRoleID)
	_, cancel := startMuteTestRaid(t, f, guild.RaidModeOneCaller)
	defer cancel()
	defer stopMuteTestRaid(t, f, testGuildID)
	filter := f.m.sessionFilter(testGuildID)

	if !f.m.SetCallerMuted(testGuildID, muteTestCallerA, true) {
		t.Fatal("mute refused during a raid")
	}
	if filter.Admit(muteTestCallerA) {
		t.Error("a caller who muted themselves is still relayed")
	}
	if !filter.Admit(muteTestCallerB) {
		t.Error("muting one caller stopped relaying another")
	}

	f.m.SetCallerMuted(testGuildID, muteTestCallerA, false)
	if !filter.Admit(muteTestCallerA) {
		t.Error("a caller who unmuted is still not relayed")
	}
}

func TestSetCallerMuted_LastsForOneRaidOnly(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	putInVoice(f, muteTestCallerA, roleTestChannels[testGuildID][0], false, roleTestCallerRoleID)
	_, cancel := startMuteTestRaid(t, f, guild.RaidModeOneCaller)
	f.m.SetCallerMuted(testGuildID, muteTestCallerA, true)
	stopMuteTestRaid(t, f, testGuildID)
	cancel()

	_, cancel = startMuteTestRaid(t, f, guild.RaidModeOneCaller)
	defer cancel()
	defer stopMuteTestRaid(t, f, testGuildID)
	if f.m.ViewerVoice(testGuildID, muteTestCallerA).Muted {
		t.Error("a mute from the last raid carried into the next one")
	}
	if !f.m.sessionFilter(testGuildID).Admit(muteTestCallerA) {
		t.Error("a caller muted in the last raid is not relayed in the next one")
	}
}

// The deaf controller must count a muted caller as absent, or a channel whose
// only caller muted themselves keeps its bot undeafened for nothing. Muting
// one of two callers leaves the bot hearing the other.
func TestSetCallerMuted_DeafensTheChannelBotWhenItsLastCallerMutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := withCallerRole(newCallerRoleFixture(t))
		deafs := &deafRest{}
		f.m.ownerClient.Rest = deafs
		speakerCh := roleTestChannels[testGuildID][1]
		putInVoice(f, muteTestCallerA, speakerCh, false, roleTestCallerRoleID)
		putInVoice(f, muteTestCallerB, speakerCh, false, roleTestCallerRoleID)
		_, cancel := startMuteTestRaid(t, f, guild.RaidModeGuildCaller)
		defer cancel()
		settle(deafenDelay)

		speakerDeaf := func() bool {
			deafs.mu.Lock()
			defer deafs.mu.Unlock()
			deaf := false
			for _, c := range deafs.changes {
				if c.botID == roleTestSpeakerID {
					deaf = c.deaf
				}
			}
			return deaf
		}
		if speakerDeaf() {
			t.Fatalf("speaker deaf with two callers in its channel (changes %v)", deafs.changes)
		}

		f.m.SetCallerMuted(testGuildID, muteTestCallerA, true)
		settle(deafenDelay)
		if speakerDeaf() {
			t.Fatal("speaker deafened while its channel still has an unmuted caller")
		}

		f.m.SetCallerMuted(testGuildID, muteTestCallerB, true)
		settle(deafenDelay - time.Nanosecond)
		if speakerDeaf() {
			t.Fatal("speaker deafened before the deafen delay")
		}
		settle(time.Nanosecond)
		if !speakerDeaf() {
			t.Fatalf("speaker still hearing %v after the last caller in its channel muted (changes %v)", deafenDelay, deafs.changes)
		}

		f.m.SetCallerMuted(testGuildID, muteTestCallerB, false)
		synctest.Wait()
		if speakerDeaf() {
			t.Fatal("speaker not undeafened at once when a caller unmuted")
		}

		stopMuteTestRaid(t, f, testGuildID)
		synctest.Wait()
	})
}

func TestViewerVoice_PlacesTheViewer(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	ownerCh, speakerCh := roleTestChannels[testGuildID][0], roleTestChannels[testGuildID][1]
	putInVoice(f, muteTestCallerA, ownerCh, false, roleTestCallerRoleID)
	putInVoice(f, muteTestCallerB, speakerCh, false, roleTestCallerRoleID)
	putInVoice(f, muteTestElsewh, muteTestOtherCh, false, roleTestCallerRoleID)

	if got := f.m.ViewerVoice(testGuildID, muteTestCallerA); got != (ViewerVoice{ChannelID: ownerCh}) {
		t.Errorf("no raid: viewer = %+v, want only the channel", got)
	}

	_, cancel := startMuteTestRaid(t, f, guild.RaidModeOneCaller)
	defer cancel()
	defer stopMuteTestRaid(t, f, testGuildID)
	f.m.SetCallerMuted(testGuildID, muteTestCallerA, true)

	cases := []struct {
		name string
		user snowflake.ID
		want ViewerVoice
	}{
		{"owner channel captures in one caller mode", muteTestCallerA, ViewerVoice{ChannelID: ownerCh, InRaid: true, Captured: true, Muted: true}},
		{"speaker channel only listens in one caller mode", muteTestCallerB, ViewerVoice{ChannelID: speakerCh, InRaid: true}},
		{"a channel without a bot", muteTestElsewh, ViewerVoice{ChannelID: muteTestOtherCh}},
		{"not in voice", muteTestMember, ViewerVoice{}},
	}
	for _, c := range cases {
		if got := f.m.ViewerVoice(testGuildID, c.user); got != c.want {
			t.Errorf("%s: viewer = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestRaidCallers_NamesOwnCallersAndCountsAllies(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	hostOwnerCh, hostSpeakerCh := roleTestChannels[testGuildID][0], roleTestChannels[testGuildID][1]
	guestSpeakerCh := roleTestChannels[roleTestGuestGuildID][1]
	putInVoice(f, muteTestCallerA, hostOwnerCh, false, roleTestCallerRoleID)
	putInVoice(f, muteTestCallerB, hostSpeakerCh, false, roleTestCallerRoleID)
	putInVoice(f, muteTestMember, hostSpeakerCh, false, viewTestOtherRole)
	putInVoice(f, muteTestElsewh, muteTestOtherCh, false, roleTestCallerRoleID)
	putInGuildVoice(f, roleTestGuestGuildID, muteTestGuestA, guestSpeakerCh, false, roleTestCallerRoleID)
	putInGuildVoice(f, roleTestGuestGuildID, muteTestGuestB, guestSpeakerCh, false, roleTestCallerRoleID)
	f.caches.AddGuild(discord.CacheGuild{Guild: discord.Guild{ID: roleTestGuestGuildID, Name: "Guest server"}})

	code, cancel := startMuteTestRaid(t, f, guild.RaidModeGuildCaller)
	defer cancel()
	defer stopMuteTestRaid(t, f, testGuildID)
	guestCtx, guestCancel := context.WithCancel(context.Background())
	defer guestCancel()
	if _, err := f.m.JoinSession(guestCtx, roleTestGuestGuildID, guestCancel, guild.RaidModeAllyCaller, code); err != nil {
		t.Fatalf("guest join: %v", err)
	}
	defer stopMuteTestRaid(t, f, roleTestGuestGuildID)
	f.m.SetCallerMuted(testGuildID, muteTestCallerB, true)
	f.m.SetCallerMuted(roleTestGuestGuildID, muteTestGuestB, true)

	got, ok := f.m.RaidCallers(testGuildID)
	if !ok {
		t.Fatal("no callers reported during a raid")
	}
	if !slices.Equal(got.Active, []snowflake.ID{muteTestCallerA}) || !slices.Equal(got.Muted, []snowflake.ID{muteTestCallerB}) {
		t.Errorf("host callers active %v muted %v, want [%d] and [%d]", got.Active, got.Muted, muteTestCallerA, muteTestCallerB)
	}
	if want := []AllyCallers{{GuildName: "Guest server", Active: 1, Muted: 1}}; !slices.Equal(got.Allies, want) {
		t.Errorf("allies = %+v, want %+v", got.Allies, want)
	}
	if _, ok := f.m.RaidCallers(muteTestOtherCh); ok {
		t.Error("callers reported for a server with no raid")
	}
}
