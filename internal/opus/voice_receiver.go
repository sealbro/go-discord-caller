package opus

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
	hraban "github.com/hraban/opus"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// getRecvFrame returns a []byte of length n for a received Opus frame. Received
// and mixed packets share one pool, so a frame from either may be returned by
// PutEncodedFrame.
func getRecvFrame(n int) []byte { return getEncodedFrame(n) }

// CopyOpusFrame allocates a pool-backed copy of src.
// The caller owns the returned slice and must eventually pass it to PutEncodedFrame.
// Use this when one Opus packet must be sent to multiple independent consumers
// (e.g. multiple VoiceProviders) to avoid returning the same backing array to
// the pool more than once.
func CopyOpusFrame(src []byte) []byte {
	dst := getRecvFrame(len(src))
	copy(dst, src)
	return dst
}

// FanoutInstall describes the destinations a VoiceReceiver should fan each
// incoming Opus packet to once decoding is enabled. Built once per source by
// the wiring code (e.g. wireFanout) and applied via FanoutHandle.Install.
type FanoutInstall struct {
	// OpusTargets receive raw (pooled) Opus bytes. Used by topologies that
	// forward packets without re-encoding (e.g. owner→speaker direct path
	// in star topology). Each target gets its own pooled copy.
	OpusTargets []chan<- []byte
	// SourceTargets receive decoded Frames via SourceBuffer.Feed, keyed by
	// the userID of the speaker so the auto-router can route each user's
	// frames into a dedicated per-user SourceBuffer per destination mixer
	// (preventing the cap-3 ring from evicting one user's frames when a
	// second user in the same channel also speaks — §4.3 fix).
	//
	// Each target gets its own PCM and Opus copy so the mixer's single-source
	// passthrough optimisation can safely forward Opus bytes without
	// re-encoding. Overflow is handled inside SourceBuffer (oldest frame
	// dropped).
	SourceTargets map[snowflake.ID][]*SourceBuffer
	// OpusCallback is invoked once per packet with a pool-backed copy of the
	// raw Opus bytes. Used by the OneCaller direct passthrough to broadcast
	// frames to ally.Session without a goroutine + channel hop. The callee
	// takes ownership of the buffer and must return it via PutEncodedFrame.
	OpusCallback func([]byte)
	// OnClose is called once when the FanoutHandle is closed (session-end
	// teardown). Use it to detach mixer inputs (RemoveInput) and drain any
	// remaining SourceBuffer frames. NOT called on reconnect-time receiver close.
	OnClose func()
	// DropOpus is invoked with the target each time an OpusTargets send is
	// dropped because that channel is full. Optional.
	DropOpus func(target chan<- []byte)
}

// FanoutHandle is the session-stable dispatch state shared across reconnects
// of the same logical voice source. Construct one per source via NewFanoutHandle,
// pass it to NewVoiceReceiver, and after the topology has wired all targets
// call Install once. On reconnect the new VoiceReceiver passes the same handle
// and resumes dispatching to the same targets — wiring code is unaware.
//
// Lifecycle: VoiceReceiver.Close stops only the receiver. The handle is
// detached separately via Close at session end (after all reconnect activity
// has stopped) so that the closeOnce on OnClose does not fire prematurely
// when the OLD receiver is torn down on reconnect.
type FanoutHandle struct {
	state     atomic.Pointer[fanoutDispatch]
	closeOnce sync.Once
}

// NewFanoutHandle creates an empty handle. Frames received before Install is
// called are silently dropped (dispatchFanout checks `state.Load() != nil`
// and returns without touching any targets). Wiring code is responsible for
// calling Install promptly after constructing the receiver so this window is
// vanishingly brief in practice.
func NewFanoutHandle() *FanoutHandle { return &FanoutHandle{} }

// fanoutDispatch is the immutable bundle stored in the handle's atomic
// pointer once Install runs.
type fanoutDispatch struct {
	opusTargets   []chan<- []byte
	sourceTargets map[snowflake.ID][]*SourceBuffer
	opusCallback  func([]byte)
	onClose       func()
	dropOpus      func(target chan<- []byte)
}

