package config

import (
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/sealbro/go-discord-caller/internal/telemetry"
)

func TestParseVoiceLogLevel(t *testing.T) {
	tests := []struct {
		in   string
		want slog.Level
	}{
		{"", telemetry.LevelVoiceOff},
		{"off", telemetry.LevelVoiceOff},
		{"OFF", telemetry.LevelVoiceOff},
		{"none", telemetry.LevelVoiceOff},
		{"nonsense", telemetry.LevelVoiceOff},
		{"warn", slog.LevelWarn},
		{" Error ", slog.LevelError},
		{"debug", slog.LevelDebug},
	}

	for _, tt := range tests {
		if got := parseVoiceLogLevel(tt.in); got != tt.want {
			t.Errorf("parseVoiceLogLevel(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseSessionIdleTimeout(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
	}{
		{"", defaultSessionIdleTimeout},
		{"0", 0},
		{"90s", 90 * time.Second},
		{"soon", defaultSessionIdleTimeout},
	}

	for _, tt := range tests {
		if got := parseSessionIdleTimeout(tt.in); got != tt.want {
			t.Errorf("parseSessionIdleTimeout(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseMetricsCounterTail(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
	}{
		{"", defaultMetricsCounterTail},
		{"2m", 2 * time.Minute},
		{"0", 0},
		{"-1m", defaultMetricsCounterTail},
		{"soon", defaultMetricsCounterTail},
	}

	for _, tt := range tests {
		if got := parseMetricsCounterTail(tt.in); got != tt.want {
			t.Errorf("parseMetricsCounterTail(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		in   string
		want slog.Level
	}{
		{"", slog.LevelInfo},
		{"nonsense", slog.LevelInfo},
		{"debug", slog.LevelDebug},
		{"WARN", slog.LevelWarn},
	}

	for _, tt := range tests {
		if got := parseLogLevel(tt.in); got != tt.want {
			t.Errorf("parseLogLevel(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestStorePath(t *testing.T) {
	t.Setenv("STORE_PATH", "")
	if got := storePath(); got != "store.yaml" {
		t.Errorf("storePath() with STORE_PATH unset = %q, want store.yaml", got)
	}

	t.Setenv("STORE_PATH", "/data/store.yaml")
	if got := storePath(); got != "/data/store.yaml" {
		t.Errorf("storePath() = %q, want /data/store.yaml", got)
	}
}

func TestLoadRequiresOwnerToken(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DISCORD_OWNER_BOT_TOKEN", "")
	if _, err := Load(); err == nil {
		t.Fatal("Load without an owner token must fail")
	}
}

func TestParseMixerMaxBitrate(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"96000", 96000},
		{"0", 0},
		{"-1", 0},
		{"96k", 0},
	}
	for _, tt := range tests {
		if got := parseMixerMaxBitrate(tt.in); got != tt.want {
			t.Errorf("parseMixerMaxBitrate(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestParseMixerChannels(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"mono", 1},
		{"stereo", 2},
		{" Mono ", 1},
		{"STEREO", 2},
		{"1", 0},
		{"surround", 0},
	}
	for _, tt := range tests {
		if got := parseMixerChannels(tt.in); got != tt.want {
			t.Errorf("parseMixerChannels(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestParseMixerComplexity(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"", -1},
		{"0", 0},
		{"5", 5},
		{" 10 ", 10},
		{"11", -1},
		{"-1", -1},
		{"high", -1},
	}
	for _, tt := range tests {
		if got := parseMixerComplexity(tt.in); got != tt.want {
			t.Errorf("parseMixerComplexity(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestParseMixerFECOff(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"on", false},
		{"true", false},
		{"1", false},
		{"off", true},
		{" OFF ", true},
		{"false", true},
		{"0", true},
		{"maybe", false},
	}
	for _, tt := range tests {
		if got := parseMixerFECOff(tt.in); got != tt.want {
			t.Errorf("parseMixerFECOff(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestLoadReadsEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DISCORD_OWNER_BOT_TOKEN", "owner")
	t.Setenv("TEST_ALLOW_BOTS", "true")
	t.Setenv("MIXER_MAX_BITRATE", "96000")
	t.Setenv("MIXER_CHANNELS", "mono")
	t.Setenv("MIXER_COMPLEXITY", "5")
	t.Setenv("MIXER_FEC", "off")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load = %v", err)
	}
	if cfg.OwnerBotToken != "owner" || !cfg.Test.AllowBots || cfg.MixerMaxBitrate != 96000 || cfg.MixerChannels != 1 ||
		cfg.MixerComplexity != 5 || !cfg.MixerFECOff {
		t.Errorf("Load = %+v, want owner token, AllowBots, MixerMaxBitrate 96000, MixerChannels 1, MixerComplexity 5 and FEC off", cfg)
	}
}

func TestAboutURL(t *testing.T) {
	const guide = "https://example.org/guide"
	for _, tt := range []struct {
		name  string
		value string
		want  string
	}{
		{"empty hides the guide", "", ""},
		{"own guide", guide, guide},
		{"spaces around it", "  " + guide + " ", guide},
		{"not a web link", "guide.example.org", ""},
		{"other scheme", "ftp://example.org/guide", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ABOUT_URL", tt.value)
			if got := aboutURL(); got != tt.want {
				t.Errorf("aboutURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStoreEncryptionKey(t *testing.T) {
	key32 := strings.Repeat("k", 32)
	for _, tt := range []struct {
		name    string
		value   string
		wantLen int
		wantErr bool
	}{
		{"unset leaves the store plain", "", 0, false},
		{"base64 of 32 bytes", base64.StdEncoding.EncodeToString([]byte(key32)), 32, false},
		{"not base64", "not base64!", 0, true},
		{"too short", base64.StdEncoding.EncodeToString([]byte("short")), 0, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("DISCORD_OWNER_BOT_TOKEN", "owner")
			t.Setenv("STORE_ENCRYPTION_KEY", tt.value)
			cfg, err := Load()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Load accepted STORE_ENCRYPTION_KEY=%q; a bad key must stop the bot, not leave the store plain", tt.value)
				}
				if strings.Contains(err.Error(), tt.value) {
					t.Errorf("error repeats the key value: %q", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load = %v", err)
			}
			if len(cfg.StoreEncryptionKey) != tt.wantLen {
				t.Errorf("StoreEncryptionKey has %d bytes, want %d", len(cfg.StoreEncryptionKey), tt.wantLen)
			}
		})
	}
}
