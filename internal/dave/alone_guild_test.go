package dave

import (
	"context"
	"log/slog"
	"testing"

	"github.com/disgoorg/godave"
	"github.com/disgoorg/snowflake/v2"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// guildConn is a fakeConn that knows its guild, as disgo's voice.Conn does.
type guildConn struct {
	fakeConn
	guildID snowflake.ID
}

func (c *guildConn) GuildID() snowflake.ID { return c.guildID }

// aloneFrames returns the per-guild alone counter of botUserID in guildID
// after collections more collections, or -1 when it was not sent.
func aloneFrames(t *testing.T, reader *metric.ManualReader, collections int, botUserID, guildID string) int64 {
	t.Helper()
	got := int64(-1)
	for range collections {
		got = -1
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatalf("Collect: %v", err)
		}
		for _, sm := range rm.ScopeMetrics {
			for _, md := range sm.Metrics {
				if md.Name != "gdc.dave.unsent_alone.total" {
					continue
				}
				sum, ok := md.Data.(metricdata.Sum[int64])
				if !ok {
					t.Fatalf("gdc.dave.unsent_alone.total is %T, want Sum[int64]", md.Data)
				}
				for _, p := range sum.DataPoints {
					b, _ := p.Attributes.Value("bot_user_id")
					g, _ := p.Attributes.Value("guild_id")
					if b.AsString() == botUserID && g.AsString() == guildID {
						got = p.Value
					}
				}
			}
		}
	}
	return got
}

// The per-bot alone count cannot say where the bot was: one bot is in voice in
// many guilds at once. The guild comes from the conn, so each guild's frames
// are counted on their own.
func TestAloneFramesAreCountedPerGuild(t *testing.T) {
	stats := NewStats()
	reader, _ := newReader(t, stats)
	inner := func(*slog.Logger, godave.UserID, godave.Callbacks) godave.Session { return &encryptingSession{} }
	newSession := Instrument(inner, stats)
	inGuildA := newSession(slog.Default(), "speaker-1", &guildConn{guildID: 701})
	inGuildB := newSession(slog.Default(), "speaker-1", &guildConn{guildID: 702})

	recordUnsent(inGuildA, 25)
	recordUnsent(inGuildB, 3)

	// A quiet counter first resends its previous value, then the new one.
	const collections = 3
	if got := aloneFrames(t, reader, collections, "speaker-1", "701"); got != 25 {
		t.Errorf("alone frames in guild 701 = %d, want 25", got)
	}
	if got := aloneFrames(t, reader, 1, "speaker-1", "702"); got != 3 {
		t.Errorf("alone frames in guild 702 = %d, want 3", got)
	}
}

// A bot with company is not alone, so its unsent frames stay out of the
// per-guild count, as they stay out of the per-bot one.
func TestFramesWithCompanyAreNotCountedPerGuild(t *testing.T) {
	stats := NewStats()
	reader, _ := newReader(t, stats)
	inner := func(*slog.Logger, godave.UserID, godave.Callbacks) godave.Session { return &encryptingSession{} }
	session := Instrument(inner, stats)(slog.Default(), "speaker-1", &guildConn{guildID: 701})
	session.AddUser("listener")

	recordUnsent(session, 4)

	if got := aloneFrames(t, reader, 3, "speaker-1", "701"); got != -1 {
		t.Errorf("bot with company sent an alone count of %d for its guild, want no series", got)
	}
}
