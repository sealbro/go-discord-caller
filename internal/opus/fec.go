package opus

/*
#cgo pkg-config: opus
#include <stdlib.h>
#include <opus.h>
*/
import "C"

import "math"

// carriesFEC reports whether packet holds in-band FEC data for the frame
// before it. Decoding FEC from a packet without it falls back to concealment
// inside libopus, so this is the only way to tell the two apart.
func carriesFEC(packet []byte) bool {
	n := len(packet)
	if n == 0 || n > math.MaxInt32 {
		return false
	}
	buf := C.CBytes(packet)
	defer C.free(buf)
	return C.opus_packet_has_lbrr((*C.uchar)(buf), C.opus_int32(n)) == 1
}