// installTargetsForUser returns the SourceBuffers that should be fed when a
// frame from userID arrives. Returns nil when the user has no registered
// targets (off mode, or a user without the caller role).
func (s *fanoutDispatch) installTargetsForUser(userID snowflake.ID) []*SourceBuffer {
	if s.sourceTargets == nil {
		return nil
	}
	return s.sourceTargets[userID]
}

// Install activates fanout mode for this handle. The atomic-pointer swap is
// the supported mid-session reconfiguration path — callers (e.g. the auto
// router) may re-Install to switch a source between copy and mix modes on the
// fly without tearing the receiver down.
//
// OnClose is NOT invoked on re-Install. It fires exactly once when Close is
// called at session-end teardown. The previous install's OnClose is silently
// dropped on the floor — re-installers must take ownership of teardown for
// any resources they replace (e.g. detach SourceBuffer inputs themselves
// before installing a new SourceTargets set).
func (h *FanoutHandle) Install(opts FanoutInstall) {
	h.state.Store(&fanoutDispatch{
		opusTargets:   opts.OpusTargets,
		sourceTargets: opts.SourceTargets,
		opusCallback:  opts.OpusCallback,
		onClose:       opts.OnClose,
		dropOpus:      opts.DropOpus,
	})
}

// Close runs the install-time OnClose hook exactly once. Call from session-end
// teardown — NOT from VoiceReceiver.Close, since that runs on every reconnect.
func (h *FanoutHandle) Close() {
	h.closeOnce.Do(func() {
		s := h.state.Load()
		if s != nil && s.onClose != nil {
			s.onClose()
		}
	})
}

// VoiceReceiver decodes incoming Opus frames inline and fans them out to mixer
// inputs (or raw Opus targets) via the FanoutHandle.
type VoiceReceiver struct {
	voice.OpusFrameReceiver
	fanout    *FanoutHandle
	done      chan struct{}
	closeOnce sync.Once
	botID     snowflake.ID
	allowUser func(snowflake.ID) bool // optional; nil means allow all non-bot users
	metrics   telemetry.OpusRecorder  // zero-value is safe (no-op); drop callback set via OpusRecorder.WithDrop

	// cacheMu guards decoders + the same-user cache fields below.
	//
	// ReceiveOpusFrame → dispatchFanout is
	// single-producer (disgo serialises it per receiver), but disgo also invokes
	// CleanupUser from the voice GATEWAY goroutine (voice/conn.go handleMessage),
	// not the UDP receive goroutine — so the "single-producer, no sync" invariant
	// these fields were designed around is violated and the maps/fields race
	// (caught by `go test -race` in the integration suite). This mutex is a local
	// workaround; remove it if/when disgo routes CleanupUser onto the receive
	// goroutine. Held only around map/cache access — never across CGO decode.
	//
	// UPSTREAM(disgo v0.21.0): CleanupUser runs on the gateway goroutine, not the
	// receive one, so these fields need a mutex they were designed without.
	cacheMu sync.Mutex

	// Per-user decoder cache + shared scratch buffer for fanout-mode dispatch.
	// Each speaker gets their OWN hraban.Decoder so its internal state (SILK
	// predictor, FEC concealment buffer, range coder context) is consistent
	// across that user's frames. A single shared decoder would have its state
	// ping-pong between every speaker on each packet, corrupting the decoded
	// PCM for both — the audible "robo voice" symptom when ≥2 users speak in
	// the same channel. The scratch buffer is shared because dispatchFanout
	// copies out of it before the next decode call; it is only touched on the
	// receive goroutine, so it stays outside cacheMu.
	decoders map[snowflake.ID]*hraban.Decoder
	scratch  []int16
	channels int // Channels() when the receiver was built; its decoders use it

	// Same-user lookup cache. Discord typically delivers back-to-back frames
	// from the same speaker; caching the (state, userID) → SourceBuffer list
	// skips a map lookup on every Opus packet. Invalidated automatically
	// whenever Install swaps in a new state pointer or the userID changes.
	// Guarded by cacheMu (see above).
	cachedState   *fanoutDispatch
	cachedUserID  snowflake.ID
	cachedTargets []*SourceBuffer

	// Each user's previous packet, for gdc.opus.receive.interval and
	// gdc.opus.receive.frames.missing.total. Guarded by cacheMu: CleanupUser
	// deletes from it on the gateway goroutine.
	lastArrivals map[snowflake.ID]arrival
}

