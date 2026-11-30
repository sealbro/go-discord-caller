package i18n

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
)

func TestForResolvesLocale(t *testing.T) {
	b := MustBundle()

	tests := []struct {
		name        string
		guild       string
		interaction discord.Locale
		want        string
	}{
		{"guild pin wins", "de", discord.LocaleRussian, "de"},
		{"interaction locale", "", discord.LocaleRussian, "ru"},
		{"unknown guild pin falls through", "xx", discord.LocalePolish, "pl"},
		{"unmapped interaction locale", "", discord.LocaleThai, DefaultLocale},
		{"simplified chinese client", "", discord.LocaleChineseCN, "zh-CN"},
		{"traditional chinese client", "", discord.LocaleChineseTW, "zh-TW"},
		{"guild pinned to traditional chinese", "zh-TW", discord.LocaleChineseCN, "zh-TW"},
		{"nothing set", "", "", DefaultLocale},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := b.For(tt.guild, tt.interaction).Locale(); got != tt.want {
				t.Fatalf("For(%q, %q).Locale() = %q, want %q", tt.guild, tt.interaction, got, tt.want)
			}
		})
	}
}

func TestLocalizerT(t *testing.T) {
	loc := MustBundle().For("en", "")

	tests := []struct {
		name string
		key  string
		args []any
		want string
	}{
		{"plain", "err.guild_only", nil, "this command can only be used inside a server"},
		{"plural with template data", "status.raid_guest", []any{"Count", 1, "Host", "H"}, "🔴 guest relay → H (1 speaker joined)"},
		{"non-string var name skipped", "status.raid_guest", []any{42, "x", "Count", 2, "Host", "H"}, "🔴 guest relay → H (2 speakers joined)"},
		{"missing key returns key", "no.such.key", nil, "no.such.key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := loc.T(tt.key, tt.args...); got != tt.want {
				t.Fatalf("T(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestDisplayNameCoversSupportedLocales(t *testing.T) {
	seen := make(map[string]string)
	for _, l := range SupportedBundleLocales() {
		name := DisplayName(l)
		if name == "" || name == l {
			t.Errorf("DisplayName(%q) = %q, want a native-language name", l, name)
		}
		if prev, dup := seen[name]; dup {
			t.Errorf("DisplayName(%q) duplicates DisplayName(%q) = %q", l, prev, name)
		}
		seen[name] = l
	}
	if got := DisplayName("xx"); got != "xx" {
		t.Errorf("DisplayName(unknown) = %q, want the code itself", got)
	}
}

func TestSpeakerCountsPickPluralForms(t *testing.T) {
	b := MustBundle()
	en := b.For("en", "")
	ru := b.For("ru", "")

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"ru one", ru.T("status.speakers_ready", "Count", 1), "✅ 1 готов"},
		{"ru few", ru.T("status.speakers_ready", "Count", 2), "✅ 2 готовы"},
		{"en joined one", en.T("raid.speakers_joined", "Joined", 1, "Count", 1), "1 of 1 speaker joined its channel."},
		{"en joined other", en.T("raid.speakers_joined", "Joined", 2, "Count", 3), "2 of 3 speakers joined their channels."},
		{"it one", b.For("it", "").T("status.speakers_ready", "Count", 1), "✅ 1 pronto"},
		{"it other", b.For("it", "").T("status.speakers_ready", "Count", 2), "✅ 2 pronti"},
		{"ja has one form", b.For("ja", "").T("status.speakers_ready", "Count", 1), "✅ 1 台準備完了"},
		{"ko has one form", b.For("ko", "").T("status.speakers_ready", "Count", 1), "✅ 1개 준비됨"},
		{"zh-CN has one form", b.For("zh-CN", "").T("status.speakers_ready", "Count", 1), "✅ 1 个就绪"},
		{"zh-TW has one form", b.For("zh-TW", "").T("status.speakers_ready", "Count", 1), "✅ 1 個就緒"},
		{"uk one", b.For("uk", "").T("status.speakers_ready", "Count", 1), "✅ 1 готовий"},
		{"uk few", b.For("uk", "").T("status.speakers_ready", "Count", 3), "✅ 3 готові"},
		{"vi has one form", b.For("vi", "").T("status.speakers_ready", "Count", 1), "✅ 1 sẵn sàng"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, tt.got, tt.want)
		}
	}
}

// TestEveryLocaleFileIsReachable fails when a locale file is embedded but no
// user can get to it: missing from the /setup picker, or no Discord client
// locale mapped to it.
func TestEveryLocaleFileIsReachable(t *testing.T) {
	b := MustBundle()
	entries, err := fs.ReadDir(localesFS, "locales")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".yaml") {
			files = append(files, strings.TrimSuffix(e.Name(), ".yaml"))
		}
	}
	supported := SupportedBundleLocales()
	for _, code := range files {
		if !slices.Contains(supported, code) {
			t.Errorf("locales/%s.yaml is not in SupportedBundleLocales, so /setup cannot pin it", code)
		}
		discordLocales := DiscordLocalesFor(code)
		if len(discordLocales) == 0 {
			t.Errorf("no Discord client locale maps to %s", code)
		}
		for _, d := range discordLocales {
			if got := b.For("", d).Locale(); got != code {
				t.Errorf("Discord locale %s resolves to %q, want %q", d, got, code)
			}
		}
	}
	for _, code := range supported {
		if !slices.Contains(files, code) {
			t.Errorf("SupportedBundleLocales lists %s but there is no locales/%s.yaml", code, code)
		}
	}
}
