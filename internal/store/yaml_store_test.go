package store

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/disgoorg/snowflake/v2"
)

const (
	guild1 snowflake.ID = 100
	guild2 snowflake.ID = 200
	user1  snowflake.ID = 10
	user2  snowflake.ID = 20
	chan1  snowflake.ID = 1
	chan2  snowflake.ID = 2
	role1  snowflake.ID = 1000
	role2  snowflake.ID = 2000
)

func newTestStore(t *testing.T) *YAMLStore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "store.yaml")
	s, err := NewYAMLStore(path)
	if err != nil {
		t.Fatalf("NewYAMLStore: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

// waitFlush closes the store and waits for the flush to complete, then reopens
// a fresh store from the same file so the caller can verify persisted state.
func reopen(t *testing.T, s *YAMLStore) *YAMLStore {
	t.Helper()
	path := s.path
	s.Close()
	s2, err := NewYAMLStore(path)
	if err != nil {
		t.Fatalf("reopen YAMLStore: %v", err)
	}
	t.Cleanup(s2.Close)
	return s2
}

// TestYAMLStore_MissingFile verifies that a missing file is treated as empty.
func TestYAMLStore_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nonexistent.yaml")
	s, err := NewYAMLStore(path)
	if err != nil {
		t.Fatalf("expected no error for missing file, got %v", err)
	}
	defer s.Close()
	if _, ok := s.GetBoundChannel(guild1, user1); ok {
		t.Error("expected no channel bindings in empty store")
	}
}

// TestYAMLStore_InvalidFile verifies that a corrupt YAML file returns an error.
func TestYAMLStore_InvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(path, []byte(":::invalid yaml:::{{{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := NewYAMLStore(path)
	if err == nil {
		t.Fatal("expected error for corrupt YAML, got nil")
	}
}

// TestYAMLStore_ChannelBindUnbind covers BindChannel, GetBoundChannel, UnbindChannel.
func TestYAMLStore_ChannelBindUnbind(t *testing.T) {
	s := newTestStore(t)

	s.BindChannel(guild1, user1, chan1)
	s.BindChannel(guild1, user2, chan2)

	if got, ok := s.GetBoundChannel(guild1, user1); !ok || got != chan1 {
		t.Errorf("GetBoundChannel guild1/user1 = %v,%v; want %v,true", got, ok, chan1)
	}
	if got, ok := s.GetBoundChannel(guild1, user2); !ok || got != chan2 {
		t.Errorf("GetBoundChannel guild1/user2 = %v,%v; want %v,true", got, ok, chan2)
	}

	s.UnbindChannel(guild1, user1)
	if _, ok := s.GetBoundChannel(guild1, user1); ok {
		t.Error("expected channel unbound after UnbindChannel")
	}
	// user2 unaffected
	if _, ok := s.GetBoundChannel(guild1, user2); !ok {
		t.Error("user2 binding should still exist after unrelated unbind")
	}
}

// TestYAMLStore_ChannelGuildIsolation verifies bindings are per-guild.
func TestYAMLStore_ChannelGuildIsolation(t *testing.T) {
	s := newTestStore(t)
	s.BindChannel(guild1, user1, chan1)
	s.BindChannel(guild2, user1, chan2)

	if got, _ := s.GetBoundChannel(guild1, user1); got != chan1 {
		t.Errorf("guild1 channel = %v; want %v", got, chan1)
	}
	if got, _ := s.GetBoundChannel(guild2, user1); got != chan2 {
		t.Errorf("guild2 channel = %v; want %v", got, chan2)
	}
}

// TestYAMLStore_RoleBindUnbind covers BindRole, GetBoundRole, UnbindRole.
func TestYAMLStore_RoleBindUnbind(t *testing.T) {
	s := newTestStore(t)

	s.BindRole(guild1, RoleTypeCaller, role1)
	s.BindRole(guild1, RoleTypeManager, role2)

	if got, ok := s.GetBoundRole(guild1, RoleTypeCaller); !ok || got != role1 {
		t.Errorf("GetBoundRole caller = %v,%v; want %v,true", got, ok, role1)
	}
	if got, ok := s.GetBoundRole(guild1, RoleTypeManager); !ok || got != role2 {
		t.Errorf("GetBoundRole manager = %v,%v; want %v,true", got, ok, role2)
	}

	s.UnbindRole(guild1, RoleTypeCaller)
	if _, ok := s.GetBoundRole(guild1, RoleTypeCaller); ok {
		t.Error("expected role unbound after UnbindRole")
	}
	if _, ok := s.GetBoundRole(guild1, RoleTypeManager); !ok {
		t.Error("manager role should still exist after unrelated unbind")
	}
}

// TestYAMLStore_AllyCode covers GetOrCreateAllyCode idempotency and GetAllyCode.
func TestYAMLStore_AllyCode(t *testing.T) {
	s := newTestStore(t)

	code1 := s.GetOrCreateAllyCode(guild1)
	if len(code1) != 8 {
		t.Errorf("ally code length = %d; want 8", len(code1))
	}
	// Second call must return the same code.
	if got := s.GetOrCreateAllyCode(guild1); got != code1 {
		t.Errorf("GetOrCreateAllyCode not idempotent: %q vs %q", got, code1)
	}

	code2 := s.GetOrCreateAllyCode(guild2)
	if code1 == code2 {
		t.Errorf("expected distinct codes for distinct guilds, both got %q", code1)
	}

	if got, ok := s.GetAllyCode(guild1); !ok || got != code1 {
		t.Errorf("GetAllyCode = %q,%v; want %q,true", got, ok, code1)
	}
	if _, ok := s.GetAllyCode(999); ok {
		t.Error("expected no code for unknown guild")
	}
}

func TestYAMLStore_ResetAllyCode(t *testing.T) {
	s := newTestStore(t)

	old := s.GetOrCreateAllyCode(guild1)
	fresh := s.ResetAllyCode(guild1)
	if fresh == old {
		t.Fatalf("ResetAllyCode kept code %q", old)
	}
	if got, _ := s.GetAllyCode(guild1); got != fresh {
		t.Errorf("GetAllyCode = %q; want %q", got, fresh)
	}
}

// TestYAMLStore_Persistence verifies state survives Close + reopen.
func TestYAMLStore_Persistence(t *testing.T) {
	s := newTestStore(t)

	s.BindChannel(guild1, user1, chan1)
	s.BindRole(guild1, RoleTypeCaller, role1)
	code := s.GetOrCreateAllyCode(guild1)
	s.BindLocale(guild1, "ru")

	s2 := reopen(t, s)

	if got, ok := s2.GetBoundChannel(guild1, user1); !ok || got != chan1 {
		t.Errorf("channel not persisted: %v,%v", got, ok)
	}
	if got, ok := s2.GetBoundRole(guild1, RoleTypeCaller); !ok || got != role1 {
		t.Errorf("role not persisted: %v,%v", got, ok)
	}
	if got, ok := s2.GetAllyCode(guild1); !ok || got != code {
		t.Errorf("ally code not persisted: %q,%v", got, ok)
	}
	if got, ok := s2.GetLocale(guild1); !ok || got != "ru" {
		t.Errorf("locale not persisted: %q,%v", got, ok)
	}
}

// TestYAMLStore_LocaleBindUnbind covers BindLocale, GetLocale, UnbindLocale,
// and the "BindLocale with empty string clears the pin" shortcut.
func TestYAMLStore_LocaleBindUnbind(t *testing.T) {
	s := newTestStore(t)

	// Initially unset.
	if _, ok := s.GetLocale(guild1); ok {
		t.Error("expected no locale set on a fresh store")
	}

	// Bind a real locale.
	s.BindLocale(guild1, "ru")
	if got, ok := s.GetLocale(guild1); !ok || got != "ru" {
		t.Errorf("GetLocale after BindLocale(ru) = %q,%v; want %q,true", got, ok, "ru")
	}

	// Overwrite with a different locale.
	s.BindLocale(guild1, "de")
	if got, ok := s.GetLocale(guild1); !ok || got != "de" {
		t.Errorf("GetLocale after BindLocale(de) = %q,%v; want %q,true", got, ok, "de")
	}

	// UnbindLocale clears the pin.
	s.UnbindLocale(guild1)
	if _, ok := s.GetLocale(guild1); ok {
		t.Error("expected locale cleared after UnbindLocale")
	}

	// BindLocale("") is equivalent to UnbindLocale (documented shortcut).
	s.BindLocale(guild1, "ru")
	s.BindLocale(guild1, "")
	if _, ok := s.GetLocale(guild1); ok {
		t.Error("expected BindLocale(\"\") to clear the pin")
	}
}

// TestYAMLStore_LocaleGuildIsolation verifies locale pins are per-guild.
func TestYAMLStore_LocaleGuildIsolation(t *testing.T) {
	s := newTestStore(t)

	s.BindLocale(guild1, "ru")
	s.BindLocale(guild2, "de")

	if got, _ := s.GetLocale(guild1); got != "ru" {
		t.Errorf("guild1 locale = %q; want %q", got, "ru")
	}
	if got, _ := s.GetLocale(guild2); got != "de" {
		t.Errorf("guild2 locale = %q; want %q", got, "de")
	}

	// Unbinding guild1 must not affect guild2.
	s.UnbindLocale(guild1)
	if _, ok := s.GetLocale(guild1); ok {
		t.Error("guild1 locale should be cleared")
	}
	if got, _ := s.GetLocale(guild2); got != "de" {
		t.Errorf("guild2 locale unexpectedly changed to %q; want %q", got, "de")
	}
}

// TestYAMLStore_LocaleUnbindPersisted verifies that clearing a locale survives
// reopen (the unbind itself is persisted, not just the absence).
func TestYAMLStore_LocaleUnbindPersisted(t *testing.T) {
	s := newTestStore(t)

	s.BindLocale(guild1, "ru")
	s.BindLocale(guild2, "de")
	s.UnbindLocale(guild1)

	s2 := reopen(t, s)

	if _, ok := s2.GetLocale(guild1); ok {
		t.Error("unbound locale should not be persisted")
	}
	if got, ok := s2.GetLocale(guild2); !ok || got != "de" {
		t.Errorf("surviving locale = %q,%v; want %q,true", got, ok, "de")
	}
}

// TestYAMLStore_SpeakerEnabledPersisted verifies that disabling a speaker is
// persisted per guild and that re-enabling clears it.
func TestYAMLStore_SpeakerEnabledPersisted(t *testing.T) {
	s := newTestStore(t)

	if !s.IsSpeakerEnabled(guild1, user1) {
		t.Error("speakers must be enabled unless explicitly disabled")
	}

	s.BindChannel(guild1, user1, chan1)
	s.SetSpeakerEnabled(guild1, user1, false)
	s.SetSpeakerEnabled(guild2, user2, false)
	s.SetSpeakerEnabled(guild1, user2, false)
	s.SetSpeakerEnabled(guild1, user2, true)

	s2 := reopen(t, s)

	if s2.IsSpeakerEnabled(guild1, user1) {
		t.Error("disabled speaker should be persisted")
	}
	if ch, ok := s2.GetBoundChannel(guild1, user1); !ok || ch != chan1 {
		t.Errorf("disabled speaker's channel = %v,%v; want %v,true", ch, ok, chan1)
	}
	if s2.IsSpeakerEnabled(guild2, user2) {
		t.Error("disabled speaker without a channel should be persisted")
	}
	if _, ok := s2.GetBoundChannel(guild2, user2); ok {
		t.Error("disabled speaker without a channel must not load as bound")
	}
	if !s2.IsSpeakerEnabled(guild1, user2) {
		t.Error("re-enabled speaker should not be persisted as disabled")
	}
	if !s2.IsSpeakerEnabled(guild2, user1) {
		t.Error("disabling a speaker in one guild must not disable it in another")
	}
}

// TestYAMLStore_PersistenceUnbind verifies that unbinds are persisted too.
func TestYAMLStore_PersistenceUnbind(t *testing.T) {
	s := newTestStore(t)

	s.BindChannel(guild1, user1, chan1)
	s.BindChannel(guild1, user2, chan2)
	s.UnbindChannel(guild1, user1)

	s2 := reopen(t, s)

	if _, ok := s2.GetBoundChannel(guild1, user1); ok {
		t.Error("unbound channel should not be persisted")
	}
	if _, ok := s2.GetBoundChannel(guild1, user2); !ok {
		t.Error("surviving channel binding should be persisted")
	}
}

// TestYAMLStore_MultiGuildPersistence verifies multiple guilds round-trip cleanly.
func TestYAMLStore_MultiGuildPersistence(t *testing.T) {
	s := newTestStore(t)

	s.BindChannel(guild1, user1, chan1)
	s.BindChannel(guild2, user2, chan2)
	s.BindRole(guild1, RoleTypeCaller, role1)
	s.BindRole(guild2, RoleTypeManager, role2)

	s2 := reopen(t, s)

	if got, _ := s2.GetBoundChannel(guild1, user1); got != chan1 {
		t.Errorf("guild1 channel: got %v, want %v", got, chan1)
	}
	if got, _ := s2.GetBoundChannel(guild2, user2); got != chan2 {
		t.Errorf("guild2 channel: got %v, want %v", got, chan2)
	}
	if got, _ := s2.GetBoundRole(guild1, RoleTypeCaller); got != role1 {
		t.Errorf("guild1 role: got %v, want %v", got, role1)
	}
	if got, _ := s2.GetBoundRole(guild2, RoleTypeManager); got != role2 {
		t.Errorf("guild2 role: got %v, want %v", got, role2)
	}
}

// TestYAMLStore_AtomicWrite verifies the file is never partially written by
// checking it is valid YAML immediately after Close.
func TestYAMLStore_AtomicWrite(t *testing.T) {
	s := newTestStore(t)
	path := s.path

	for i := range 50 {
		s.BindChannel(guild1, snowflake.ID(i+1), chan1)
	}
	s.Close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file after close: %v", err)
	}
	if err := unmarshalYAML(data); err != nil {
		t.Errorf("file is not valid YAML after close: %v", err)
	}
}

// TestYAMLStore_DebounceFlush verifies the debounce timer flushes to disk
// without an explicit Close.
func TestYAMLStore_DebounceFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "debounce.yaml")
		s, err := NewYAMLStore(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		var writes atomic.Int32
		s.mu.Lock()
		s.writeFile = func(path string, data []byte) error {
			writes.Add(1)
			return writeFileAtomic(path, data)
		}
		s.mu.Unlock()

		s.BindChannel(guild1, user1, chan1)
		time.Sleep(saveDebounce / 2)
		s.BindChannel(guild1, user2, chan1)

		time.Sleep(saveDebounce - time.Nanosecond)
		synctest.Wait()
		if n := writes.Load(); n != 0 {
			t.Fatalf("flushed %d time(s) before the store was quiet for %v", n, saveDebounce)
		}

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if n := writes.Load(); n != 1 {
			t.Fatalf("flushed %d time(s) once quiet for %v, want both changes in one write", n, saveDebounce)
		}

		// Read the file directly: a second YAMLStore would start its own
		// flush loop and write the file on Close.
		probe := &YAMLStore{
			path:       path,
			channels:   make(map[botKey]snowflake.ID),
			roles:      make(map[roleKey]snowflake.ID),
			relayCodes: make(map[snowflake.ID]string),
			locales:    make(map[snowflake.ID]string),
			disabled:   make(map[botKey]struct{}),
		}
		if err := probe.load(); err != nil {
			t.Fatalf("load flushed file: %v", err)
		}
		for _, userID := range []snowflake.ID{user1, user2} {
			if _, ok := probe.GetBoundChannel(guild1, userID); !ok {
				t.Errorf("binding of %d missing from the debounced flush", userID)
			}
		}
	})
}

