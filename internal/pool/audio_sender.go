package pool

import (
	"log/slog"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/godave"

	"github.com/sealbro/go-discord-caller/internal/dave"
)

// AudioSenderOpt installs newAudioSender on a bot's voice manager. Every client
// this process creates must pass it, or a bot whose DAVE encryptor lost its key
// ratchet stays silent without ever being reported as stalled.
//
// voice.WithConnConfigOpts appends, so this composes with
// voice.WithDaveSessionCreateFunc rather than replacing it.
func AudioSenderOpt() voice.ManagerConfigOpt {
	return voice.WithConnConfigOpts(voice.WithConnAudioSenderCreateFunc(newAudioSender))
}

// newAudioSender builds disgo's audio sender, which sees the conn's DAVE
// session through unsentFrameSession.
func newAudioSender(logger *slog.Logger, provider voice.OpusFrameProvider, conn voice.Conn) voice.AudioSender {
	return voice.NewAudioSender(logger, provider, &unsentFrameConn{
		Conn: conn,
		dave: unsentFrameSession{Session: conn.DAVE(), provider: provider},
	})
}

type unsentFrameConn struct {
	voice.Conn
	dave godave.Session
}

func (c *unsentFrameConn) DAVE() godave.Session { return c.dave }

// unsentFrameSession is the sender's view of the conn's DAVE session. While the
// voice gateway is connected, disgo's sender asks Ready once per tick and, while
// it is false, neither pulls nor encrypts a frame — so a lost key ratchet never
// fails an Encrypt, and the encrypt-stall rejoin never fires. On such a tick
// this drops every queued frame and records each as unsent, which counts toward
// the stall only while there is speech to send: an idle bot is never rejoined,
// and the queue is empty as soon as the speech stops. Draining it all, not one
// frame per tick, keeps the room a burst of frames needs; a ready sender takes
// frames as they arrive and has that room too.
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
