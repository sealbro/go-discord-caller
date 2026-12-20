package manager

import (
	"bytes"
	"context"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"

	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
)

// labelProbe stands in for a goroutine the voice library starts while a bot
// joins. It parks until released, so it shows in the goroutine profile with
// the labels it inherited.
func labelProbe(started chan<- struct{}, release <-chan struct{}) {
	close(started)
	<-release
}

// openWithLabelProbe is a voice conn open that starts a labelProbe. It returns
// once the probe runs, because a goroutine that has not been scheduled yet is
// missing from the profile. The probes are gone when the test ends, so the next
// one cannot find them.
func openWithLabelProbe(t *testing.T) func(context.Context) error {
	t.Helper()
	release := make(chan struct{})
	var probes sync.WaitGroup
	t.Cleanup(func() {
		close(release)
		probes.Wait()
	})
	return func(context.Context) error {
		started := make(chan struct{})
		probes.Go(func() { labelProbe(started, release) })
		<-started
		return nil
	}
}

// probeLabels returns the "# labels:" line of labelProbe's goroutine in the
// goroutine profile, or "" when it carries none.
func probeLabels(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&buf, 1); err != nil {
		t.Fatalf("goroutine profile: %v", err)
	}
	for group := range strings.SplitSeq(buf.String(), "\n\n") {
		if !strings.Contains(group, "manager.labelProbe") {
			continue
		}
		for line := range strings.SplitSeq(group, "\n") {
			if labels, ok := strings.CutPrefix(line, "# labels: "); ok {
				return labels
			}
		}
		return ""
	}
	t.Fatal("labelProbe goroutine is not in the goroutine profile")
	return ""
}

func TestRaidGoroutinesCarryTheGuildProfileLabel(t *testing.T) {
	cases := []struct {
		name    string
		guildID snowflake.ID
		start   func(f *callerRoleFixture, ctx context.Context, cancel context.CancelFunc) error
	}{
		{"host raid", testGuildID, func(f *callerRoleFixture, ctx context.Context, cancel context.CancelFunc) error {
			_, err := f.m.StartVoiceRaid(ctx, testGuildID, cancel, guild.RaidModeOneCaller)
			return err
		}},
		{"guest join", roleTestGuestGuildID, func(f *callerRoleFixture, ctx context.Context, cancel context.CancelFunc) error {
			f.m.sessions.Create(roleTestHostCode, testGuildID, guild.RaidModeGuildCaller)
			_, err := f.m.JoinSession(ctx, roleTestGuestGuildID, cancel, guild.RaidModeAllyListener, roleTestHostCode)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := withCallerRole(newCallerRoleFixture(t))
			f.ownerConn.open = openWithLabelProbe(t)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := tc.start(f, ctx, cancel); err != nil {
				t.Fatalf("start: %v", err)
			}

			want := `{"guild_id":"` + tc.guildID.String() + `"}`
			if got := probeLabels(t); got != want {
				t.Errorf("goroutine started during the raid's voice join has profile labels %q, want %q: Pyroscope cannot split its CPU by guild", got, want)
			}
		})
	}
}

func TestRejoinGoroutinesCarryTheGuildProfileLabel(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	ctx, cancel, err := startHostRaid(t, f)
	defer cancel()
	if err != nil {
		t.Fatalf("StartVoiceRaid: %v", err)
	}
	f.ownerConn.open = openWithLabelProbe(t)

	f.m.ReconnectBotChannel(ctx, testGuildID, testBotID, RejoinLeftVoice)

	want := `{"guild_id":"` + testGuildID.String() + `"}`
	if got := probeLabels(t); got != want {
		t.Errorf("goroutine started during a rejoin has profile labels %q, want %q: CPU after a rejoin goes unattributed", got, want)
	}
}
