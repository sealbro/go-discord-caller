package opus

import (
	"fmt"
	"sync/atomic"
)

// EncoderSettings are what every mixer's Opus encoder is built with.
type EncoderSettings struct {
	// Complexity is the encoder complexity, 0 to 10. Lower costs less CPU.
	Complexity int
	// FEC embeds in-band forward error correction, so a listener can rebuild
	// a lost packet from the next one.
	FEC bool
}

// DefaultComplexity keeps the mix as close to the callers' own audio as the
// encoder gets: complexity 10 scores no better.
const DefaultComplexity = 8

// DefaultEncoderSettings is what mixers use unless SetEncoderSettings is
// called.
var DefaultEncoderSettings = EncoderSettings{Complexity: DefaultComplexity, FEC: true}

const (
	// expectedLossPerc matches typical Discord packet loss.
	expectedLossPerc = 5
	// minAnalysisComplexity is the lowest complexity at which libopus runs
	// the signal analysis that picks hybrid mode for speech.
	minAnalysisComplexity = 7
)

var encoderSettings atomic.Pointer[EncoderSettings]

func init() {
	s := DefaultEncoderSettings
	encoderSettings.Store(&s)
}

// SetEncoderSettings sets the encoder settings of mixers created from now on.
// Call it at startup, before any raid builds a mixer.
func SetEncoderSettings(s EncoderSettings) error {
	if s.Complexity < 0 || s.Complexity > 10 {
		return fmt.Errorf("opus: complexity %d: want 0 to 10", s.Complexity)
	}
	encoderSettings.Store(&s)
	return nil
}

// CurrentEncoderSettings returns the settings new mixers are built with.
func CurrentEncoderSettings() EncoderSettings { return *encoderSettings.Load() }

// ExpectedLoss is the packet loss percentage the encoder is told to expect.
// libopus carries FEC only in hybrid mode, and below minAnalysisComplexity it
// picks hybrid only when the expected loss is above 5 %, so there FEC needs
// one point more or the encoder silently drops it.
func (s EncoderSettings) ExpectedLoss() int {
	if s.FEC && s.Complexity < minAnalysisComplexity {
		return expectedLossPerc + 1
	}
	return expectedLossPerc
}
