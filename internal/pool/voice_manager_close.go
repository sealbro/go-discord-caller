package pool

import (
	"context"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/voice"
)

// GuardVoiceManagerClose makes closing client's voice manager safe while its
// gateway is still delivering events. Every client must call it right after
// it is built, before its gateway opens.
func GuardVoiceManagerClose(client *bot.Client) {
	client.VoiceManager = lockedCloseManager{client.VoiceManager}
}

// disgo v0.21.0's Close resets the conn map after releasing its lock, racing a
// READY that lists the conns. Closing a conn already removes it under that lock,
// so the reset is not needed. Drop this once disgo resets the map under its lock.
type lockedCloseManager struct{ voice.Manager }

func (m lockedCloseManager) Close(ctx context.Context) {
	var conns []voice.Conn
	for conn := range m.Conns() {
		conns = append(conns, conn)
	}
	for _, conn := range conns {
		conn.Close(ctx)
	}
}
