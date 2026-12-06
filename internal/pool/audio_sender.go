package pool

import (
	"log/slog"
	"sync"
	"time"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave"

	"github.com/sealbro/go-discord-caller/internal/dave"
)

// AudioSenderRegistry tracks the live audio sender behind each voice.Conn so
// teardown can stop it.
//
// disgo (v0.19.3 through v0.20.0) never closes the audio sender when a
// connection is closed:
//
//	func (c *connImpl) Close(ctx context.Context) {
//		_ = c.voiceStateUpdateFunc(ctx, c.state.GuildID, nil, false, false)
//		c.gateway.Close()
//		_ = c.udp.Close()
//		_ = c.dave.Close()
//		c.removeConnFunc()
//	}
//
// The sender goroutine survives, and its loop does not exit on a provider
// error either — defaultAudioSender.send logs and returns, and open() keeps
// ticking every 20 ms:
//
//	opus, err := s.opusProvider.ProvideOpusFrame()
//	if err != nil && err != io.EOF {
//		s.logger.Error("error while reading opus frame", slog.Any("err", err))
//		return // returns from send(), not from the loop
//	}
//
// Our teardown closes the provider (manager.VoiceConnSetup.Apply's cleanup),
// after which ProvideOpusFrame returns an error immediately rather than
// blocking. The two behaviours together turn a torn-down connection into an
// endless 50 lines/second ERROR loop.
//
// disgo does close the sender from connImpl.HandleVoiceStateUpdate when
// Discord reports ChannelID == nil, which is why most disconnects are quiet.
// The leak surfaces when that event never arrives — a degraded connection, a
// gateway that dies mid-teardown — and then it never stops on its own. On
// 2026-09-07 one speaker bot logged ~510k such lines over 2h50m and drove the
// day's largest CPU peak on the host.
//
// The registry is keyed by the voice.Conn that disgo passes to the create
// func, which is the same Conn disgo later removes — so newConn's removal hook
// can close exactly the right sender.
//
// UPSTREAM(disgo v0.20.0): Conn.Close leaves the audio sender running.
type AudioSenderRegistry struct {
	mu      sync.Mutex
	senders map[voice.Conn]*safeAudioSender
}

// NewAudioSenderRegistry creates an empty registry.
func NewAudioSenderRegistry() *AudioSenderRegistry {
	return &AudioSenderRegistry{senders: make(map[voice.Conn]*safeAudioSender)}
}

// CreateFunc returns a voice.AudioSenderCreateFunc that builds disgo's standard
// audio sender behind the safeAudioSender guard and records it against conn.
//
// disgo calls this from connImpl.SetOpusFrameProvider, which closes the
// previous sender before creating the new one — so overwriting the map entry
// mirrors what the library already did and never orphans a running sender.
func (r *AudioSenderRegistry) CreateFunc() voice.AudioSenderCreateFunc {
	return func(logger *slog.Logger, provider voice.OpusFrameProvider, conn voice.Conn) voice.AudioSender {
		c := &startSignalConn{Conn: conn, dave: unsentFrameSession{Session: conn.DAVE(), provider: provider}, started: make(chan struct{})}
		s := &safeAudioSender{
			AudioSender: voice.NewAudioSender(logger, provider, c),
			started:     c.started,
		}
		r.mu.Lock()
		r.senders[conn] = s
		r.mu.Unlock()
		return s
	}
}

// Close stops the audio sender registered for conn and forgets it. Safe to
// call for a conn that has no sender (nothing was ever registered, or it was
// already closed) and safe to call more than once.
func (r *AudioSenderRegistry) Close(conn voice.Conn) {
	r.mu.Lock()
	sender, ok := r.senders[conn]
	r.mu.Unlock()
	if !ok {
		return
	}
	// Forget the conn only once its sender has stopped, so a conn missing from
	// the registry never has a sender still running.
	sender.Close()
	r.mu.Lock()
	if r.senders[conn] == sender {
		delete(r.senders, conn)
	}
	r.mu.Unlock()
}

// CloseAll stops every registered sender. Backstop for process shutdown.
func (r *AudioSenderRegistry) CloseAll() {
	r.mu.Lock()
	senders := make([]*safeAudioSender, 0, len(r.senders))
	for conn, s := range r.senders {
		senders = append(senders, s)
		delete(r.senders, conn)
	}
	r.mu.Unlock()
	for _, s := range senders {
		s.Close()
	}
}

// Opt installs this registry's create func on a bot's voice manager. Every
// client this process creates — owner, speaker pool, and the integration
// harness bots — must pass it, since any of them can be torn down while its
// gateway is already dead.
//
// voice.WithConnConfigOpts appends, so this composes with
// voice.WithDaveSessionCreateFunc rather than replacing it.
func (r *AudioSenderRegistry) Opt() voice.ManagerConfigOpt {
	return voice.WithConnConfigOpts(voice.WithConnAudioSenderCreateFunc(r.CreateFunc()))
}

