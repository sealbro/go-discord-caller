package bot

import (
	"testing"

	"github.com/sealbro/go-discord-caller/internal/dave"
	"github.com/sealbro/go-discord-caller/internal/gatewaytest"
)

// Shutdown closes the owner's voice manager while its gateway can still
// deliver a READY, which lists the manager's conns.
func TestOwnerVoiceManagerCloseDoesNotRaceConns(t *testing.T) {
	client, err := NewOwnerClient("MQ.fake.token", dave.NewStats(), dave.NewEncryptStalls())
	if err != nil {
		t.Fatalf("NewOwnerClient: %v", err)
	}
	gatewaytest.CloseWhileListingConns(t, client.VoiceManager)
}
