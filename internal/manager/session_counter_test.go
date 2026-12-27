package manager

import (
	"context"
	"testing"

	"github.com/disgoorg/snowflake/v2"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func counterByGuild(t *testing.T, reader *sdkmetric.ManualReader, name string) map[snowflake.ID]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	out := map[snowflake.ID]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			if md.Name != name {
				continue
			}
			sum, ok := md.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("%s: unexpected data type %T", name, md.Data)
			}
			for _, dp := range sum.DataPoints {
				v, _ := dp.Attributes.Value(attribute.Key("guild_id"))
				id, err := snowflake.Parse(v.AsString())
				if err != nil {
					t.Fatalf("guild_id %q: %v", v.AsString(), err)
				}
				out[id] = dp.Value
			}
		}
	}
	return out
}

// A guild that has not raided costs no session series: on 2026-12-27 the zero
// every guild was primed with kept 162 series per counter alive for 27 guilds
// that raided. Its first raid must still reach increase(), which counts a step
// only between two samples (a series born holding 1 hid one on 2026-11-08), so
// the zero goes out once, ahead of the 1.
func TestSessionCounters_SilentUntilFirstRaidThenZeroBeforeOne(t *testing.T) {
	t.Parallel()
	h := newGuildMetricHarness(t)

	h.joinGuild(testGuildID)
	if _, cached := h.client.Caches.Guild(testGuildID); !cached {
		t.Fatalf("guild %s is not in the owner cache after joining", testGuildID)
	}
	for _, name := range []string{"gdc.voice.session.start.total", "gdc.voice.session.stop.total"} {
		if got, exported := counterByGuild(t, h.reader, name)[testGuildID]; exported {
			t.Fatalf("%s = %d for guild %s before any raid, want no series", name, got, testGuildID)
		}
	}

	h.svc.metrics.ForGuild(context.Background(), testGuildID).SessionStarted(2, "one_caller")
	for i, want := range []int64{0, 1} {
		got, exported := counterByGuild(t, h.reader, "gdc.voice.session.start.total")[testGuildID]
		if !exported || got != want {
			t.Fatalf("start total, export %d after the first raid = %d (exported %v), want %d", i+1, got, exported, want)
		}
	}
}
