package pipeline

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/disgoorg/snowflake/v2"

	"github.com/sealbro/go-discord-caller/internal/guild"
	"github.com/sealbro/go-discord-caller/internal/opus"
)

// bitrateRecorder is a MixerBitrate that records the channel set each mixer
// asked for, sorted, so the order a pipeline creates its mixers in is moot.
type bitrateRecorder struct {
	mu    sync.Mutex
	asked [][]snowflake.ID
}

func (r *bitrateRecorder) bitrate(channelIDs ...snowflake.ID) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, slices.Sorted(slices.Values(channelIDs)))
	return opus.DefaultBitrate
}

func (r *bitrateRecorder) sorted() [][]snowflake.ID {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := slices.Clone(r.asked)
	slices.SortFunc(out, slices.Compare)
	return out
}

// Each mixer must be sized for the channels its output actually plays in, or
// a boosted channel gets a mix encoded for some other channel's bitrate.
func TestMixersAskForTheChannelsTheyPlayIn(t *testing.T) {
	host, guest := hostFx(), guestFx()
	ids := func(v ...snowflake.ID) []snowflake.ID { return v }
	none := []snowflake.ID{}
	cases := []struct {
		name  string
		build func(ctx context.Context, b MixerBitrate) error
		want  [][]snowflake.ID
	}{
		{"host one caller", func(ctx context.Context, b MixerBitrate) error {
			p := buildHostParams(t, ctx, host, guild.RaidModeOneCaller)
			p.MixerBitrate = b
			_, _, err := HostFor(guild.RaidModeOneCaller).Build(ctx, p)
			return err
		}, [][]snowflake.ID{none, ids(1002), ids(1003)}},
		{"host guild caller", func(ctx context.Context, b MixerBitrate) error {
			p := buildHostParams(t, ctx, host, guild.RaidModeGuildCaller)
			p.MixerBitrate = b
			_, _, err := HostFor(guild.RaidModeGuildCaller).Build(ctx, p)
			return err
		}, [][]snowflake.ID{none, ids(1001), ids(1002), ids(1003)}},
		{"host star caller", func(ctx context.Context, b MixerBitrate) error {
			p := buildHostParams(t, ctx, host, guild.RaidModeOneManyGuildCaller)
			p.MixerBitrate = b
			_, _, err := HostFor(guild.RaidModeOneManyGuildCaller).Build(ctx, p)
			return err
		}, [][]snowflake.ID{ids(1001), ids(1002, 1003)}},
		{"guest listener", func(ctx context.Context, b MixerBitrate) error {
			p := buildGuestParams(t, ctx, guest, guild.RaidModeGuildCaller, guild.RaidModeAllyListener)
			p.MixerBitrate = b
			_, _, cleanup, err := GuestFor(guild.RaidModeAllyListener).Build(ctx, p)
			if cleanup != nil {
				cleanup()
			}
			return err
		}, [][]snowflake.ID{ids(2002, 2003)}},
		{"guest caller", func(ctx context.Context, b MixerBitrate) error {
			p := buildGuestParams(t, ctx, guest, guild.RaidModeGuildCaller, guild.RaidModeAllyCaller)
			p.MixerBitrate = b
			_, _, cleanup, err := GuestFor(guild.RaidModeAllyCaller).Build(ctx, p)
			if cleanup != nil {
				cleanup()
			}
			return err
		}, [][]snowflake.ID{none, ids(2001), ids(2002), ids(2003)}},
		{"guest star caller", func(ctx context.Context, b MixerBitrate) error {
			p := buildGuestParams(t, ctx, guest, guild.RaidModeGuildCaller, guild.RaidModeOneManyAllyCaller)
			p.MixerBitrate = b
			_, _, cleanup, err := GuestFor(guild.RaidModeOneManyAllyCaller).Build(ctx, p)
			if cleanup != nil {
				cleanup()
			}
			return err
		}, [][]snowflake.ID{ids(2001, 2002, 2003)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			rec := &bitrateRecorder{}
			if err := c.build(ctx, rec.bitrate); err != nil {
				t.Fatalf("build: %v", err)
			}
			if got := rec.sorted(); !slices.EqualFunc(got, c.want, slices.Equal) {
				t.Errorf("mixers asked for channels %v, want %v", got, c.want)
			}
		})
	}
}
