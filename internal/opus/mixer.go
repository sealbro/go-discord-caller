package opus

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	hraban "github.com/hraban/opus"

	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// MixerSampleRate, MixerChannels, MixerPCMBuf are exported so callers that
// produce PCM for mixer inputs (e.g. decode-once fanout goroutines) can allocate
// correctly-sized buffers without duplicating these constants.
const (
	MixerSampleRate = mixerSampleRate
	MixerChannels   = mixerChannels
	MixerPCMBuf     = mixerPCMBuf
)

const (
	mixerSampleRate = 48000
	mixerChannels   = 2
	mixerFrameSize  = 960 // samples per channel for 20 ms at 48 kHz
	mixerPCMBuf     = mixerFrameSize * mixerChannels
	mixerFrameDur   = 20 * time.Millisecond
	// parkedTickDur is how often a paused mixer still looks at its inputs. Its
	// SourceBuffers discard at Feed while it is paused, so there is normally
	// nothing to drain and SetPaused(false) wakes it at once; the slow tick only
	// covers frames that slipped in around the pause and foreign AudioSources.
	parkedTickDur = 200 * time.Millisecond
)

// Mixer encoder bitrates, in bits per second. DefaultBitrate matches a Discord
// voice channel's default; DefaultMaxBitrate is the cap when none is configured.
// A mixer's bitrate is clamped to [MinBitrate, MaxBitrate], the range Discord
// lets a channel be set to plus Opus's own ceiling.
const (
	DefaultBitrate    = 64000
	DefaultMaxBitrate = 128000
	MinBitrate        = 8000
	MaxBitrate        = 510000
)

// ClampBitrate limits bps to [MinBitrate, MaxBitrate].
func ClampBitrate(bps int) int { return max(MinBitrate, min(MaxBitrate, bps)) }

// mixerComplexity is the Opus encoder complexity (0–10). 8 keeps audible
// quality close to Discord's source for mix-mode re-encodes (same-channel
// multi-speaker paths) at sub-millisecond CPU per tick — there is plenty of
// headroom because encode is only invoked when len(framesBuf) >= 2.
const mixerComplexity = 8

// encodedFrameCap is the pool buffer capacity for re-encoded Opus output frames:
// the largest packet Opus produces for one 20 ms frame (RFC 6716 §3.2.1), so a
// mixer at any bitrate up to MaxBitrate never falls back to allocating.
const encodedFrameCap = 1275

// encodedBuf is a fixed-size array backing encoded-frame pool entries (single allocation on miss).
type encodedBuf [encodedFrameCap]byte

// pcmBuf is a fixed-size array backing PCM pool entries (single allocation on miss).
type pcmBuf [mixerPCMBuf]int16

// pcmPool recycles PCM buffers ([]int16 of length MixerPCMBuf = 1920) used by
// fanout goroutines and returned by mixer tick after consumption.
var pcmPool = &sync.Pool{
	New: func() any { return new(pcmBuf) },
}

// GetPCM returns a []int16 of length MixerPCMBuf from the pool.
// The caller owns the slice until it is returned via PutPCM.
func GetPCM() []int16 { return pcmPool.Get().(*pcmBuf)[:] }

// PutPCM returns a PCM buffer to the pool for reuse.
// The caller must not access the slice after this call.
func PutPCM(s []int16) { pcmPool.Put((*pcmBuf)(s[:mixerPCMBuf])) }

var encodedFramePool = &sync.Pool{
	New: func() any { return new(encodedBuf) },
}

// getEncodedFrame returns a []byte of length n from the pool.
// Falls back to a fresh allocation when n exceeds encodedFrameCap (rare).
func getEncodedFrame(n int) []byte {
	if n > encodedFrameCap {
		return make([]byte, n)
	}
	return encodedFramePool.Get().(*encodedBuf)[:n]
}

// PutEncodedFrame returns a buffer to the appropriate pool based on its capacity.
// Buffers with cap == encodedFrameCap go to encodedFramePool (re-encoded mixer output).
// Buffers with cap == recvFrameCap go to recvFramePool (raw Opus received from Discord).
// All other capacities are silently dropped; the GC reclaims them.
// The caller must not access the slice after this call.
func PutEncodedFrame(b []byte) {
	switch cap(b) {
	case encodedFrameCap:
		encodedFramePool.Put((*encodedBuf)(b[:encodedFrameCap]))
	case recvFrameCap:
		recvFramePool.Put((*recvBuf)(b[:recvFrameCap]))
	}
}

