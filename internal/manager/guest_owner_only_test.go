package manager

import (
	"context"
	"errors"
	"testing"

	"github.com/sealbro/go-discord-caller/internal/guild"
)

// A guest server that relays through a single channel needs only the owner bot:
// it plays the host's audio and, in capture modes, captures its own callers.
// Requiring a speaker bot there made admins bind one to a channel nobody uses.
func TestJoinSessionWithOnlyTheOwnerBound(t *testing.T) {
	for _, mode := range []guild.RaidMode{guild.RaidModeAllyListener, guild.RaidModeAllyCaller, guild.RaidModeOneManyAllyCaller} {
		t.Run(string(mode), func(t *testing.T) {
			f := withCallerRole(newCallerRoleFixture(t))
			f.st.UnbindChannel(roleTestGuestGuildID, roleTestSpeakerID)
			f.m.sessions.Create(roleTestHostCode, testGuildID, guild.RaidModeGuildCaller)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			effective, err := f.m.JoinSession(ctx, roleTestGuestGuildID, cancel, mode, roleTestHostCode)
			if err != nil {
				t.Fatalf("JoinSession with only the owner bound: %v", err)
			}
			t.Cleanup(func() { _ = f.m.StopVoiceRaid(context.Background(), roleTestGuestGuildID) })

			if effective != mode {
				t.Errorf("effective mode = %s, want %s", effective, mode)
			}
			if !f.m.HasActiveSession(roleTestGuestGuildID) {
				t.Error("guest session was not committed")
			}
			if n := f.joins.Load(); n != 1 {
				t.Errorf("%d bot(s) joined voice, want only the owner", n)
			}
		})
	}
}

// Without a speaker the owner is the guest's only voice, so a guest whose owner
// cannot join has nothing to relay and must not report a running session.
func TestJoinSessionWithoutSpeakersFailsWhenOwnerCannotJoin(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	f.st.UnbindChannel(roleTestGuestGuildID, roleTestSpeakerID)
	f.ownerConn.openErr = errors.New("voice handshake timed out")
	f.m.sessions.Create(roleTestHostCode, testGuildID, guild.RaidModeGuildCaller)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, err := f.m.JoinSession(ctx, roleTestGuestGuildID, cancel, guild.RaidModeAllyListener, roleTestHostCode)

	if err == nil {
		_ = f.m.StopVoiceRaid(context.Background(), roleTestGuestGuildID)
		t.Fatal("JoinSession succeeded although neither a speaker nor the owner joined voice")
	}
	if f.m.HasActiveSession(roleTestGuestGuildID) {
		t.Error("a guest session with no bot in voice was committed")
	}
}

// The owner-only exception is the guest's: neither a guest with nothing bound
// nor a host (whose owner is the capture bot, not a destination) may start
// without a speaker.
func TestNoBoundSpeakersStillRefused(t *testing.T) {
	t.Run("guest with nothing bound", func(t *testing.T) {
		f := withCallerRole(newCallerRoleFixture(t))
		f.st.UnbindChannel(roleTestGuestGuildID, roleTestSpeakerID)
		f.st.UnbindChannel(roleTestGuestGuildID, testBotID)
		f.m.sessions.Create(roleTestHostCode, testGuildID, guild.RaidModeGuildCaller)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		_, err := f.m.JoinSession(ctx, roleTestGuestGuildID, cancel, guild.RaidModeAllyListener, roleTestHostCode)

		if !errors.Is(err, ErrNoBoundSpeakers) {
			t.Errorf("err = %v, want ErrNoBoundSpeakers", err)
		}
		if n := f.joins.Load(); n != 0 {
			t.Errorf("%d bot(s) joined voice for a refused join", n)
		}
	})
	t.Run("guest with nothing bound and no raid behind the code", func(t *testing.T) {
		f := withCallerRole(newCallerRoleFixture(t))
		f.st.UnbindChannel(roleTestGuestGuildID, roleTestSpeakerID)
		f.st.UnbindChannel(roleTestGuestGuildID, testBotID)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		_, err := f.m.JoinSession(ctx, roleTestGuestGuildID, cancel, guild.RaidModeAllyListener, roleTestHostCode)

		if !errors.Is(err, ErrNoBoundSpeakers) {
			t.Errorf("err = %v, want ErrNoBoundSpeakers before the code is looked up", err)
		}
	})
	t.Run("host", func(t *testing.T) {
		f := withCallerRole(newCallerRoleFixture(t))
		f.st.UnbindChannel(testGuildID, roleTestSpeakerID)

		_, cancel, err := startHostRaid(t, f)
		defer cancel()

		if !errors.Is(err, ErrNoBoundSpeakers) {
			t.Errorf("err = %v, want ErrNoBoundSpeakers", err)
		}
		if f.m.HasActiveSession(testGuildID) {
			t.Error("a host raid without speakers was committed")
		}
	})
}
