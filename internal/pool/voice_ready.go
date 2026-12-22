package pool

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
)

// voiceReadyWatchers routes voice gateway Ready events to whoever watches that
// conn. disgo takes one event handler per voice manager rather than per conn,
// and hands it the gateway instead of the conn; each conn builds its gateway
// once, so the gateway identifies the conn.
type voiceReadyWatchers struct {
	mu       sync.Mutex
	handlers map[voice.Gateway]func()
	speaking map[voice.Gateway]func(userID snowflake.ID, flags voice.SpeakingFlags)
	lost     map[voice.Gateway]*lostWatch
}

type lostWatch struct {
	deadline time.Duration
	f        func()
	pending  *time.Timer
}

func (lw *lostWatch) stop() {
	if lw.pending != nil {
		lw.pending.Stop()
		lw.pending = nil
	}
}

func newVoiceReadyWatchers() *voiceReadyWatchers {
	return &voiceReadyWatchers{
		handlers: make(map[voice.Gateway]func()),
		speaking: make(map[voice.Gateway]func(snowflake.ID, voice.SpeakingFlags)),
		lost:     make(map[voice.Gateway]*lostWatch),
	}
}

func (w *voiceReadyWatchers) handle(gw voice.Gateway, op voice.Opcode, _ int, data voice.GatewayMessageData) {
	switch op {
	case voice.OpcodeReady:
		w.mu.Lock()
		w.cameBack(gw)
		f := w.handlers[gw]
		w.mu.Unlock()
		if f != nil {
			f()
		}
	case voice.OpcodeResumed:
		w.mu.Lock()
		w.cameBack(gw)
		w.mu.Unlock()
	case voice.OpcodeSpeaking:
		d, ok := data.(voice.GatewayMessageDataSpeaking)
		if !ok {
			return
		}
		w.mu.Lock()
		f := w.speaking[gw]
		w.mu.Unlock()
		if f != nil {
			f(d.UserID, d.Speaking)
		}
	}
}

func (w *voiceReadyWatchers) watch(conn voice.Conn, f func()) {
	w.mu.Lock()
	w.handlers[conn.Gateway()] = f
	w.mu.Unlock()
}

func (w *voiceReadyWatchers) watchSpeaking(conn voice.Conn, f func(userID snowflake.ID, flags voice.SpeakingFlags)) {
	w.mu.Lock()
	w.speaking[conn.Gateway()] = f
	w.mu.Unlock()
}

func (w *voiceReadyWatchers) watchLost(conn voice.Conn, deadline time.Duration, f func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if old := w.lost[conn.Gateway()]; old != nil {
		old.stop()
	}
	w.lost[conn.Gateway()] = &lostWatch{deadline: deadline, f: f}
}