// Frame carries one audio frame through a mixer input channel.
// PCM holds the pre-decoded samples used when multiple sources are mixed.
// Opus holds the original encoded packet used for single-source passthrough
// (when only one source is active the mixer forwards Opus directly, skipping re-encode).
// CreatedAt records when the frame was decoded in the fanout goroutine, used to
// measure end-to-end pipeline latency (decode → mixer input buffer → mix → encode).
type Frame struct {
	PCM       []int16
	Opus      []byte
	CreatedAt time.Time
}

// Mixer receives Opus frames from multiple named input channels, mixes their PCM,
// and outputs a single re-encoded Opus stream to the sink set by SetSink.
// Call Run to start the 20 ms tick loop; it blocks until ctx is cancelled.
//
// A mixer can be paused when its destination channel has no listeners (e.g. no
// non-bot users). While paused, its inputs discard what they are fed, and the
// mixer skips mixing, encoding and output and ticks only occasionally — saving
// CPU.
type Mixer struct {
	mu             sync.Mutex
	inputs         map[snowflake.ID]AudioSource
	inputsSnap     atomic.Pointer[[]AudioSource] // lock-free read for tick; rebuilt on AddInput/RemoveInput
	paused         atomic.Bool
	lastActivityAt atomic.Int64  // UnixNano of last tick that consumed at least one frame
	pausedDrops    atomic.Uint64 // diagnostic: frames discarded because the mixer was paused
	metrics        telemetry.OpusRecorder
	// wake interrupts a parked Run when the mixer is unpaused.
	wake chan struct{}

	// sink is the destination callback for produced frames. It is invoked
	// synchronously from tick and must not block (multicast to destination
	// channels with non-blocking sends). Set once before Run via SetSink;
	// reads from tick are safe via happens-before through goroutine start.
	sink func(pkt []byte)

	enc *hraban.Encoder

	// Pre-allocated scratch buffers reused on every tick.
	// Only accessed from the single Run goroutine — no synchronisation needed.
	framesBuf []Frame // active frames collected each tick
	mixed     []int32
	pcm       []int16
	encodeBuf []byte
}

// MixerOption configures a Mixer at construction.
type MixerOption func(*mixerConfig)

type mixerConfig struct {
	bitrate int
}

// WithBitrate sets the encoder bitrate in bits per second, clamped by
// ClampBitrate. Without it the mixer encodes at DefaultBitrate.
func WithBitrate(bps int) MixerOption {
	return func(c *mixerConfig) { c.bitrate = ClampBitrate(bps) }
}

// NewMixer creates a Mixer ready to accept inputs and run.
// metrics is a pre-baked recorder (guild_id already embedded); obtain one via
// OpusMetrics.For(guildID).
func NewMixer(metrics telemetry.OpusRecorder, opts ...MixerOption) (*Mixer, error) {
	cfg := mixerConfig{bitrate: DefaultBitrate}
	for _, opt := range opts {
		opt(&cfg)
	}
	// AppAudio rather than AppVoIP: the mixer's input is summed PCM from
	// multiple simultaneous speakers, not a single-voice stream. AppVoIP's
	// voice-processing (noise suppression, DTX hangover) distorts mixed
	// audio with audible artifacts ("robo voice") on same-channel multi-
	// speaker paths. AppAudio preserves the speech content of the sum.
	enc, err := hraban.NewEncoder(mixerSampleRate, mixerChannels, hraban.AppAudio)
	if err != nil {
		return nil, fmt.Errorf("mixer: new encoder: %w", err)
	}
	if err := enc.SetComplexity(mixerComplexity); err != nil {
		return nil, fmt.Errorf("mixer: set complexity: %w", err)
	}
	// DTX is intentionally left off (default). For a relay mixer it injects
	// comfort-noise packets at low-amplitude moments which the listener
	// decodes as glitchy artifacts at every speech onset.
	if err := enc.SetBitrate(cfg.bitrate); err != nil {
		return nil, fmt.Errorf("mixer: set bitrate: %w", err)
	}
	// In-band FEC embeds redundancy so the receiver can reconstruct a lost packet
	// from the next one, avoiding audible glitches without retransmission.
	if err := enc.SetInBandFEC(true); err != nil {
		return nil, fmt.Errorf("mixer: set inband fec: %w", err)
	}
	// Tune FEC aggressiveness to match typical Discord packet loss (~5%).
	if err := enc.SetPacketLossPerc(5); err != nil {
		return nil, fmt.Errorf("mixer: set packet loss perc: %w", err)
	}
	mx := &Mixer{
		inputs:    make(map[snowflake.ID]AudioSource),
		enc:       enc,
		metrics:   metrics,
		mixed:     make([]int32, mixerPCMBuf),
		pcm:       make([]int16, mixerPCMBuf),
		encodeBuf: make([]byte, 4096),
		framesBuf: make([]Frame, 0, 8),
		wake:      make(chan struct{}, 1),
	}
	mx.lastActivityAt.Store(time.Now().UnixNano())
	return mx, nil
}

