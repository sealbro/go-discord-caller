package telemetry

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// previousSends is how many exports carry a quiet counter's previous value
// before its new one, so a single lost export cannot hide the step.
const previousSends = 2

// defaultCounterTail is how long a quiet series keeps being sent after its
// value changes, unless METRICS_COUNTER_TAIL says otherwise.
const defaultCounterTail = 5 * time.Minute

// quietTail is the tail shared by every quiet instrument of one Metrics.
type quietTail struct{ d atomic.Int64 }

func newQuietTail(d time.Duration) *quietTail {
	t := &quietTail{}
	t.d.Store(int64(d))
	return t
}

func (t *quietTail) get() time.Duration { return time.Duration(t.d.Load()) }

// quietInstrument sends a series only around a change of its value, so a guild
// or bot that is idle costs no active series. Values live in quietSeries and
// are read once per collection, which is where a change is noticed.
//
// A counter that changes after being quiet first sends its previous value in
// previousSends exports, because Prometheus' increase() counts a step only between two samples. The
// new value follows and is sent until the tail has passed since the change.
// A gauge is sent while it is not zero, and its zero only for the tail.
//
// It backs an observable instrument: the SDK sends only what the latest
// callback observed, so a series left out of a collection is not sent at all.
type quietInstrument struct {
	instrument metric.Int64Observable
	gauge      bool
	tail       *quietTail

	mu     sync.Mutex
	series map[attribute.Distinct]*quietSeries
}

// quietSeries is one label set of a quiet instrument. add and set are safe on
// the hot path: an atomic operation, no lock and no allocation.
type quietSeries struct {
	attrs attribute.Set
	opt   metric.ObserveOption
	value atomic.Int64

	// guarded by quietInstrument.mu
	last      int64
	prev      int64
	prevLeft  int
	changedAt time.Time
	sendNew   bool
}

func (s *quietSeries) add(n int64) { s.value.Add(n) }
func (s *quietSeries) set(v int64) { s.value.Store(v) }

func newQuietCounter(meter metric.Meter, tail *quietTail, name, description string) (*quietInstrument, error) {
	inst, err := meter.Int64ObservableCounter(name, metric.WithDescription(description))
	if err != nil {
		return nil, err
	}
	return registerQuiet(meter, inst, tail, false)
}

func newQuietGauge(meter metric.Meter, tail *quietTail, name, description string) (*quietInstrument, error) {
	inst, err := meter.Int64ObservableGauge(name, metric.WithDescription(description))
	if err != nil {
		return nil, err
	}
	return registerQuiet(meter, inst, tail, true)
}

func registerQuiet(meter metric.Meter, inst metric.Int64Observable, tail *quietTail, gauge bool) (*quietInstrument, error) {
	q := &quietInstrument{instrument: inst, gauge: gauge, tail: tail, series: map[attribute.Distinct]*quietSeries{}}
	if _, err := meter.RegisterCallback(q.collect, inst); err != nil {
		return nil, err
	}
	return q, nil
}

// of returns the series for attrs, creating it on first use. Resolve it once,
// off the hot path, and keep the result.
func (q *quietInstrument) of(attrs ...attribute.KeyValue) *quietSeries {
	set := attribute.NewSet(attrs...)
	q.mu.Lock()
	defer q.mu.Unlock()
	s, ok := q.series[set.Equivalent()]
	if !ok {
		s = &quietSeries{attrs: set, opt: metric.WithAttributeSet(set)}
		q.series[set.Equivalent()] = s
	}
	return s
}

func (q *quietInstrument) collect(_ context.Context, o metric.Observer) error {
	now := time.Now()
	tail := q.tail.get()
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, s := range q.series {
		if v, send := q.next(s, s.value.Load(), now, tail); send {
			o.ObserveInt64(q.instrument, v, s.opt)
		}
	}
	return nil
}

func (q *quietInstrument) next(s *quietSeries, v int64, now time.Time, tail time.Duration) (int64, bool) {
	if q.gauge {
		return nextGauge(s, v, now, tail)
	}
	return nextCounter(s, v, now, tail)
}

func withinTail(s *quietSeries, now time.Time, tail time.Duration) bool {
	return !s.changedAt.IsZero() && now.Sub(s.changedAt) < tail
}

func nextCounter(s *quietSeries, v int64, now time.Time, tail time.Duration) (int64, bool) {
	if v != s.last {
		if s.prevLeft == 0 && !s.sendNew && !withinTail(s, now, tail) {
			s.prev, s.prevLeft = s.last, previousSends
		}
		s.last, s.changedAt, s.sendNew = v, now, true
	}
	if s.prevLeft > 0 {
		s.prevLeft--
		return s.prev, true
	}
	if s.sendNew {
		s.sendNew = false
		return v, true
	}
	return v, withinTail(s, now, tail)
}

func nextGauge(s *quietSeries, v int64, now time.Time, tail time.Duration) (int64, bool) {
	if v != s.last {
		s.last, s.changedAt = v, now
		return v, true
	}
	return v, v != 0 || withinTail(s, now, tail)
}