type arrival struct {
	at        time.Time
	timestamp uint32
	sequence  uint16
}

// maxMissingFrames is the longest run of missing frames counted as loss; a
// longer one (a second of audio) is a restarted stream.
const maxMissingFrames = 50

// maxRecoveredFrames is the longest run of missing frames rebuilt. A rebuilt
// frame reaches the mixer with the packet after it, so the caller plays that
// much later until the next pause empties the input. Two rebuilt frames and
// the packet that revealed them still fit the smallest mixer input
// (audioSourceCap), and a longer run would be mostly invented audio.
const maxRecoveredFrames = 2

// sequenceAfter reports whether RTP sequence number b comes after a, allowing
// for wraparound: b is ahead when it is less than half the number space on.
func sequenceAfter(a, b uint16) bool {
	d := b - a
	return d != 0 && d < 1<<15
}

// missingBetween returns how many frames are missing between prev and the
// packet with sequence seq and timestamp ts. Only a run where both advance by
// the same number of frames is loss: across a pause in speech Discord sends
// nothing, so the timestamp jumps while the sequence does not, and a late or
// repeated packet moves the sequence backwards.
func missingBetween(prev arrival, seq uint16, ts uint32) int {
	step := int(seq - prev.sequence)
	if step < 2 || step > maxMissingFrames+1 || ts-prev.timestamp != uint32(step)*mixerFrameSize {
		return 0
	}
	return step - 1
}

// NewVoiceReceiver constructs a VoiceReceiver. The wiring code must call
// handle.Install after building the topology — frames received before Install
// are silently dropped (the brief pre-install window).
func NewVoiceReceiver(botID snowflake.ID, allowUser func(snowflake.ID) bool, metrics telemetry.OpusRecorder, fanout *FanoutHandle) *VoiceReceiver {
	return &VoiceReceiver{
		fanout:    fanout,
		done:      make(chan struct{}),
		botID:     botID,
		allowUser: allowUser,
		metrics:   metrics,
		channels:  Channels(),
	}
}

func (v *VoiceReceiver) ReceiveOpusFrame(userID snowflake.ID, packet *voice.Packet) error {
	// A packet the DAVE layer dropped arrives with an empty payload, and a real
	// silence frame is three bytes — zero length is never audio.
	if packet == nil || len(packet.Opus) == 0 {
		return nil
	}

	// Non-blocking check: if already closed, discard silently.
	select {
	case <-v.done:
		return nil
	default:
	}

	// Ignore frames from our own bot to avoid re-echoing what we send.
	if v.botID != 0 && userID == v.botID {
		return nil
	}

	receivedAt := time.Now()

	// Apply optional role/user filter.
	if v.allowUser != nil && !v.allowUser(userID) {
		return nil
	}

	missing := v.recordArrival(userID, packet.Sequence, packet.Timestamp, receivedAt)

	// Decode + multicast inline on disgo's UDP goroutine. Frames received before
	// the FanoutHandle is Installed (brief pre-install window) are silently dropped.
	if v.fanout != nil {
		if state := v.fanout.state.Load(); state != nil {
			v.dispatchFanout(state, userID, packet.Opus, missing, receivedAt)
		}
	}

	v.recordReceiveLatency(receivedAt)
	return nil
}

