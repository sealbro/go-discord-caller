package manager

import (
	"context"
	"testing"
	"time"

	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/guild"
)

func TestRaidRecordsWhenItWentLive(t *testing.T) {
	tests := []struct {
		name    string
		guildID snowflake.ID
		start   func(t *testing.T, f *callerRoleFixture)
	}{
		{"host", testGuildID, func(t *testing.T, f *callerRoleFixture) {
			_, cancel, err := startHostRaid(t, f)
			if err != nil {
				t.Fatalf("start: %v", err)
			}
			t.Cleanup(cancel)
		}},
		{"guest", roleTestGuestGuildID, func(t *testing.T, f *callerRoleFixture) {
			f.m.sessions.Create(roleTestHostCode, testGuildID, guild.RaidModeGuildCaller)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			if _, err := f.m.JoinSession(ctx, roleTestGuestGuildID, cancel, guild.RaidModeAllyListener, roleTestHostCode); err != nil {
				t.Fatalf("JoinSession: %v", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := withCallerRole(newCallerRoleFixture(t))
			before := time.Now()
			tt.start(t, f)
			after := time.Now()

			session := f.m.GetStatus(tt.guildID).Session
			if session == nil {
				t.Fatal("no session after the raid started")
			}
			if session.StartedAt.Before(before) || session.StartedAt.After(after) {
				t.Errorf("StartedAt = %v, want the moment the raid went live, between %v and %v", session.StartedAt, before, after)
			}
		})
	}
}