// SetSink registers the destination callback invoked once per produced frame.
// Must be called before Run. The callback runs synchronously inside tick and
// must not block — fan out to destination channels with non-blocking sends.
func (m *Mixer) SetSink(sink func(pkt []byte)) {
	m.sink = sink
}

// AddInput registers an AudioSource identified by id.
func (m *Mixer) AddInput(id snowflake.ID, src AudioSource) {
	if sb, ok := src.(*SourceBuffer); ok {
		sb.bind(m)
	}
	m.mu.Lock()
	m.inputs[id] = src
	m.rebuildSnapLocked()
	m.mu.Unlock()
}

// RemoveInput unregisters the audio source identified by id.
func (m *Mixer) RemoveInput(id snowflake.ID) {
	m.mu.Lock()
	delete(m.inputs, id)
	m.rebuildSnapLocked()
	m.mu.Unlock()
}

// rebuildSnapLocked rebuilds the immutable inputs snapshot read by tick. Must
// be called with m.mu held. Allocates a fresh slice (cheap relative to the
// rarity of input changes vs. the 50 Hz tick rate).
func (m *Mixer) rebuildSnapLocked() {
	snap := make([]AudioSource, 0, len(m.inputs))
	for _, src := range m.inputs {
		snap = append(snap, src)
	}
	m.inputsSnap.Store(&snap)
}

// InputIDs returns the IDs of all currently registered inputs in unspecified order.
// Intended for tests and observability.
func (m *Mixer) InputIDs() []snowflake.ID {
	m.mu.Lock()
	ids := make([]snowflake.ID, 0, len(m.inputs))
	for id := range m.inputs {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	return ids
}

// SetPaused controls whether the mixer is paused. While paused, its
// SourceBuffers discard what they are fed, tick skips mixing, encoding and
// output, and Run slows to parkedTickDur. Use this to suspend mixers whose
// destination channel has no non-bot listeners.
//
// On paused → running transition the activity timestamp is reset to "now" so
// that DrainWatcher does not immediately re-pause a freshly-unpaused mixer
// based on idle time accumulated while it was paused.
func (m *Mixer) SetPaused(p bool) {
	prev := m.paused.Swap(p)
	if prev && !p {
		m.lastActivityAt.Store(time.Now().UnixNano())
		select {
		case m.wake <- struct{}{}:
		default:
		}
	}
}

// discardPaused counts one frame a SourceBuffer threw away at Feed because
// the mixer is paused. It is activity all the same; see tick.
func (m *Mixer) discardPaused() {
	m.pausedDrops.Add(1)
	m.lastActivityAt.Store(time.Now().UnixNano())
}

// PausedDrops returns the cumulative number of input frames discarded by
// tick because the mixer was paused at tick time. Useful for tests and
// diagnostic dashboards — non-zero values indicate upstream packets are
// arriving but being silently dropped at the mixer boundary.
func (m *Mixer) PausedDrops() uint64 {
	return m.pausedDrops.Load()
}

// Paused reports whether the mixer is currently paused.
func (m *Mixer) Paused() bool {
	return m.paused.Load()
}

// IdleFor returns the duration since the last tick that consumed at least one
// input frame. Returns 0 if no frames have ever been consumed (the mixer was
// just created and the idle countdown starts from NewMixer).
func (m *Mixer) IdleFor() time.Duration {
	t := m.lastActivityAt.Load()
	if t == 0 {
		return 0
	}
	return time.Since(time.Unix(0, t))
}

// Run fires a 20 ms mix tick, waits for it to complete, then schedules the next
// one. The next-tick interval is computed against an absolute wall-clock
// deadline (advanced by mixerFrameDur each cycle) so scheduler wake-up
// lateness does not accumulate cycle-over-cycle. The previous "subtract
// elapsed from a relative timer" scheme silently absorbed wake-up lateness
// into every period; over a few seconds the mixer drifted behind Discord's
// 50 Hz UDP cadence, the per-user SourceBuffer (cap 3 = 60 ms) filled to
// its ceiling, and incoming frames were evicted at the producer — observed
// as 100 % of fanout drops landing on path=mixer with pipeline-latency P99
// at the 60 ms cap.
//
// If the goroutine wakes so late that the next deadline has already passed,
// we advance the deadline to the next future boundary rather than firing
// back-to-back catch-up ticks (the dropped frames are gone anyway, so
// catch-up ticks would just process already-evicted input).
//
// The first tick fires immediately so any frames already queued at session
// start are processed without a one-off 20 ms wait.
//
// A paused mixer is parked: it ticks every parkedTickDur and records no tick
// metrics, since most mixers of a raid are paused most of the time and each
// 20 ms wake-up costs a scheduler round trip. Unpausing restarts the 20 ms
// grid immediately.
func (m *Mixer) Run(ctx context.Context) {
	timer := time.NewTimer(time.Microsecond)
	defer timer.Stop()

	schedule := newTickSchedule(time.Now())
	parked := false

	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
			if !parked {
				continue
			}
			schedule = newTickSchedule(time.Now())
		case <-timer.C:
		}

		start := time.Now()
		parked = m.paused.Load()
		if !parked {
			m.metrics.RecordTickLateness(float64(schedule.lateness(start).Microseconds()) / 1000)
		}
		if err := m.tick(); err != nil {
			slog.Error("mixer: tick error", slog.Any("err", err))
		}
		if !parked {
			m.metrics.RecordTick(float64(time.Since(start).Microseconds()) / 1000)
		}

		schedule.period = mixerFrameDur
		if parked {
			schedule.period = parkedTickDur
		}
		timer.Reset(schedule.next(time.Now()))
	}
}

