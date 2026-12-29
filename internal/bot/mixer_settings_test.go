package bot

import (
	"testing"

	"github.com/sealbro/go-discord-caller/internal/config"
	"github.com/sealbro/go-discord-caller/internal/opus"
)

func TestMixerEncoderSettings(t *testing.T) {
	tests := []struct {
		name       string
		complexity int
		fecOff     bool
		want       opus.EncoderSettings
	}{
		{"unset keeps the defaults", -1, false, opus.DefaultEncoderSettings},
		{"complexity 0 is a setting, not unset", 0, false, opus.EncoderSettings{Complexity: 0, FEC: true}},
		{"complexity alone", 5, false, opus.EncoderSettings{Complexity: 5, FEC: true}},
		{"FEC off alone", -1, true, opus.EncoderSettings{Complexity: opus.DefaultComplexity, FEC: false}},
	}
	for _, tt := range tests {
		cfg := &config.Config{MixerComplexity: tt.complexity, MixerFECOff: tt.fecOff}
		if got := MixerEncoderSettings(cfg); got != tt.want {
			t.Errorf("%s: MixerEncoderSettings = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}