// startSignalConn passes everything through to the conn and closes started on
// the first DAVE() call.
//
// It exists to make closing the sender safe. disgo's defaultAudioSender sets
// its cancelFunc inside the goroutine that Open spawns:
//
//	func (s *defaultAudioSender) open() {
//		...
//		ctx, cancel := context.WithCancel(context.Background())
//		s.cancelFunc = cancel   // in the new goroutine
//		...
//		s.send()                // calls conn.DAVE().Ready() every tick
//	}
//
// while Close reads it from the caller's goroutine with no synchronisation:
//
//	func (s *defaultAudioSender) Close() { s.cancelFunc(); ... }
//
// That is both a data race and a nil-func panic when Close beats the goroutine,
// and join timeouts make it routine.
//
// The first DAVE() call happens after the cancelFunc write, so closing started
// at that point and receiving from it before calling Close establishes a
// happens-before edge covering the write. The signal cannot come from the
// provider: send skips ProvideOpusFrame until the DAVE session is ready, which
// a conn torn down mid-handshake never reaches.
type startSignalConn struct {
	voice.Conn
	dave    godave.Session
	once    sync.Once
	started chan struct{}
}

func (c *startSignalConn) DAVE() godave.Session {
	c.once.Do(func() { close(c.started) })
	return c.dave
}

// unsentFrameSession is the sender's view of the conn's DAVE session. disgo's
// sender asks Ready once per tick and, while it is false, neither pulls nor
// encrypts a frame — so a lost key ratchet never fails an Encrypt, and the
// encrypt-stall rejoin never fires. On such a tick this drops every queued
// frame and records each as unsent, which counts toward the stall only while
// there is speech to send: an idle bot is never rejoined, and the queue is empty
// as soon as the speech stops. Draining it all, not one frame per tick, keeps the
// room a burst of frames needs; a ready sender takes frames as they arrive and
// has that room too.
type unsentFrameSession struct {
	godave.Session
	provider voice.OpusFrameProvider
}

type frameDiscarder interface{ DiscardFrame() bool }

func (s unsentFrameSession) Ready() bool {
	if s.Session.Ready() {
		return true
	}
	d, ok := s.provider.(frameDiscarder)
	if !ok {
		return false
	}
	r, _ := s.Session.(dave.UnsentFrameRecorder)
	for d.DiscardFrame() {
		if r != nil {
			r.RecordUnsentFrame()
		}
	}
	return false
}

// senderStartTimeout bounds the wait for the sender goroutine to reach its
// first DAVE() call. Open schedules that goroutine immediately, so
// this is far more headroom than needed; it only stops teardown blocking
// forever if the goroutine never ran at all.
var senderStartTimeout = 2 * time.Second

// safeAudioSender wraps disgo's audio sender so Close is idempotent, cannot
// panic, and cannot race the sender goroutine's start-up. Everything except
// Close is promoted from the embedded interface.
//
// UPSTREAM(disgo v0.20.0): defaultAudioSender.Close cancels a func Open has not set yet.
// Related: https://github.com/disgoorg/disgo/pull/604.
type safeAudioSender struct {
	voice.AudioSender
	once    sync.Once
	started <-chan struct{}
}

// Close stops the sender goroutine. It waits for the goroutine to signal that
// it is running (see startSignalConn) so the underlying cancelFunc read is
// ordered after its write, and recovers if disgo panics anyway.
//
// After cancellation the goroutine may emit one final "error while reading
// opus frame" line for the tick already in flight, then exits at the top of
// its loop.
func (s *safeAudioSender) Close() {
	s.once.Do(func() {
		select {
		case <-s.started:
		case <-time.After(senderStartTimeout):
			slog.Warn("voice: audio sender never started; closing anyway")
		}
		defer func() {
			if r := recover(); r != nil {
				slog.Warn("voice: recovered panic closing an audio sender (disgo defaultAudioSender.Close nil cancelFunc)",
					slog.Any("panic", r))
			}
		}()
		s.AudioSender.Close()
	})
}

// defaultSenders is the process-wide registry. Senders are keyed by voice.Conn,
// which is unique across every client this process builds, so one registry
// serves the owner bot and the whole speaker pool without collisions.
var defaultSenders = NewAudioSenderRegistry()

// SafeAudioSenderOpt installs the process-wide audio-sender registry on a bot's
// voice manager. Install it on every client, together with VoiceConnOpt, which
// stops the sender that disgo's connImpl.Close leaves running.
func SafeAudioSenderOpt() voice.ManagerConfigOpt {
	return defaultSenders.Opt()
}

// CloseAllAudioSenders stops every tracked sender. Backstop for process shutdown.
func CloseAllAudioSenders() {
	defaultSenders.CloseAll()
}