// tickSchedule holds the absolute boundary the mixer aims to tick on, one
// period after the last.
type tickSchedule struct {
	deadline time.Time
	period   time.Duration
}

func newTickSchedule(start time.Time) *tickSchedule {
	return &tickSchedule{deadline: start, period: mixerFrameDur}
}

// lateness reports how far past its boundary a tick that fired at now is.
func (s *tickSchedule) lateness(now time.Time) time.Duration {
	return max(now.Sub(s.deadline), 0)
}

// next advances to the following boundary and returns how long to wait for
// it. Boundaries already in the past are skipped so the mixer resumes on a
// future one instead of replaying missed slots.
func (s *tickSchedule) next(now time.Time) time.Duration {
	s.deadline = s.deadline.Add(s.period)
	wait := s.deadline.Sub(now)
	if wait < 0 {
		missed := (-wait)/s.period + 1
		s.deadline = s.deadline.Add(missed * s.period)
		wait = s.deadline.Sub(now)
	}
	return max(wait, time.Millisecond)
}

// tick is the 20 ms mix loop. Composes four phases (gather frames, record
// activity / latency, decide passthrough vs. mix, emit), each in its own
// helper so the orchestration reads top-to-bottom.
func (m *Mixer) tick() error {
	paused := m.paused.Load()
	sources := m.readInputsSnapshot()

	drained := m.collectFrames(sources, paused)

	// Activity means "audio arrived", not "audio was mixed". A paused mixer
	// still has to record it: otherwise IdleFor() grows without bound while
	// its callers are talking, and DrainWatcher — whose pause condition is
	// exactly IdleFor() > idle — can never reverse its own decision, so the
	// mixer discards every frame from then on.
	if len(m.framesBuf) > 0 || drained > 0 {
		m.lastActivityAt.Store(time.Now().UnixNano())
	}

	// When paused (no non-bot listeners in the destination channel), skip
	// mixing/encoding/output entirely. Inputs were already drained above.
	if paused || len(m.framesBuf) == 0 {
		return nil
	}

	m.recordPipelineLatency()

	// Single active source: forward the original Opus packet directly.
	// No re-encode needed — eliminates 1 encode per tick for the common case.
	// Frame.Opus is already an isolated copy made by the fanout goroutine so no
	// defensive copy is needed here.
	if len(m.framesBuf) == 1 {
		PutPCM(m.framesBuf[0].PCM)
		m.emit(m.framesBuf[0].Opus)
		return nil
	}

	out, err := m.mixAndEncode()
	if err != nil {
		return err
	}
	m.emit(out)
	return nil
}

// readInputsSnapshot returns the current inputs slice without taking any lock.
// The slice itself is immutable (AddInput/RemoveInput replace it via
// inputsSnap.Store under m.mu).
// Tick processes a stale snapshot at worst — fine, because removed inputs that
// still appear in the snapshot just return underrun from Pull, and freshly-
// added inputs are picked up on the next tick.
func (m *Mixer) readInputsSnapshot() []AudioSource {
	if snap := m.inputsSnap.Load(); snap != nil {
		return *snap
	}
	return nil
}