// targetsAndDecoder resolves the per-user SourceBuffer targets and decoder for
// userID, refreshing the same-user cache and lazily allocating the decoder. All
// access to the cache fields and the decoders map happens under cacheMu so it
// cannot race with CleanupUser (which runs on the gateway goroutine). The
// returned dec pointer stays valid after unlock — a concurrent CleanupUser
// delete only drops the map entry; the decoder is GC-kept while referenced —
// so the caller decodes unlocked.
func (v *VoiceReceiver) targetsAndDecoder(state *fanoutDispatch, userID snowflake.ID) (sourceTargets []*SourceBuffer, dec *hraban.Decoder) {
	v.cacheMu.Lock()
	defer v.cacheMu.Unlock()

	if v.cachedState == state && v.cachedUserID == userID {
		sourceTargets = v.cachedTargets
	} else {
		sourceTargets = state.installTargetsForUser(userID)
		v.cachedState = state
		v.cachedUserID = userID
		v.cachedTargets = sourceTargets
	}
	// Lazy-init the per-user decoder on the first frame-target dispatch for
	// this speaker. A receiver with only OpusTargets never allocates one.
	if len(sourceTargets) == 0 {
		return sourceTargets, nil
	}
	if v.decoders == nil {
		v.decoders = make(map[snowflake.ID]*hraban.Decoder)
	}
	if dec = v.decoders[userID]; dec == nil {
		d, err := hraban.NewDecoder(MixerSampleRate, v.channels)
		if err != nil {
			slog.Error("voice receiver: failed to init decoder", slog.Any("err", err))
			return sourceTargets, nil
		}
		dec = d
		v.decoders[userID] = dec
		if v.scratch == nil {
			v.scratch = make([]int16, mixerFrameSize*v.channels)
		}
	}
	return sourceTargets, dec
}

// dispatchFanout decodes once and multicasts the packet to all configured
// targets. Allocates exactly one shared pooled Opus buffer (referenced by all
// frame and opus targets) and one PCM buffer per frame target.
// receivedAt is the timestamp captured at the top of ReceiveOpusFrame before any
// filtering or decode work — used as Frame.CreatedAt so gdc.mixer.pipeline.latency
// measures the full Discord-receive → mixer-output span.
// userID identifies the speaker so per-user SourceBuffer entries can be
// looked up via fanoutDispatch.installTargetsForUser. missing is how many of
// the user's frames were lost just before this packet.
func (v *VoiceReceiver) dispatchFanout(state *fanoutDispatch, userID snowflake.ID, opusBytes []byte, missing int, receivedAt time.Time) {
	// Resolve targets + decoder under cacheMu (see cacheMu doc), then release the
	// lock before the decode/send work below — CGO decode must not run locked.
	sourceTargets, dec := v.targetsAndDecoder(state, userID)

	// Each OpusTarget (VoiceProvider) independently returns its buffer via
	// PutEncodedFrame after the UDP send completes. Sharing one buffer across
	// multiple targets would cause double-returns to the pool and data races.
	for _, out := range state.opusTargets {
		buf := getRecvFrame(len(opusBytes))
		copy(buf, opusBytes)
		ahead := len(out)
		select {
		case out <- buf:
			v.metrics.RecordCopyQueue(ahead)
		case <-v.done:
			PutEncodedFrame(buf)
			return
		default:
			PutEncodedFrame(buf)
			if state.dropOpus != nil {
				state.dropOpus(out)
			}
		}
	}

	// OpusCallback (e.g. ally.Session.BroadcastFromGuild for OneCaller) takes
	// ownership of its pool-backed copy and returns it via PutEncodedFrame.
	if state.opusCallback != nil {
		buf := getRecvFrame(len(opusBytes))
		copy(buf, opusBytes)
		state.opusCallback(buf)
	}

	if len(sourceTargets) == 0 || dec == nil {
		return
	}

	if missing > 0 && missing <= maxRecoveredFrames {
		v.recoverMissing(dec, sourceTargets, opusBytes, missing, receivedAt)
	}

	n, err := dec.Decode(opusBytes, v.scratch)
	if err != nil {
		slog.Debug("voice receiver: decode failed", slog.Any("err", err))
		return
	}
	v.feedTargets(sourceTargets, v.scratch[:n*v.channels], opusBytes, receivedAt)
}

// recoverMissing feeds the frames lost before next: the last is rebuilt from
// next's FEC data when it carries some, and every other one is concealed.
// dec must not have decoded next yet.
func (v *VoiceReceiver) recoverMissing(dec *hraban.Decoder, sourceTargets []*SourceBuffer, next []byte, missing int, receivedAt time.Time) {
	nextCarriesFEC := carriesFEC(next)
	for i := range missing {
		fromFEC := i == missing-1 && nextCarriesFEC
		var err error
		if fromFEC {
			err = dec.DecodeFEC(next, v.scratch)
		} else {
			err = dec.DecodePLC(v.scratch)
		}
		if err != nil {
			slog.Debug("voice receiver: recover lost frame failed", slog.Any("err", err))
			return
		}
		v.feedTargets(sourceTargets, v.scratch, nil, receivedAt)
		v.metrics.RecordReceiveFrameRecovered(fromFEC)
	}
}

