package telemetry

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

const (
	startTotal = "gdc.voice.session.start.total"
	stopTotal  = "gdc.voice.session.stop.total"
)

func newSessionCounterHarness(t *testing.T) (*SessionMetrics, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("session_counters_test"))
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}
	return &m.Session, reader
}

// exported collects once and returns the value each guild's series carries in
// that export; a guild missing from the map sent no sample.
func exported(t *testing.T, reader *sdkmetric.ManualReader, name string) map[snowflake.ID]int64 {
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
				t.Fatalf("%s: data type %T, want Sum[int64]", name, md.Data)
			}
			if !sum.IsMonotonic || sum.Temporality != metricdata.CumulativeTemporality {
				t.Fatalf("%s: monotonic=%v temporality=%v, want a cumulative counter", name, sum.IsMonotonic, sum.Temporality)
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

func wantSample(t *testing.T, reader *sdkmetric.ManualReader, name string, guild snowflake.ID, want int64) {
	t.Helper()
	got, ok := exported(t, reader, name)[guild]
	if !ok {
		t.Fatalf("%s: guild %s sent no sample, want %d", name, guild, want)
	}
	if got != want {
		t.Fatalf("%s: guild %s = %d, want %d", name, guild, got, want)
	}
}

func wantQuiet(t *testing.T, reader *sdkmetric.ManualReader, name string, guild snowflake.ID) {
	t.Helper()
	if got, ok := exported(t, reader, name)[guild]; ok {
		t.Fatalf("%s: guild %s sent %d, want no sample while nothing changed", name, guild, got)
	}
}

// Prometheus' increase() counts a step only between two samples, so the value
// before the change goes out once ahead of the new one: a series born holding 1
// hid a guild's first raid (2026-11-08). The new value then stays for the tail
// and stops at its end.
func TestSessionCounters_PreviousValueThenNewForTheTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, reader := newSessionCounterHarness(t)
		s.SessionStarted(context.Background(), 702, 2, "one_caller")

		wantSample(t, reader, startTotal, 702, 0)
		wantSample(t, reader, startTotal, 702, 1)
		time.Sleep(defaultCounterTail - time.Nanosecond)
		wantSample(t, reader, startTotal, 702, 1)
		time.Sleep(time.Nanosecond)
		wantQuiet(t, reader, startTotal, 702)
		wantQuiet(t, reader, stopTotal, 702)
	})
}

func TestSessionCounters_ChangeAfterQuietRepeatsPreviousValueOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, reader := newSessionCounterHarness(t)
		ctx := context.Background()
		s.SessionStarted(ctx, 703, 2, "one_caller")
		wantSample(t, reader, startTotal, 703, 0)
		wantSample(t, reader, startTotal, 703, 1)
		time.Sleep(3 * 24 * time.Hour)
		wantQuiet(t, reader, startTotal, 703)

		s.SessionStarted(ctx, 703, 2, "one_caller")
		wantSample(t, reader, startTotal, 703, 1)
		wantSample(t, reader, startTotal, 703, 2)
	})
}

// A change inside the tail needs no repeated sample, since the previous value
// was just sent, and the tail runs again from the new change.
func TestSessionCounters_ChangeInsideTailRestartsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, reader := newSessionCounterHarness(t)
		ctx := context.Background()
		s.SessionStopped(ctx, 704, "one_caller")
		wantSample(t, reader, stopTotal, 704, 0)
		wantSample(t, reader, stopTotal, 704, 1)

		time.Sleep(2 * time.Minute)
		s.SessionStopped(ctx, 704, "one_caller")
		wantSample(t, reader, stopTotal, 704, 2)
		time.Sleep(defaultCounterTail - time.Nanosecond)
		wantSample(t, reader, stopTotal, 704, 2)
		time.Sleep(time.Nanosecond)
		wantQuiet(t, reader, stopTotal, 704)
	})
}

// The new value goes out at least once even when no export ran inside the
// tail, or the step would never reach Prometheus.
func TestSessionCounters_NewValueSentOnceAfterALateExport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, reader := newSessionCounterHarness(t)
		s.SessionStarted(context.Background(), 706, 2, "one_caller")
		wantSample(t, reader, startTotal, 706, 0)
		time.Sleep(time.Hour)
		wantSample(t, reader, startTotal, 706, 1)
		wantQuiet(t, reader, startTotal, 706)
	})
}

func TestSessionCounters_TailIsConfigurable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, reader := newSessionCounterHarness(t)
		s.SetCounterTail(time.Minute)
		s.SessionStarted(context.Background(), 705, 2, "one_caller")
		wantSample(t, reader, startTotal, 705, 0)
		time.Sleep(time.Minute - time.Nanosecond)
		wantSample(t, reader, startTotal, 705, 1)
		time.Sleep(time.Nanosecond)
		wantQuiet(t, reader, startTotal, 705)
	})
}
