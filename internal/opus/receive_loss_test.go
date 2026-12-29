package opus

import (
	"testing"

	"github.com/disgoorg/disgo/voice"
	"github.com/disgoorg/snowflake/v2"
)

const missingFrames = "gdc.opus.receive.frames.missing.total"

func receiveSeq(t *testing.T, r *VoiceReceiver, userID snowflake.ID, seq uint16, timestamp uint32, opus []byte) {
	t.Helper()
	if err := r.ReceiveOpusFrame(userID, &voice.Packet{Sequence: seq, Timestamp: timestamp, Opus: opus}); err != nil {
		t.Fatalf("ReceiveOpusFrame: %v", err)
	}
}

func TestReceiverCountsFramesMissingFromAStream(t *testing.T) {
	for _, tc := range []struct {
		name    string
		packets [][2]uint32 // sequence, timestamp in frames
		want    int64
	}{
		{"consecutive", [][2]uint32{{10, 0}, {11, 1}, {12, 2}}, 0},
		{"one lost", [][2]uint32{{10, 0}, {11, 1}, {13, 3}}, 1},
		{"three lost", [][2]uint32{{10, 0}, {14, 4}}, 3},
		// Discord sends nothing while a user is silent: the timestamp moves on,
		// the sequence number does not.
		{"pause in speech", [][2]uint32{{10, 0}, {11, 50}}, 0},
		{"sequence wraps", [][2]uint32{{65534, 0}, {65535, 1}, {1, 3}}, 1},
		// Another payload type took a sequence number, no audio is missing.
		{"sequence skips, timestamp does not", [][2]uint32{{10, 0}, {12, 1}}, 0},
		// Loss running into a pause cannot be told apart from the pause.
		{"gap into a pause", [][2]uint32{{10, 0}, {13, 50}}, 0},
		// A late packet arrives after its successor: not a loss.
		{"reordered", [][2]uint32{{10, 0}, {12, 2}, {11, 1}, {13, 3}}, 1},
		{"duplicate", [][2]uint32{{10, 0}, {10, 0}, {11, 1}}, 0},
		// Over a second missing is a restarted stream, not loss.
		{"restart", [][2]uint32{{10, 0}, {200, 190}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, reader := copyModeReceiver(t)
			for _, p := range tc.packets {
				receiveSeq(t, r, 7, uint16(p[0]), 1000+p[1]*mixerFrameSize, copyFrame)
			}
			if got := counterTotal(t, reader, missingFrames); got != tc.want {
				t.Errorf("missing frames = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestReceiverTracksMissingFramesPerUser(t *testing.T) {
	r, reader := copyModeReceiver(t)
	receiveSeq(t, r, 7, 10, 1000, copyFrame)
	receiveSeq(t, r, 8, 500, 9000, copyFrame)
	receiveSeq(t, r, 7, 11, 1000+mixerFrameSize, copyFrame)
	receiveSeq(t, r, 8, 501, 9000+mixerFrameSize, copyFrame)
	if got := counterTotal(t, reader, missingFrames); got != 0 {
		t.Errorf("missing frames = %d, want 0 for two interleaved gapless streams", got)
	}
}
