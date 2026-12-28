package telemetry

import (
	"time"

	"go.opentelemetry.io/otel/metric"
)

// Metrics groups all application instruments by domain.
// Create with NewMetrics; inject via constructor instead of accessing globals.
type Metrics struct {
	tail *quietTail

	Session SessionMetrics
	Pool    PoolMetrics
	Bot     BotMetrics
	Opus    OpusMetrics
	Dave    DaveMetrics
	Voice   VoiceRegionMetrics
}

// NewMetrics initialises all instruments from the provided meter.
// Returns an error instead of panicking so startup failures are handled gracefully.
func NewMetrics(meter metric.Meter) (*Metrics, error) {
	m := &Metrics{tail: newQuietTail(defaultCounterTail)}
	if err := m.Session.init(meter, m.tail); err != nil {
		return nil, err
	}
	if err := m.Pool.init(meter, m.tail); err != nil {
		return nil, err
	}
	if err := m.Bot.init(meter, m.tail); err != nil {
		return nil, err
	}
	if err := m.Opus.init(meter, m.tail); err != nil {
		return nil, err
	}
	if err := m.Dave.init(meter, m.tail); err != nil {
		return nil, err
	}
	if err := m.Voice.init(meter); err != nil {
		return nil, err
	}
	return m, nil
}

// SetCounterTail sets how long a quiet series (the per-guild and per-bot
// counters and the raid gauges) keeps being sent after its value changes.
func (m *Metrics) SetCounterTail(tail time.Duration) { m.tail.d.Store(int64(tail)) }
