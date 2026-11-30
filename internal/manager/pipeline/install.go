package pipeline

import (
	"github.com/disgoorg/snowflake/v2"
	"github.com/sealbro/go-discord-caller/internal/manager/router"
	"github.com/sealbro/go-discord-caller/internal/opus"
)

// installBuildOpts parameterises the unified routerInstallBuilder. The
// fields cover the topology shapes that exist today:
//
//   - mix-minus / unicast (OneCaller, GuildCaller, AllyCaller, guest star) and
//     the star owner: allyBroadcast set → copy uses union of heard feeds'
//     ChOuts + OpusCallback; mix uses per-user SourceBuffers on the feeds that
//     have a mixer. The star owner's speaker channels have none, so in mix
//     mode the speakers play the relay mixer's output.
//
//   - star speaker (OneManyGuildCaller / OneManyAllyCaller speaker source):
//     allyBroadcast nil → copy uses union of heard feeds' ChOuts (no OpusCallback,
//     no DropOpus); mix uses per-user SourceBuffers. Star speakers never
//     relay to ally guests.
type installBuildOpts struct {
	src        *router.SourceSlot
	dropDirect func(chan<- []byte)
	dropMixer  func()
	// allyBroadcast, when non-nil, is set as OpusCallback in copy mode and
	// triggers DropOpus = dropDirect. In mix mode the relay mixer
	// SourceBuffer handles the broadcast instead, so this field is unused
	// there.
	allyBroadcast func([]byte)
}

// routerInstallBuilder returns the BuildInstall closure for a source. One
// builder handles every topology — pipelines configure behaviour via opts
// rather than each pipeline having its own near-duplicate closure. See
// installBuildOpts for the per-shape parameters.
func routerInstallBuilder(opts installBuildOpts) router.BuildInstallFunc {
	return func(mode router.RouteMode, users []router.UserBinding, heard []*router.DestSlot) (opus.FanoutInstall, func()) {
		switch mode {
		case router.RouteOff:
			return opus.FanoutInstall{}, func() {}
		case router.RouteCopy:
			var outs []chan<- []byte
			for _, d := range heard {
				outs = append(outs, d.ChOuts...)
			}
			spec := opus.FanoutInstall{OpusTargets: outs}
			if opts.allyBroadcast != nil {
				spec.OpusCallback = opts.allyBroadcast
				spec.DropOpus = opts.dropDirect
			}
			return spec, func() {}
		case router.RouteMix:
			return buildPerUserMixSpec(opts.src, users, opts.dropMixer)
		}
		return opus.FanoutInstall{}, func() {}
	}
}

// buildPerUserMixSpec allocates one SourceBuffer per (user, destination
// mixer) pair, registers each under its synth ID with the destination mixer,
// and returns a FanoutInstall keyed by userID plus a teardown closure that
// detaches and drains them. Shared by every mix-mode closure that has no
// extra topology rules (OneCaller / GuildCaller / star speaker source).
func buildPerUserMixSpec(src *router.SourceSlot, users []router.UserBinding, dropMixer func()) (opus.FanoutInstall, func()) {
	sourceTargets := make(map[snowflake.ID][]*opus.SourceBuffer, len(users))
	var removals []mixerRef
	var sbs []*opus.SourceBuffer
	for _, u := range users {
		var userSBs []*opus.SourceBuffer
		for _, d := range src.Feeds {
			if d.Mixer == nil {
				continue
			}
			sb := opus.NewSourceBuffer(dropMixer)
			d.Mixer.AddInput(u.SynthID, sb)
			userSBs = append(userSBs, sb)
			sbs = append(sbs, sb)
			removals = append(removals, mixerRef{mx: d.Mixer, id: u.SynthID})
		}
		if len(userSBs) > 0 {
			sourceTargets[u.UserID] = userSBs
		}
	}
	teardown := func() {
		for _, r := range removals {
			r.mx.RemoveInput(r.id)
		}
		for _, sb := range sbs {
			sb.Drain()
		}
	}
	return opus.FanoutInstall{SourceTargets: sourceTargets}, teardown
}
