package manager

import (
	"log/slog"

	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/opus"
)

// SetMixerMaxBitrate caps the bitrate mixers re-encode at; 0 keeps the
// built-in default. Call once at startup, before any session is started.
func (m *Service) SetMixerMaxBitrate(bps int) {
	m.mixerMaxBitrate = opus.DefaultMaxBitrate
	if bps != 0 {
		m.mixerMaxBitrate = opus.ClampBitrate(bps)
	}
	if bps != 0 && m.mixerMaxBitrate != bps {
		slog.Warn("mixer max bitrate out of range; clamped",
			slog.Int("requested", bps), slog.Int("bitrate", m.mixerMaxBitrate))
		return
	}
	slog.Info("mixer max bitrate", slog.Int("bitrate", m.mixerMaxBitrate))
}

// mixerBitrate is the bitrate for a mixer whose output plays in channelIDs:
// the highest of their Discord bitrates, so a mix sounds as good as the
// channel allows, under the configured cap. A mixer that only feeds the relay
// gets the cap; a channel missing from the cache counts as Discord's default.
func (m *Service) mixerBitrate(channelIDs ...snowflake.ID) int {
	limit := m.mixerMaxBitrate
	if limit == 0 {
		limit = opus.DefaultMaxBitrate
	}
	if len(channelIDs) == 0 {
		return limit
	}
	best := 0
	for _, id := range channelIDs {
		bps := opus.DefaultBitrate
		if ch, ok := m.ownerClient.Caches.GuildAudioChannel(id); ok {
			bps = ch.Bitrate()
		}
		best = max(best, bps)
	}
	return opus.ClampBitrate(min(best, limit))
}
