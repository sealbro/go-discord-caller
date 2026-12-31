package telemetry

import (
	"context"
	"slices"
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

func newQuietHarness(t *testing.T) (*Metrics, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	m, err := NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("quiet_test"))
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}
	return m, reader
}

func newSessionCounterHarness(t *testing.T) (*SessionMetrics, *sdkmetric.ManualReader) {
	t.Helper()
	m, reader := newQuietHarness(t)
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
	return guildValues(t, &rm, name)
}

func guildValues(t *testing.T, rm *metricdata.ResourceMetrics, name string) map[snowflake.ID]int64 {
	t.Helper()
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
// before the change goes out ahead of the new one: a series born holding 1
// hid a guild's first raid (2026-11-08). The new value then stays for the tail
// and stops at its end.
func TestSessionCounters_PreviousValueThenNewForTheTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, reader := newSessionCounterHarness(t)
		s.SessionStarted(context.Background(), 702, 2, "one_caller")

		wantSample(t, reader, startTotal, 702, 0)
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
		wantSample(t, reader, startTotal, 703, 0)
		wantSample(t, reader, startTotal, 703, 1)
		time.Sleep(3 * 24 * time.Hour)
		wantQuiet(t, reader, startTotal, 703)

		s.SessionStarted(ctx, 703, 2, "one_caller")
		wantSample(t, reader, startTotal, 703, 1)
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
		wantSample(t, reader, startTotal, 706, 0)
		time.Sleep(time.Hour)
		wantSample(t, reader, startTotal, 706, 1)
		wantQuiet(t, reader, startTotal, 706)
	})
}

func TestSessionCounters_TailIsConfigurable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, reader := newQuietHarness(t)
		s := &m.Session
		m.SetCounterTail(time.Minute)
		s.SessionStarted(context.Background(), 705, 2, "one_caller")
		wantSample(t, reader, startTotal, 705, 0)
		wantSample(t, reader, startTotal, 705, 0)
		time.Sleep(time.Minute - time.Nanosecond)
		wantSample(t, reader, startTotal, 705, 1)
		time.Sleep(time.Nanosecond)
		wantQuiet(t, reader, startTotal, 705)
	})
}

// gaugeValue collects once and returns name's value for the series whose
// guild_id is guild, and false when that series sent nothing.
func gaugeValue(t *testing.T, reader *sdkmetric.ManualReader, name, guild string) (int64, bool) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			if md.Name != name {
				continue
			}
			g, ok := md.Data.(metricdata.Gauge[int64])
			if !ok {
				t.Fatalf("%s: data type %T, want Gauge[int64]", name, md.Data)
			}
			for _, dp := range g.DataPoints {
				if v, _ := dp.Attributes.Value("guild_id"); v.AsString() == guild {
					return dp.Value, true
				}
			}
		}
	}
	return 0, false
}

// A raid gauge is sent for as long as the raid runs, and its zero only for the
// tail: a series that stopped at 1 would read as a running raid for the 5
// minutes Prometheus looks back, so the zero has to go out before it stops.
func TestRaidGauges_SentWhileRunningThenZeroForTheTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, reader := newSessionCounterHarness(t)
		ctx := context.Background()
		for _, name := range []string{"gdc.session.mode", "gdc.session.speakers"} {
			if v, ok := gaugeValue(t, reader, name, "707"); ok {
				t.Fatalf("%s = %d before any raid, want no series", name, v)
			}
		}

		s.SessionStarted(ctx, 707, 4, "one_caller")
		time.Sleep(6 * time.Hour)
		for name, want := range map[string]int64{"gdc.session.mode": 1, "gdc.session.speakers": 4} {
			if v, ok := gaugeValue(t, reader, name, "707"); !ok || v != want {
				t.Fatalf("%s six hours into the raid = %d (sent %v), want %d", name, v, ok, want)
			}
		}

		s.SessionStopped(ctx, 707, "one_caller")
		for _, name := range []string{"gdc.session.mode", "gdc.session.speakers"} {
			if v, ok := gaugeValue(t, reader, name, "707"); !ok || v != 0 {
				t.Fatalf("%s right after the raid = %d (sent %v), want 0", name, v, ok)
			}
		}
		time.Sleep(defaultCounterTail - time.Nanosecond)
		for _, name := range []string{"gdc.session.mode", "gdc.session.speakers"} {
			if v, ok := gaugeValue(t, reader, name, "707"); !ok || v != 0 {
				t.Fatalf("%s at the end of the tail = %d (sent %v), want 0", name, v, ok)
			}
		}
		time.Sleep(time.Nanosecond)
		for _, name := range []string{"gdc.session.mode", "gdc.session.speakers"} {
			if v, ok := gaugeValue(t, reader, name, "707"); ok {
				t.Fatalf("%s after the tail = %d, want no series", name, v)
			}
		}
	})
}

// sumValues collects once and returns every point of the named counter.
func sumValues(t *testing.T, reader *sdkmetric.ManualReader, name string) []int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	var out []int64
	for _, sm := range rm.ScopeMetrics {
		for _, md := range sm.Metrics {
			if sum, ok := md.Data.(metricdata.Sum[int64]); ok && md.Name == name {
				for _, dp := range sum.DataPoints {
					out = append(out, dp.Value)
				}
			}
		}
	}
	return out
}

