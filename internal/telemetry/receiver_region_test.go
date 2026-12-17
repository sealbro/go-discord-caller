package telemetry

import (
	"context"
	"slices"
	"testing"

	"github.com/disgoorg/snowflake/v2"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// regionsByInstrument returns, per instrument, the sorted region label of each
// data point recorded for guildID, with "" for a point that carries none.
func regionsByInstrument(t *testing.T, reader *sdkmetric.ManualReader, guildID string) map[string][]string {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect: %v", err)
	}
	got := map[string][]string{}
	add := func(name string, attrs attribute.Set) {
		if g, _ := attrs.Value("guild_id"); g.AsString() != guildID {
			return
		}
		region, _ := attrs.Value("region")
		got[name] = append(got[name], region.AsString())
	}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			switch data := m.Data.(type) {
			case metricdata.Histogram[float64]:
				for _, dp := range data.DataPoints {
					add(m.Name, dp.Attributes)
				}
			case metricdata.Sum[int64]:
				for _, dp := range data.DataPoints {
					add(m.Name, dp.Attributes)
				}
			}
		}
	}
	for name := range got {
		slices.Sort(got[name])
	}
	return got
}

// Receive jitter and frame loss carry the voice region of the capturing bot's
// connection, so loss can be traced to a far-away voice server. A bot whose
// region is not known yet is filed under "unknown". Receive duration measures
// our own work, not the network, and stays per guild.
func TestReceiverLabelsJitterAndLossWithRegion(t *testing.T) {
	t.Parallel()

	reader := sdkmetric.NewManualReader()
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}

	const (
		guildID    = snowflake.ID(711)
		nearBot    = snowflake.ID(712)
		farBot     = snowflake.ID(713)
		unknownBot = snowflake.ID(714)
	)
	m.Voice.SetRegion(guildID, nearBot, "c-fra12-50a8bfa.discord.media:443")
	m.Voice.SetRegion(guildID, farBot, "c-nrt3-1fa39d.discord.media:443")

	gm := m.ForGuild(context.Background(), guildID)
	for _, botID := range []snowflake.ID{nearBot, farBot, unknownBot} {
		rec := gm.Receiver(botID)
		rec.RecordReceiveInterval(20)
		rec.RecordSourceFramesLost()
		rec.RecordReceive(0.1)
	}

	got := regionsByInstrument(t, reader, guildID.String())
	want := []string{"c-fra", "c-nrt", "unknown"}
	for _, name := range []string{"gdc.opus.receive.interval", "gdc.opus.source.frames.lost.total"} {
		if !slices.Equal(got[name], want) {
			t.Errorf("%s regions = %q, want %q", name, got[name], want)
		}
	}
	if d := got["gdc.opus.receive.duration"]; !slices.Equal(d, []string{""}) {
		t.Errorf("gdc.opus.receive.duration regions = %q, want one series with no region", d)
	}
}
