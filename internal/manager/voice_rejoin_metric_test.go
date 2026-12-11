package manager

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/sealbro/go-discord-caller/internal/guild"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// rejoins returns the gdc.voice.rejoin.duration sample counts by reason/outcome.
func rejoins(t *testing.T, reader *sdkmetric.ManualReader) map[string]uint64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	got := map[string]uint64{}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			if md.Name != "gdc.voice.rejoin.duration" {
				continue
			}
			for _, dp := range md.Data.(metricdata.Histogram[float64]).DataPoints {
				reason, _ := dp.Attributes.Value("reason")
				outcome, _ := dp.Attributes.Value("outcome")
				got[reason.AsString()+"/"+outcome.AsString()] += dp.Count
			}
		}
	}
	return got
}

// Each rejoin during a raid is counted with what triggered it and how it ended,
// so a burst of rejoins in production can be told apart by cause.
func TestReconnectBotChannel_RecordsReasonAndOutcome(t *testing.T) {
	cases := []struct {
		name    string
		reason  RejoinReason
		arrange func(f *callerRoleFixture)
		want    string
	}{
		{name: "rejoined", reason: RejoinMoved, want: "moved/rejoined"},
		{
			name:   "raid ended during the join",
			reason: RejoinLeftVoice,
			arrange: func(f *callerRoleFixture) {
				f.speakerVM.onOpen = func() {
					f.m.mu.Lock()
					f.m.statuses[testGuildID].Session = nil
					f.m.mu.Unlock()
				}
			},
			want: "left_voice/abandoned",
		},
		{
			name:    "both join attempts failed",
			reason:  RejoinEncryptStall,
			arrange: func(f *callerRoleFixture) { f.speakerConn.openErr = errors.New("join refused") },
			want:    "encrypt_stall/failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The failed case waits out the real reconnect backoff; fake time
			// makes that instant.
			synctest.Test(t, func(t *testing.T) {
				f := withCallerRole(newCallerRoleFixture(t))
				reader := withRecordedMetrics(t, f)
				f.m.mu.Lock()
				f.m.statuses[testGuildID].Session = &guild.Session{GuildID: testGuildID}
				f.m.mu.Unlock()
				if tc.arrange != nil {
					tc.arrange(f)
				}

				f.m.ReconnectBotChannel(context.Background(), testGuildID, roleTestSpeakerID, tc.reason)

				got := rejoins(t, reader)
				if got[tc.want] != 1 || len(got) != 1 {
					t.Errorf("rejoin samples = %v, want exactly one %s", got, tc.want)
				}
			})
		})
	}
}

// A bot with nothing to rejoin is not a rejoin and must not be counted.
func TestReconnectBotChannel_NoRaidRecordsNothing(t *testing.T) {
	f := withCallerRole(newCallerRoleFixture(t))
	reader := withRecordedMetrics(t, f)

	f.m.ReconnectBotChannel(context.Background(), testGuildID, roleTestSpeakerID, RejoinLeftVoice)

	if got := rejoins(t, reader); len(got) != 0 {
		t.Errorf("rejoin samples = %v with no raid running, want none", got)
	}
}

// The rejoin log says whether the bot still held a conn in its bound channel,
// which tells a stale leave event (bot still connected) from a real one.
func TestReconnectBotChannel_LogsConnStateAtStart(t *testing.T) {
	bound := roleTestChannels[testGuildID][1]
	cases := []struct {
		name    string
		arrange func(f *callerRoleFixture)
		want    string
	}{
		{
			name:    "still in the bound channel",
			arrange: func(f *callerRoleFixture) { f.speakerConn.channelID = bound },
			want:    "connOpen=true connInBoundChannel=true",
		},
		{
			name:    "in another channel",
			arrange: func(f *callerRoleFixture) { f.speakerConn.channelID = bound + 1 },
			want:    "connOpen=true connInBoundChannel=false",
		},
		{
			name: "conn already closed",
			arrange: func(f *callerRoleFixture) {
				f.speakerVM.conn = nil
				f.speakerVM.onOpen = func() { f.speakerVM.conn = f.speakerConn }
			},
			want: "connOpen=false connInBoundChannel=false",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The bound-channel case waits out waitSpeakerConnDrained's 500 ms poll.
			synctest.Test(t, func(t *testing.T) {
				logs := &bytes.Buffer{}
				prevLogger := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
				t.Cleanup(func() { slog.SetDefault(prevLogger) })

				f := withCallerRole(newCallerRoleFixture(t))
				f.m.mu.Lock()
				f.m.statuses[testGuildID].Session = &guild.Session{GuildID: testGuildID}
				f.m.mu.Unlock()
				tc.arrange(f)

				f.m.ReconnectBotChannel(context.Background(), testGuildID, roleTestSpeakerID, RejoinLeftVoice)

				var line string
				for l := range strings.Lines(logs.String()) {
					if strings.Contains(l, "reconnect: rejoining bound channel") {
						line = l
					}
				}
				if !strings.Contains(line, tc.want) {
					t.Errorf("rejoin log line = %q, want it to carry %q", line, tc.want)
				}
			})
		})
	}
}
