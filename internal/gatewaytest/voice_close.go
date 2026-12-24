package gatewaytest

import (
	"context"
	"testing"

	"github.com/disgoorg/disgo/voice"
)

// CloseWhileListingConns closes vm over and over while another goroutine lists
// its conns, as a gateway READY does when it closes the previous session's
// conns. It only fails under the race detector, which reports any write to the
// conn list made outside the manager's lock.
func CloseWhileListingConns(t testing.TB, vm voice.Manager) {
	t.Helper()
	done := make(chan struct{})
	listing := make(chan struct{})
	go func() {
		defer close(listing)
		for {
			select {
			case <-done:
				return
			default:
			}
			for range vm.Conns() {
			}
		}
	}()
	for range 1000 {
		vm.Close(context.Background())
	}
	close(done)
	<-listing
}
