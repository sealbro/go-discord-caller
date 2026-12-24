package pool

import (
	"context"
	"testing"

	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/dave"
	"github.com/sealbro/go-discord-caller/internal/gatewaytest"
	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

// Retiring a speaker client closes its voice manager while its gateway can
// still deliver a READY, which lists the manager's conns.
func TestSpeakerVoiceManagerCloseDoesNotRaceConns(t *testing.T) {
	client, err := newPoolClient("MQ.fake.token", &telemetry.VoiceRegionMetrics{}, dave.NewStats(), dave.NewEncryptStalls(),
		func(snowflake.ID) {},
	)
	if err != nil {
		t.Fatalf("newPoolClient: %v", err)
	}
	gatewaytest.CloseWhileListingConns(t, client.VoiceManager)
}

func TestGuardedVoiceManagerCloseStillClosesEveryConn(t *testing.T) {
	vm := lockedCloseManager{newVoiceManager(1100, sessionOf(readySession{}))}
	guilds := []snowflake.ID{1101, 1102}
	for _, guildID := range guilds {
		vm.CreateConn(guildID)
	}

	vm.Close(context.Background())

	for _, guildID := range guilds {
		if conn := vm.GetConn(guildID); conn != nil {
			t.Errorf("guild %d still has a voice conn after Close", guildID)
		}
	}
}
