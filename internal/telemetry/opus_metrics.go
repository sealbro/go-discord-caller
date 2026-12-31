package telemetry

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// OpusMetrics tracks per-frame timing for the voice pipeline and mixer.
type OpusMetrics struct {
	receiveDuration  metric.Float64Histogram
	provideDuration  metric.Float64Histogram
	tickDuration     metric.Float64Histogram
	tickLateness     metric.Float64Histogram
	pipelineLatency  metric.Float64Histogram
	copyQueueDepth   metric.Int64Histogram
	receiveInterval  metric.Float64Histogram
	sourceDepth      metric.Int64Histogram
	sourceFramesLost *quietInstrument
	framesMissing    *quietInstrument
	framesRecovered  *quietInstrument
	encodedBytes     *quietInstrument
}

func (o *OpusMetrics) init(meter metric.Meter, tail *quietTail) (err error) {
	if o.receiveDuration, err = meter.Float64Histogram("gdc.opus.receive.duration",
		metric.WithDescription("ReceiveOpusFrame execution duration (excluding time blocked waiting for channel)"),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(0.5, 1, 2, 5, 12, 20),
	); err != nil {
		return
	}
	if o.provideDuration, err = meter.Float64Histogram("gdc.opus.provide.duration",
		metric.WithDescription("ProvideOpusFrame execution duration (excluding time blocked waiting for a frame)"),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(0.5, 1, 2, 5, 12, 20),
	); err != nil {
		return
	}
	if o.tickDuration, err = meter.Float64Histogram("gdc.mixer.tick.duration",
		metric.WithDescription("Mixer tick processing time"),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(0.5, 1, 2, 5, 10, 20),
	); err != nil {
		return
	}
	// A tick fires on time to within a millisecond or two; the upper buckets
	// exist for scheduler or GC stalls, which are what push a queued frame past
	// the 60 ms cap in gdc.mixer.pipeline.latency.
	if o.tickLateness, err = meter.Float64Histogram("gdc.mixer.tick.lateness",
		metric.WithDescription("How far past its 20 ms boundary a mixer tick fired"),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(0.5, 1, 2, 5, 10, 20, 40, 80),
	); err != nil {
		return
	}
	// Copy mode bypasses the mixer, so the pipeline-latency histogram never sees
	// it; a copied frame's wait is the frames queued ahead of it in the
	// speaker's output channel, which disgo drains one per 20 ms.
	if o.copyQueueDepth, err = meter.Int64Histogram("gdc.opus.copy.queue_depth",
		metric.WithDescription("Frames already queued ahead of a copy-mode frame in a speaker's output channel; each is ~20 ms of wait"),
		metric.WithUnit("{frame}"),
		metric.WithExplicitBucketBoundaries(0, 1, 2, 3),
	); err != nil {
		return
	}
	// Clustered around 20 ms, the cadence a sender produces frames at: a clump
	// lands in the lowest buckets, a frame held back lands at 40 ms and above.
	if o.receiveInterval, err = meter.Float64Histogram("gdc.opus.receive.interval",
		metric.WithDescription("Time between two consecutive frames from the same user as they reach the receiver; 20 ms when delivery is even"),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(2, 5, 10, 15, 18, 22, 25, 30, 40, 60),
	); err != nil {
		return
	}
	if o.sourceDepth, err = meter.Int64Histogram("gdc.opus.source.depth",
		metric.WithDescription("Frames already waiting in a user's mixer input when a new frame is fed; the input grows from 3 to 6 frames under sustained jitter, so evictions are counted by gdc.opus.source.frames.lost.total"),
		metric.WithUnit("{frame}"),
		metric.WithExplicitBucketBoundaries(0, 1, 2, 3, 4, 5),
	); err != nil {
		return
	}
	if o.sourceFramesLost, err = newQuietCounter(meter, tail, "gdc.opus.source.frames.lost.total",
		"Received frames that evicted an older frame from at least one mixer input; counted once per frame however many destinations it fans out to. Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	if o.framesMissing, err = newQuietCounter(meter, tail, "gdc.opus.receive.frames.missing.total",
		"Frames missing from a user's stream when it reached the receiver, by RTP sequence number: lost on the network or dropped as undecryptable. Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	if o.framesRecovered, err = newQuietCounter(meter, tail, "gdc.opus.receive.frames.recovered.total",
		"Missing frames the receiver filled before they reached a mixer. Labels: method (fec: rebuilt from the next packet's FEC data, plc: concealed). Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	if o.encodedBytes, err = newQuietCounter(meter, tail, "gdc.mixer.encoded.bytes.total",
		"Bytes of Opus a mixer encoded; rate × 8 is the bitrate mixes actually go out at. Sent only around a change, see METRICS_COUNTER_TAIL.",
	); err != nil {
		return
	}
	// Boundaries are clustered between 15 and 60 ms because that is where the
	// distribution actually lives: the floor is ~20 ms (a frame waits for the
	// next mixer tick) and the ceiling is 60 ms (audioSourceCap = 3 frames) for
	// all but jittery inputs, which grow to at most 120 ms.
	// The previous 10/30/50/70/100/200/500 layout put two thirds of all
	// observations inside the single 10-30 ms bucket, so every quantile below
	// p95 was linear interpolation across the whole interesting range, while
	// the 100/200/500 buckets held under 0.01 % between them.
	if o.pipelineLatency, err = meter.Float64Histogram("gdc.mixer.pipeline.latency",
		metric.WithDescription("Latency from Discord receive to the mixer tick that consumes the frame"),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(10, 15, 20, 25, 30, 35, 40, 50, 60, 80, 120),
	); err != nil {
		return
	}
	return nil
}