// unmarshalYAML validates data by loading it through a temporary YAMLStore.
func unmarshalYAML(data []byte) error {
	tmp, err := os.CreateTemp("", "*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	tmp.Close()
	ts := &YAMLStore{
		path:       tmp.Name(),
		channels:   make(map[botKey]snowflake.ID),
		roles:      make(map[roleKey]snowflake.ID),
		relayCodes: make(map[snowflake.ID]string),
		locales:    make(map[snowflake.ID]string),
		disabled:   make(map[botKey]struct{}),
		dirtyCh:    make(chan struct{}, 1),
		done:       make(chan struct{}),
		flushed:    make(chan struct{}),
	}
	return ts.load()
}

func TestSyncDir(t *testing.T) {
	if err := syncDir(t.TempDir()); err != nil {
		t.Errorf("syncDir on a real directory = %v", err)
	}
	if err := syncDir(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("syncDir on a missing directory must fail")
	}
}

func TestYAMLStore_PriorityModeDefault(t *testing.T) {
	s := newTestStore(t)

	if s.PriorityModeDefault(guild1) {
		t.Fatal("priority mode default is on for a guild that never set it")
	}
	s.SetPriorityModeDefault(guild1, true)
	if !s.PriorityModeDefault(guild1) || s.PriorityModeDefault(guild2) {
		t.Fatal("priority mode default not set for guild1 only")
	}

	s2 := reopen(t, s)
	if !s2.PriorityModeDefault(guild1) {
		t.Fatal("priority mode default not persisted")
	}

	s2.SetPriorityModeDefault(guild1, false)
	s3 := reopen(t, s2)
	if s3.PriorityModeDefault(guild1) {
		t.Fatal("priority mode default still on after being switched off")
	}
	data, err := os.ReadFile(s3.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "priority_mode") {
		t.Errorf("an off default is written to the file; absent must mean off:\n%s", data)
	}
}

func TestYAMLStore_DefaultMode(t *testing.T) {
	s := newTestStore(t)
	s.SetDefaultMode(guild1, "one_many")
	s2 := reopen(t, s)
	if got := s2.DefaultMode(guild1); got != "one_many" {
		t.Fatalf("default mode after reopen = %q, want one_many", got)
	}
	if got := s2.DefaultMode(guild2); got != "" {
		t.Fatalf("default mode leaked to another guild: %q", got)
	}

	s2.SetDefaultMode(guild1, "")
	s3 := reopen(t, s2)
	if got := s3.DefaultMode(guild1); got != "" {
		t.Fatalf("default mode after clearing and reopen = %q", got)
	}
	data, err := os.ReadFile(s3.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "default_mode") {
		t.Errorf("a cleared default mode is written to the file:\n%s", data)
	}
}

func TestYAMLStore_DeleteGuildPersists(t *testing.T) {
	s := newTestStore(t)
	for _, g := range []snowflake.ID{guild1, guild2} {
		s.BindChannel(g, user1, chan1)
		s.BindRole(g, RoleTypeCaller, role1)
		s.BindRole(g, RoleTypeManager, role2)
		s.GetOrCreateAllyCode(g)
		s.BindLocale(g, "ru")
		s.SetSpeakerEnabled(g, user1, false)
		s.SetPriorityModeDefault(g, true)
	}

	s.DeleteGuild(guild1)
	s2 := reopen(t, s)

	if got := setupFields(s2, guild1); len(got) > 0 {
		t.Errorf("deleted guild still on disk: %v", got)
	}
	if got := setupFields(s2, guild2); len(got) != 7 {
		t.Errorf("other guild after the delete = %v, want all 7 fields", got)
	}
}

func setupFields(s Store, guildID snowflake.ID) []string {
	var kept []string
	if _, ok := s.GetBoundChannel(guildID, user1); ok {
		kept = append(kept, "channel")
	}
	if _, ok := s.GetBoundRole(guildID, RoleTypeCaller); ok {
		kept = append(kept, "caller role")
	}
	if _, ok := s.GetBoundRole(guildID, RoleTypeManager); ok {
		kept = append(kept, "manager role")
	}
	if _, ok := s.GetAllyCode(guildID); ok {
		kept = append(kept, "relay code")
	}
	if _, ok := s.GetLocale(guildID); ok {
		kept = append(kept, "locale")
	}
	if !s.IsSpeakerEnabled(guildID, user1) {
		kept = append(kept, "speaker disabled")
	}
	if s.PriorityModeDefault(guildID) {
		kept = append(kept, "priority default")
	}
	return kept
}