// collectFrames pulls one frame per input into m.framesBuf. When paused, every
// input is fully drained (incrementing pausedDrops by the drained count): a
// SourceBuffer may hold a frame fed just before the pause, and an AudioSource
// of another kind does not discard at Feed at all.
//
// Returns the number of frames discarded by the paused path, which the caller
// needs in order to tell "no audio is arriving" apart from "audio is arriving
// and being thrown away" — see tick.
func (m *Mixer) collectFrames(sources []AudioSource, paused bool) int {
	m.framesBuf = m.framesBuf[:0]
	drained := 0
	for _, src := range sources {
		if paused {
			if n := src.Len(); n > 0 {
				m.pausedDrops.Add(uint64(n))
				drained += n
			}
			src.Drain()
			continue
		}
		f, ok := src.Pull()
		if !ok {
			continue
		}
		if len(f.PCM) == 0 {
			// Nothing to mix, but the producer handed its buffers over.
			if f.PCM != nil {
				PutPCM(f.PCM)
			}
			if f.Opus != nil {
				PutEncodedFrame(f.Opus)
			}
			continue
		}
		m.framesBuf = append(m.framesBuf, f)
	}
	return drained
}

// recordPipelineLatency emits the gdc.mixer.pipeline.latency observation for
// the oldest input frame in this tick (worst-case path through the pipeline).
func (m *Mixer) recordPipelineLatency() {
	oldest := oldestCreatedAt(m.framesBuf)
	if oldest.IsZero() {
		return
	}
	m.metrics.RecordPipelineLatency(float64(time.Since(oldest).Microseconds()) / 1000)
}

// oldestCreatedAt returns the earliest non-zero CreatedAt among frames, or the
// zero Time when no frame carries a timestamp.
func oldestCreatedAt(frames []Frame) time.Time {
	var oldest time.Time
	for _, f := range frames {
		if f.CreatedAt.IsZero() {
			continue
		}
		if oldest.IsZero() || f.CreatedAt.Before(oldest) {
			oldest = f.CreatedAt
		}
	}
	return oldest
}

// mixAndEncode accumulates the PCM from every frame in m.framesBuf, clamps to
// int16, encodes via libopus, and returns the pooled encoded buffer. Recycles
// each frame's buffers along the way.
func (m *Mixer) mixAndEncode() ([]byte, error) {
	// Zero the accumulator in-place instead of allocating a new slice.
	clear(m.mixed)

	// Multiple active sources: accumulate PCM and re-encode (mix-minus).
	// The inner loop is unrolled 4× to help the compiler emit SIMD instructions
	// (SSE2/AVX2/NEON). mixerPCMBuf (1920) is always divisible by 4 so no tail
	// loop is needed.
	for _, f := range m.framesBuf {
		pcm := f.PCM
		for i := 0; i < len(pcm); i += 4 {
			m.mixed[i] += int32(pcm[i])
			m.mixed[i+1] += int32(pcm[i+1])
			m.mixed[i+2] += int32(pcm[i+2])
			m.mixed[i+3] += int32(pcm[i+3])
		}
	}
	// The Opus copies are only forwarded by the single-source passthrough.
	for _, f := range m.framesBuf {
		PutPCM(f.PCM)
		if f.Opus != nil {
			PutEncodedFrame(f.Opus)
		}
	}

	// Equal-power attenuation: scale the sum by 1/sqrt(N) so two normal-volume
	// speakers do not clip on peaks (raw sum of two 10 k peaks ≈ 20 k; three
	// would clip at ~30 k against the int16 ceiling of 32767). sqrt rather
	// than 1/N preserves perceived loudness for the dominant speaker.
	// len(framesBuf) is always ≥ 2 here — the single-source case took the
	// passthrough branch above. Computed in Q15 fixed-point to keep the
	// clamp loop integer-only and SIMD-friendly.
	// int64 product: the sum reaches 32768*N, so v*scale overflows int32 from N=5.
	scale := int64(float64(1<<15) / math.Sqrt(float64(len(m.framesBuf))))
	for i, v := range m.mixed {
		m.pcm[i] = int16(max(math.MinInt16, min(math.MaxInt16, (int64(v)*scale)>>15)))
	}

	n, err := m.enc.Encode(m.pcm, m.encodeBuf)
	if err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}

	// Copy the encoded frame into a pooled buffer; encodeBuf is reused next tick.
	// VoiceProvider returns this buffer via PutEncodedFrame before blocking for the next frame.
	out := getEncodedFrame(n)
	copy(out, m.encodeBuf[:n])
	return out, nil
}

// emit hands pkt to the registered sink. Recycles the buffer when no sink is
// configured so it doesn't leak.
func (m *Mixer) emit(pkt []byte) {
	if m.sink != nil {
		m.sink(pkt)
	} else {
		PutEncodedFrame(pkt) // no sink registered — recycle directly
	}
}