var (
	recoveredByFEC = attribute.String("method", "fec")
	recoveredByPLC = attribute.String("method", "plc")
)

// OpusRecorder is a pre-baked recorder for a specific guild_id.
// Obtain one via OpusMetrics.For and reuse it for the lifetime of a session.
// All record calls are zero-alloc on the hot path.
type OpusRecorder struct {
	m *OpusMetrics
	// Passing one option to a variadic Record or Add builds a slice for it on
	// every call, so both are built once here.
	record []metric.RecordOption
	// Receive jitter and frame loss depend on the network path to the voice
	// server, so a receiver's recorder labels them with its region as well.
	// Empty until WithRegion; they then fall back to record and add.
	networkRecord []metric.RecordOption
	guildID       string
	encoded       *quietSeries
	lost          *quietSeries
	missing       *quietSeries
	recoveredFEC  *quietSeries
	recoveredPLC  *quietSeries
	drop          func() // optional drop counter; set via WithDrop
}

// For returns an OpusRecorder with guild_id pre-baked into every measurement.
func (o *OpusMetrics) For(guildID string) OpusRecorder {
	attr := metric.WithAttributes(attribute.String("guild_id", guildID))
	guild := attribute.String("guild_id", guildID)
	return OpusRecorder{
		m:         o,
		record:    []metric.RecordOption{attr},
		guildID:   guildID,
		encoded:   o.encodedBytes.of(guild),
		lost:      o.sourceFramesLost.of(guild),
		missing:   o.framesMissing.of(guild),
		recoveredFEC: o.framesRecovered.of(guild, recoveredByFEC),
		recoveredPLC: o.framesRecovered.of(guild, recoveredByPLC),
	}
}

// WithRegion returns a copy of the recorder whose receive jitter and frame
// loss also carry region, the voice region of the receiving bot's connection.
func (r OpusRecorder) WithRegion(region string) OpusRecorder {
	attr := metric.WithAttributes(
		attribute.String("guild_id", r.guildID),
		attribute.String("region", region),
	)
	r.networkRecord = []metric.RecordOption{attr}
	network := []attribute.KeyValue{
		attribute.String("guild_id", r.guildID),
		attribute.String("region", region),
	}
	r.lost = r.m.sourceFramesLost.of(network...)
	r.missing = r.m.framesMissing.of(network...)
	r.recoveredFEC = r.m.framesRecovered.of(append(network, recoveredByFEC)...)
	r.recoveredPLC = r.m.framesRecovered.of(append(network, recoveredByPLC)...)
	return r
}