// feedTargets gives each target its own copy of pcm and of opusBytes, which is
// nil for a recovered frame. SourceBuffer.Feed handles overflow internally
// (drops oldest + calls its drop func) and never blocks.
func (v *VoiceReceiver) feedTargets(sourceTargets []*SourceBuffer, pcm []int16, opusBytes []byte, receivedAt time.Time) {
	evicted := false
	for _, t := range sourceTargets {
		pcmCopy := GetPCM()[:len(pcm)]
		copy(pcmCopy, pcm)
		var opusCopy []byte
		if opusBytes != nil {
			opusCopy = getRecvFrame(len(opusBytes))
			copy(opusCopy, opusBytes)
		}
		ahead, lost := t.Feed(Frame{PCM: pcmCopy, Opus: opusCopy, CreatedAt: receivedAt})
		v.metrics.RecordSourceDepth(ahead)
		evicted = evicted || lost
	}
	if evicted {
		v.metrics.RecordSourceFramesLost()
	}
}

func (v *VoiceReceiver) recordReceiveLatency(start time.Time) {
	v.metrics.RecordReceive(float64(time.Since(start).Microseconds()) / 1000.0)
}

// recordArrival records the time since userID's previous packet when the two
// are consecutive frames by RTP timestamp, and counts the frames missing
// between them. A larger timestamp step alone is a pause in speech — Discord
// sends nothing during silence — not uneven delivery.
func (v *VoiceReceiver) recordArrival(userID snowflake.ID, sequence uint16, timestamp uint32, at time.Time) (missing int) {
	v.cacheMu.Lock()
	prev, seen := v.lastArrivals[userID]
	if v.lastArrivals == nil {
		v.lastArrivals = make(map[snowflake.ID]arrival)
	}
	// A late packet leaves the stream position where it was, or the next
	// in-order packet would count it missing again.
	if !seen || sequenceAfter(prev.sequence, sequence) {
		v.lastArrivals[userID] = arrival{at: at, timestamp: timestamp, sequence: sequence}
	}
	v.cacheMu.Unlock()

	if !seen {
		return 0
	}
	if timestamp-prev.timestamp == mixerFrameSize {
		v.metrics.RecordReceiveInterval(float64(at.Sub(prev.at).Microseconds()) / 1000.0)
	}
	if missing = missingBetween(prev, sequence, timestamp); missing > 0 {
		v.metrics.RecordReceiveFramesMissing(missing)
	}
	return missing
}

// CleanupUser drops the per-user decoder and invalidates the same-user cache.
// disgo calls this from the voice gateway goroutine (not the UDP receive
// goroutine), so it must take cacheMu to avoid racing dispatchFanout/
// targetsAndDecoder. See the cacheMu doc.
func (v *VoiceReceiver) CleanupUser(userID snowflake.ID) {
	slog.Debug("cleanup user", slog.Any("userID", userID))
	v.cacheMu.Lock()
	defer v.cacheMu.Unlock()
	if v.cachedUserID == userID {
		v.cachedState = nil
		v.cachedUserID = 0
		v.cachedTargets = nil
	}
	delete(v.decoders, userID)
	delete(v.lastArrivals, userID)
}

// Close stops this receiver. Does NOT close the FanoutHandle — that lives
// across reconnects and is closed separately at session-end teardown.
func (v *VoiceReceiver) Close() {
	v.closeOnce.Do(func() { close(v.done) })
}

// EmptyVoiceReceiver is a no-op OpusFrameReceiver that silently discards all incoming frames.
type EmptyVoiceReceiver struct {
	voice.OpusFrameReceiver
}

func NewEmptyVoiceReceiver() *EmptyVoiceReceiver {
	return &EmptyVoiceReceiver{}
}

func (v *EmptyVoiceReceiver) ReceiveOpusFrame(_ snowflake.ID, _ *voice.Packet) error {
	return nil
}

func (v *EmptyVoiceReceiver) CleanupUser(_ snowflake.ID) {}

func (v *EmptyVoiceReceiver) Close() {}