// closed starts the deadline for a close disgo reopens by itself. A second close
// while one is pending keeps the first deadline, so a reopen that keeps failing
// fast cannot postpone the report forever.
func (w *voiceReadyWatchers) closed(gw voice.Gateway, reconnect bool) {
	if !reconnect {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	lw := w.lost[gw]
	if lw == nil || lw.pending != nil {
		return
	}
	lw.pending = time.AfterFunc(lw.deadline, func() {
		w.mu.Lock()
		fire := w.lost[gw] == lw && lw.pending != nil
		lw.pending = nil
		w.mu.Unlock()
		if fire {
			lw.f()
		}
	})
}

// cameBack must be called with w.mu held.
func (w *voiceReadyWatchers) cameBack(gw voice.Gateway) {
	if lw := w.lost[gw]; lw != nil {
		lw.stop()
	}
}

func (w *voiceReadyWatchers) forget(conn voice.Conn) {
	w.mu.Lock()
	delete(w.handlers, conn.Gateway())
	delete(w.speaking, conn.Gateway())
	if lw := w.lost[conn.Gateway()]; lw != nil {
		lw.stop()
		delete(w.lost, conn.Gateway())
	}
	w.mu.Unlock()
}

var defaultReadyWatchers = newVoiceReadyWatchers()

var errConnRemoved = errors.New("voice conn already removed")

// newConn builds disgo's conn with the Ready dispatcher installed, and releases
// what is attached to the conn — ready watch and latency source — when disgo
// removes it. disgo removes a conn it closes itself, such as when the bot is
// disconnected from the channel, and a later Leave then finds nothing to
// release. A reopen keeps the conn and all of it. disgo stops the conn's audio
// sender and receiver itself.
//
// A removed conn can no longer change the bot's voice state. A voice state
// belongs to the bot, not the conn, and a conn closed while disgo was reopening
// it closes itself again up to 30 s later, which would take the bot out of the
// channel its replacement has joined.
//
// UPSTREAM(disgo v0.21.0): connImpl.Close does not stop handleGatewayClose's reopen.
func newConn(guildID, userID snowflake.ID, stateUpdate voice.StateUpdateFunc, removeConn func(), opts ...voice.ConnConfigOpt) voice.Conn {
	var conn voice.Conn
	var stopLatency func()
	latency := &ackLatency{}
	var removed atomic.Bool
	updateUnlessRemoved := func(ctx context.Context, guildID snowflake.ID, channelID *snowflake.ID, selfMute, selfDeaf bool) error {
		if removed.Load() {
			return errConnRemoved
		}
		return stateUpdate(ctx, guildID, channelID, selfMute, selfDeaf)
	}
	conn = voice.NewConn(guildID, userID, updateUnlessRemoved, func() {
		removed.Store(true)
		removeConn()
		stopLatency()
		defaultReadyWatchers.forget(conn)
	}, append(slices.Clip(opts),
		voice.WithConnEventHandlerFunc(func(gw voice.Gateway, op voice.Opcode, seq int, data voice.GatewayMessageData) {
			defaultReadyWatchers.handle(gw, op, seq, data)
			defaultJoinTraces.voiceOp(userID, guildID, op)
			latency.observe(op, data)
		}),
		voice.WithConnGatewayConfigOpts(voice.WithGatewayCloseObserver(func(err error) {
			defaultReadyWatchers.closed(conn.Gateway(), observeGatewayClose(guildID, userID, err))
		})),
	)...)
	stopLatency = watchVoiceLatency(guildID, userID, latency)
	return &leaveEchoFilter{Conn: conn}
}

// leaveEchoFilter keeps a conn from taking the echo of an earlier leave for its
// own. Discord answers a leave with a voice-state update without a channel, and
// a join sent right after the leave, as a rejoin or a retried join does, creates
// the next conn before that echo arrives. disgo closes and removes a conn on
// such an update, so the new conn would never connect. Discord reports the bot
// in its channel before it can report it gone, so an update without a channel
// that comes before the conn has been in one since Open is the echo.
//
// UPSTREAM(disgo v0.21.0): connImpl.HandleVoiceStateUpdate removes the conn on an update without a channel.
type leaveEchoFilter struct {
	voice.Conn
	inChannel atomic.Bool
}

func (c *leaveEchoFilter) Open(ctx context.Context, channelID snowflake.ID, selfMute, selfDeaf bool) error {
	c.inChannel.Store(false)
	return c.Conn.Open(ctx, channelID, selfMute, selfDeaf)
}

func (c *leaveEchoFilter) HandleVoiceStateUpdate(update gateway.EventVoiceStateUpdate) {
	if update.ChannelID == nil && !c.inChannel.Load() {
		return
	}
	if update.ChannelID != nil {
		c.inChannel.Store(true)
	}
	c.Conn.HandleVoiceStateUpdate(update)
}

// VoiceConnOpt installs newConn as a bot's voice conn factory: it dispatches
// voice Ready to OnVoiceReady watchers and, when disgo removes a conn, forgets
// its watch. Every client must pass it, or OnVoiceReady never fires for its
// conns.
func VoiceConnOpt() voice.ManagerConfigOpt {
	return voice.WithConnCreateFunc(newConn)
}

// OnVoiceReady runs f on every voice gateway Ready of conn, replacing any
// earlier watch on it, until the conn is closed. f runs inline on
// the gateway's listen goroutine, so it must not block.
func OnVoiceReady(conn voice.Conn, f func()) {
	defaultReadyWatchers.watch(conn, f)
}

// OnVoiceLost runs f once when conn's voice gateway closes without being asked
// to and has not come back with Ready or Resumed within resumeDeadline. A reopen
// that Discord never answers otherwise leaves the bot silent until disgo gives up
// on it 30 s later and leaves the channel.
func OnVoiceLost(conn voice.Conn, resumeDeadline time.Duration, f func()) {
	defaultReadyWatchers.watchLost(conn, resumeDeadline, f)
}

// OnVoiceSpeaking runs f for every speaking message of conn's voice gateway,
// replacing any earlier watch on it, until the conn is closed. f runs inline on
// the gateway's listen goroutine, so it must not block.
func OnVoiceSpeaking(conn voice.Conn, f func(userID snowflake.ID, flags voice.SpeakingFlags)) {
	defaultReadyWatchers.watchSpeaking(conn, f)
}
