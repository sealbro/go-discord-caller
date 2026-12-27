package telemetry

import (
	"context"
	"sync"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// defaultCounterTail is how long a quiet counter keeps sending a guild's value
// after it changes, unless METRICS_COUNTER_TAIL says otherwise.
const defaultCounterTail = 5 * time.Minute

// quietCounter is a per-guild counter that sends a guild's series only around a
// change, so a guild that is not raiding costs no active series. A change sends
// the previous value once, when the series was quiet, because Prometheus'
// increase() counts a step only between two samples. The new value is then sent
// until tail has passed since the last change. It must back an observable
// counter: the SDK sends only what the latest callback observed.
type quietCounter struct {
	instrument metric.Int64ObservableCounter

	mu     sync.Mutex
	tail   time.Duration
	guilds map[snowflake.ID]*quietCount
}

type quietCount struct {
	value     int64
	previous  int64
	changedAt time.Time
	sendPrev  bool
	sendNew   bool
}

func newQuietCounter(instrument metric.Int64ObservableCounter, tail time.Duration) *quietCounter {
	return &quietCounter{instrument: instrument, tail: tail, guilds: map[snowflake.ID]*quietCount{}}
}

func (q *quietCounter) setTail(tail time.Duration) {
	q.mu.Lock()
	q.tail = tail
	q.mu.Unlock()
}

func (q *quietCounter) add(guildID snowflake.ID, n int64) {
	now := time.Now()
	q.mu.Lock()
	defer q.mu.Unlock()
	c, ok := q.guilds[guildID]
	if !ok {
		c = &quietCount{}
		q.guilds[guildID] = c
	}
	if !q.sending(c, now) {
		c.previous = c.value
		c.sendPrev = true
	}
	c.value += n
	c.changedAt = now
	c.sendNew = true
}

func (q *quietCounter) sending(c *quietCount, now time.Time) bool {
	return c.sendPrev || c.sendNew || now.Sub(c.changedAt) < q.tail
}

func (q *quietCounter) observe(_ context.Context, o metric.Observer) error {
	now := time.Now()
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, c := range q.guilds {
		var v int64
		switch {
		case c.sendPrev:
			v, c.sendPrev = c.previous, false
		case c.sendNew || now.Sub(c.changedAt) < q.tail:
			v, c.sendNew = c.value, false
		default:
			continue
		}
		o.ObserveInt64(q.instrument, v, metric.WithAttributes(attribute.String("guild_id", id.String())))
	}
	return nil
}
