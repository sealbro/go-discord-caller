package telemetry

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// DaveMetrics reports the outcome of every DAVE frame decryption and
// encryption.
//
// disgo logs a decrypt failure per packet with no SSRC or user ID attached, so
// the logs cannot distinguish one permanently undecryptable sender from every
// sender losing a fraction of frames — the two have unrelated causes. That
// distinction is the entire point of this instrument, and it is carried by the
// sender gauge: identities stay inside the process, and only the count of
// senders in each health bucket is exported. Three series per bot, whatever a
// channel's lifetime supply of distinct speakers.
type DaveMetrics struct {
	meter        metric.Meter // retained for RegisterObservers
	decryptTotal metric.Int64ObservableCounter
	senders      metric.Int64ObservableGauge
	encryptTotal metric.Int64ObservableCounter
	aloneFrames  *quietInstrument

	decryptDuration metric.Float64Histogram
	durationAttrs   sync.Map // bot user ID -> []metric.RecordOption
}

func (d *DaveMetrics) init(meter metric.Meter, tail *quietTail) (err error) {
	d.meter = meter
	if d.decryptDuration, err = meter.Float64Histogram("gdc.dave.decrypt.duration",
		metric.WithDescription("Time one DAVE frame decryption took. Frames from every speaker are decrypted in turn on one receive goroutine, so a slow decrypt delays them all. Labels: bot_user_id."),
		metric.WithUnit("ms"),
		// Almost every decrypt takes under 0.1 ms; the upper bounds only need to
		// show how far into the 20 ms frame budget the rare slow one reached.
		metric.WithExplicitBucketBoundaries(0.1, 0.5, 2, 10),
	); err != nil {
		return
	}
	if d.decryptTotal, err = meter.Int64ObservableCounter("gdc.dave.decrypt.total",
		metric.WithDescription("DAVE frame decryption outcomes, summed over senders. Labels: bot_user_id, outcome (success|passthrough|dropped|failure), reason (failure detail, else none)."),
	); err != nil {
		return
	}
	if d.senders, err = meter.Int64ObservableGauge("gdc.dave.decrypt.senders",
		metric.WithDescription("Distinct senders seen since the last collection, by decrypt health. Labels: bot_user_id, health (clean|partial|failing)."),
	); err != nil {
		return
	}
	if d.encryptTotal, err = meter.Int64ObservableCounter("gdc.dave.encrypt.total",
		metric.WithDescription("DAVE outbound frame encryption outcomes. Labels: bot_user_id, outcome (success|failure|unsent_alone), reason (failure detail, else none)."),
	); err != nil {
		return
	}
	if d.aloneFrames, err = newQuietCounter(meter, tail, "gdc.dave.unsent_alone.total",
		"Outbound frames dropped because the bot was alone in its voice channel, per guild. Sent only around a change, see METRICS_COUNTER_TAIL. Labels: guild_id, bot_user_id."); err != nil {
		return
	}
	return nil
}

// AloneFrameCounter counts one bot's frames dropped while it was alone in a
// voice channel of one guild.
type AloneFrameCounter struct{ series *quietSeries }

// Add counts one frame. Safe on the hot path.
func (c *AloneFrameCounter) Add() { c.series.add(1) }

// AloneFrames returns the counter for botUserID in guildID. Resolve it once per
// voice connection and keep it.
func (d *DaveMetrics) AloneFrames(botUserID, guildID string) *AloneFrameCounter {
	return &AloneFrameCounter{series: d.aloneFrames.of(
		attribute.String("guild_id", guildID),
		attribute.String("bot_user_id", botUserID),
	)}
}

// RecordDecryptDuration records one decryption. It runs for every inbound
// frame, so the attribute set is built once per bot.
func (d *DaveMetrics) RecordDecryptDuration(botUserID string, took time.Duration) {
	opt, ok := d.durationAttrs.Load(botUserID)
	if !ok {
		opt, _ = d.durationAttrs.LoadOrStore(botUserID,
			[]metric.RecordOption{metric.WithAttributes(attribute.String("bot_user_id", botUserID))})
	}
	d.decryptDuration.Record(context.Background(), float64(took.Microseconds())/1000, opt.([]metric.RecordOption)...)
}

// RegisterObservers registers cb as the observable callback for every DAVE
// instrument.
func (d *DaveMetrics) RegisterObservers(cb metric.Callback) error {
	_, err := d.meter.RegisterCallback(cb, d.decryptTotal, d.senders, d.encryptTotal)
	return err
}

// ObserveDecrypt emits one decrypt counter sample. Call inside the callback
// registered with RegisterObservers.
func (d *DaveMetrics) ObserveDecrypt(o metric.Observer, botUserID, outcome, reason string, count int64) {
	o.ObserveInt64(d.decryptTotal, count,
		metric.WithAttributes(
			attribute.String("bot_user_id", botUserID),
			attribute.String("outcome", outcome),
			attribute.String("reason", reason),
		),
	)
}

// ObserveSenders emits the number of distinct senders in one health bucket.
// Call inside the callback registered with RegisterObservers.
func (d *DaveMetrics) ObserveSenders(o metric.Observer, botUserID, health string, senders int64) {
	o.ObserveInt64(d.senders, senders,
		metric.WithAttributes(
			attribute.String("bot_user_id", botUserID),
			attribute.String("health", health),
		),
	)
}

// ObserveEncrypt emits one encrypt counter sample. Call inside the callback
// registered with RegisterObservers.
func (d *DaveMetrics) ObserveEncrypt(o metric.Observer, botUserID, outcome, reason string, count int64) {
	o.ObserveInt64(d.encryptTotal, count,
		metric.WithAttributes(
			attribute.String("bot_user_id", botUserID),
			attribute.String("outcome", outcome),
			attribute.String("reason", reason),
		),
	)
}