// WithDrop returns a copy of the recorder with fn registered as the drop callback.
// fn is called once per frame dropped on the hot path; pass nil to clear.
func (r OpusRecorder) WithDrop(fn func()) OpusRecorder {
	r.drop = fn
	return r
}

// RecordDrop invokes the registered drop callback (if any).
func (r OpusRecorder) RecordDrop() {
	if r.drop != nil {
		r.drop()
	}
}

// RecordReceive records the execution duration of one ReceiveOpusFrame call.
func (r OpusRecorder) RecordReceive(ms float64) {
	if r.m == nil {
		return
	}
	r.m.receiveDuration.Record(context.Background(), ms, r.record...)
}

// RecordProvide records the execution duration of one ProvideOpusFrame drain+return path.
func (r OpusRecorder) RecordProvide(ms float64) {
	if r.m == nil {
		return
	}
	r.m.provideDuration.Record(context.Background(), ms, r.record...)
}

// RecordTick records a mixer tick duration in milliseconds.
func (r OpusRecorder) RecordTick(ms float64) {
	if r.m == nil {
		return
	}
	r.m.tickDuration.Record(context.Background(), ms, r.record...)
}

// RecordTickLateness records how late a mixer tick fired, in milliseconds.
func (r OpusRecorder) RecordTickLateness(ms float64) {
	if r.m == nil {
		return
	}
	r.m.tickLateness.Record(context.Background(), ms, r.record...)
}

// RecordCopyQueue records how many frames were queued ahead of a copy-mode
// frame when it entered a speaker's output channel.
func (r OpusRecorder) RecordCopyQueue(ahead int) {
	if r.m == nil {
		return
	}
	r.m.copyQueueDepth.Record(context.Background(), int64(ahead), r.record...)
}

// RecordReceiveInterval records the time between two consecutive frames from
// one user, in milliseconds.
func (r OpusRecorder) RecordReceiveInterval(ms float64) {
	if r.m == nil {
		return
	}
	opts := r.record
	if r.networkRecord != nil {
		opts = r.networkRecord
	}
	r.m.receiveInterval.Record(context.Background(), ms, opts...)
}

// RecordSourceDepth records how many frames were already buffered in a mixer
// input when a frame was fed into it.
func (r OpusRecorder) RecordSourceDepth(ahead int) {
	if r.m == nil {
		return
	}
	r.m.sourceDepth.Record(context.Background(), int64(ahead), r.record...)
}

// RecordPipelineLatency records end-to-end pipeline latency in milliseconds.
func (r OpusRecorder) RecordPipelineLatency(ms float64) {
	if r.m == nil {
		return
	}
	r.m.pipelineLatency.Record(context.Background(), ms, r.record...)
}

// RecordEncodedBytes counts n bytes of Opus encoded by a mixer.
func (r OpusRecorder) RecordEncodedBytes(n int) {
	if r.m == nil {
		return
	}
	r.encoded.add(int64(n))
}

// RecordSourceFramesLost counts one received frame that evicted an older frame
// from at least one mixer input it was fed into.
func (r OpusRecorder) RecordSourceFramesLost() {
	if r.m == nil {
		return
	}
	r.lost.add(1)
}

// RecordReceiveFramesMissing counts n frames missing from a user's stream
// before it reached the receiver.
func (r OpusRecorder) RecordReceiveFramesMissing(n int) {
	if r.m == nil {
		return
	}
	r.missing.add(int64(n))
}

// RecordReceiveFrameRecovered counts one missing frame the receiver filled:
// rebuilt from the next packet's FEC data when fromFEC, else concealed.
func (r OpusRecorder) RecordReceiveFrameRecovered(fromFEC bool) {
	if r.m == nil {
		return
	}
	if fromFEC {
		r.recoveredFEC.add(1)
		return
	}
	r.recoveredPLC.add(1)
}