// Every per-guild and per-bot counter follows the quiet rules, whichever path
// records it, the hot-path recorders included.
func TestQuietCounters_EveryConvertedCounter(t *testing.T) {
	for _, tc := range []struct {
		label, name string
		record      func(m *Metrics)
	}{
		{"speaker drop", "gdc.fanout.frames.dropped.total", func(m *Metrics) { m.Session.SpeakerFrameDropper(708, DropPathDirect, 709)() }},
		{"route transition", "gdc.session.route_transitions.total", func(m *Metrics) { m.Session.RouteTransition(context.Background(), 708, "copy", "mix") }},
		{"priority check", "gdc.session.priority_check.total", func(m *Metrics) {
			m.Session.CapturePriorityChecked(context.Background(), 708, RolePriorityYes, true)
		}},
		{"command start", "gdc.command.started.total", func(m *Metrics) { m.Bot.RecordCommandStart(context.Background(), "start", "708") }},
		{"reconnect attempt", "gdc.pool.reconnect.attempts.total", func(m *Metrics) { m.Pool.ReconnectAttempt(context.Background(), 709) }},
		{"reconnect failure", "gdc.pool.reconnect.failures.total", func(m *Metrics) { m.Pool.ReconnectFailed(context.Background(), 709) }},
		{"encoded bytes", "gdc.mixer.encoded.bytes.total", func(m *Metrics) { m.Opus.For("708").RecordEncodedBytes(1) }},
		{"frame lost", "gdc.opus.source.frames.lost.total", func(m *Metrics) { m.Opus.For("708").RecordSourceFramesLost() }},
		{"frame lost with region", "gdc.opus.source.frames.lost.total", func(m *Metrics) { m.Opus.For("708").WithRegion("weu").RecordSourceFramesLost() }},
		{"frame missing", "gdc.opus.receive.frames.missing.total", func(m *Metrics) { m.Opus.For("708").RecordReceiveFramesMissing(1) }},
		{"frame missing with region", "gdc.opus.receive.frames.missing.total", func(m *Metrics) { m.Opus.For("708").WithRegion("weu").RecordReceiveFramesMissing(1) }},
		{"frame recovered", "gdc.opus.receive.frames.recovered.total", func(m *Metrics) { m.Opus.For("708").RecordReceiveFrameRecovered(true) }},
		{"frame recovered with region", "gdc.opus.receive.frames.recovered.total", func(m *Metrics) { m.Opus.For("708").WithRegion("weu").RecordReceiveFrameRecovered(false) }},
	} {
		name, record := tc.name, tc.record
		t.Run(tc.label, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, reader := newQuietHarness(t)
				if got := sumValues(t, reader, name); len(got) != 0 {
					t.Fatalf("before any change: %v, want no series", got)
				}
				record(m)
				for _, want := range []int64{0, 0, 1} {
					if got := sumValues(t, reader, name); !slices.Equal(got, []int64{want}) {
						t.Fatalf("after one change: %v, want [%d]", got, want)
					}
				}
				time.Sleep(defaultCounterTail)
				if got := sumValues(t, reader, name); len(got) != 0 {
					t.Fatalf("after the tail: %v, want no series", got)
				}
			})
		})
	}
}

// The previous value is the sample increase() needs before the step, so it goes
// out in two exports: losing either one must still leave a sample of it ahead
// of the new value.
func TestQuietCounters_PreviousValueSurvivesOneLostExport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, reader := newSessionCounterHarness(t)
		s.SessionStarted(context.Background(), 710, 2, "one_caller")

		exported(t, reader, startTotal) // lost on the way to Prometheus
		wantSample(t, reader, startTotal, 710, 0)
		wantSample(t, reader, startTotal, 710, 1)
	})
}

// lastExport keeps the values of the most recent export a periodic reader sent.
type lastExport struct {
	t      *testing.T
	name   string
	values map[snowflake.ID]int64
}

func (e *lastExport) Export(_ context.Context, rm *metricdata.ResourceMetrics) error {
	e.values = guildValues(e.t, rm, e.name)
	return nil
}
func (*lastExport) Temporality(sdkmetric.InstrumentKind) metricdata.Temporality {
	return metricdata.CumulativeTemporality
}
func (*lastExport) Aggregation(k sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(k)
}
func (*lastExport) ForceFlush(context.Context) error { return nil }
func (*lastExport) Shutdown(context.Context) error   { return nil }

// A deploy right after a change must not leave the previous value as the last
// sample Prometheus ever gets, or that change is never counted.
func TestQuietCounters_ShutdownSendsTheNewValueLast(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		last := &lastExport{t: t, name: startTotal}
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewPeriodicReader(last, sdkmetric.WithInterval(time.Hour))))
		m, err := NewMetrics(mp.Meter("shutdown_test"))
		if err != nil {
			t.Fatalf("NewMetrics: %v", err)
		}
		m.Session.SessionStarted(context.Background(), 711, 2, "one_caller")

		shutdownAll(shutdownTimeout, flushQuietSeries(mp), mp.Shutdown)

		if got, ok := last.values[711]; !ok || got != 1 {
			t.Fatalf("last export before shutdown: guild 711 = %d (sent %v), want 1", got, ok)
		}
	})
}
