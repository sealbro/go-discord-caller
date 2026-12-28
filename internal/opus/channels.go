package opus

import (
	"fmt"
	"sync/atomic"
)

// channels is the process-wide channel count of mixer PCM. Every decoder that
// feeds a mixer has to produce the same layout the mixer encodes, so the count
// is one setting for the whole process rather than a per-mixer option.
var channels atomic.Int32

func init() { channels.Store(maxChannels) }

// SetChannels sets the channel count of mixer audio: 1 for mono, 2 for stereo
// (the default). Call it at startup, before any raid builds a mixer, receiver
// or relay bridge: they read it once, when they are created.
func SetChannels(n int) error {
	if n != 1 && n != 2 {
		return fmt.Errorf("opus: %d channels: want 1 or 2", n)
	}
	channels.Store(int32(min(max(n, 1), maxChannels)))
	return nil
}

// Channels is the channel count mixer audio is decoded and encoded with.
func Channels() int { return int(channels.Load()) }

// PCMLen is the length of one 20 ms PCM frame at the current channel count.
func PCMLen() int { return mixerFrameSize * Channels() }
