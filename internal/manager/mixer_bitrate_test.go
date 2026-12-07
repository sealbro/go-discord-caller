package manager

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/opus"
)

func voiceChannelWithBitrate(t *testing.T, channelID snowflake.ID, bitrate int) discord.GuildVoiceChannel {
	t.Helper()
	raw := fmt.Sprintf(`{"id":"%s","guild_id":"%s","type":2,"name":"voice","bitrate":%d}`, channelID, testGuildID, bitrate)
	var ch discord.GuildVoiceChannel
	if err := json.Unmarshal([]byte(raw), &ch); err != nil {
		t.Fatalf("unmarshal voice channel: %v", err)
	}
	return ch
}

func TestMixerBitrateFollowsChannelUnderCap(t *testing.T) {
	const (
		channel64k  = snowflake.ID(9101)
		channel96k  = snowflake.ID(9102)
		channel384k = snowflake.ID(9103)
		uncached    = snowflake.ID(9104)
	)
	caches := cache.New(cache.WithCaches(cache.FlagsAll))
	caches.AddChannel(voiceChannelWithBitrate(t, channel64k, 64000))
	caches.AddChannel(voiceChannelWithBitrate(t, channel96k, 96000))
	caches.AddChannel(voiceChannelWithBitrate(t, channel384k, 384000))

	tests := []struct {
		name     string
		cap      int
		channels []snowflake.ID
		want     int
	}{
		{"channel under the cap", 128000, []snowflake.ID{channel96k}, 96000},
		{"channel over the cap", 128000, []snowflake.ID{channel384k}, 128000},
		{"several channels take the highest", 128000, []snowflake.ID{channel64k, channel96k}, 96000},
		{"uncached channel counts as the default", 128000, []snowflake.ID{uncached}, opus.DefaultBitrate},
		{"relay-only mixer gets the cap", 256000, nil, 256000},
		{"cap below every channel", 32000, []snowflake.ID{channel96k}, 32000},
		{"unset cap uses the default cap", 0, []snowflake.ID{channel384k}, opus.DefaultMaxBitrate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &Service{ownerClient: &bot.Client{Caches: caches}}
			m.SetMixerMaxBitrate(tt.cap)
			if got := m.mixerBitrate(tt.channels...); got != tt.want {
				t.Errorf("mixerBitrate(%v) with cap %d = %d, want %d", tt.channels, tt.cap, got, tt.want)
			}
		})
	}
}

func TestMixerMaxBitrateIsClamped(t *testing.T) {
	m := &Service{ownerClient: &bot.Client{Caches: cache.New()}}
	m.SetMixerMaxBitrate(10_000_000)
	if got := m.mixerBitrate(); got != opus.MaxBitrate {
		t.Errorf("cap of 10 Mbit/s gave %d, want %d", got, opus.MaxBitrate)
	}
}
