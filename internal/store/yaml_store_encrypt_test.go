package store

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func testKey(fill byte) []byte { return bytes.Repeat([]byte{fill}, 32) }

func openEncrypted(t *testing.T, path string, key []byte) *YAMLStore {
	t.Helper()
	s, err := NewYAMLStore(path, WithEncryptionKey(key))
	if err != nil {
		t.Fatalf("NewYAMLStore with key: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestYAMLStore_EncryptedFileHidesTheSetupAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.yaml")
	s := openEncrypted(t, path, testKey(7))
	s.BindChannel(guild1, user1, chan1)
	s.BindRole(guild1, RoleTypeCaller, role1)
	s.Close()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read store file: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte(encryptedHeader)) {
		t.Fatalf("store file does not start with the encrypted header: %q", raw[:min(len(raw), 40)])
	}
	for _, plain := range []string{"guilds", "guild_id", strconv.FormatUint(uint64(role1), 10)} {
		if bytes.Contains(raw, []byte(plain)) {
			t.Errorf("encrypted store file contains plaintext %q", plain)
		}
	}

	s2 := openEncrypted(t, path, testKey(7))
	if ch, ok := s2.GetBoundChannel(guild1, user1); !ok || ch != chan1 {
		t.Errorf("channel after reload = %v, %v; want %v, true", ch, ok, chan1)
	}
	if r, ok := s2.GetBoundRole(guild1, RoleTypeCaller); !ok || r != role1 {
		t.Errorf("role after reload = %v, %v; want %v, true", r, ok, role1)
	}
}

// The rewrite must not wait for shutdown: Close always writes, so a store
// that only became encrypted on Close would stay plain on disk until the next
// clean stop.
func TestYAMLStore_PlainFileIsRewrittenEncryptedOnceAKeyIsSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "store.yaml")
		plain, err := NewYAMLStore(path)
		if err != nil {
			t.Fatalf("NewYAMLStore: %v", err)
		}
		plain.BindChannel(guild1, user1, chan1)
		plain.Close()

		s := openEncrypted(t, path, testKey(7))
		if ch, ok := s.GetBoundChannel(guild1, user1); !ok || ch != chan1 {
			t.Fatalf("plain file not read with a key set: %v, %v", ch, ok)
		}
		time.Sleep(saveDebounce)
		synctest.Wait()

		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read store file: %v", err)
		}
		if !bytes.HasPrefix(raw, []byte(encryptedHeader)) {
			t.Fatalf("plain store still plain %v after opening with a key: %q", saveDebounce, raw[:min(len(raw), 40)])
		}
	})
}

func TestYAMLStore_EncryptedFileRefusesToOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.yaml")
	s := openEncrypted(t, path, testKey(7))
	s.BindChannel(guild1, user1, chan1)
	s.Close()

	tests := []struct {
		name string
		opts []Option
		want string
	}{
		{"without a key", nil, "STORE_ENCRYPTION_KEY"},
		{"with another key", []Option{WithEncryptionKey(testKey(8))}, "decrypt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := NewYAMLStore(path, tt.opts...)
			if err == nil {
				s.Close()
				t.Fatal("opened an encrypted store it cannot read; a later save would overwrite the setup")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestYAMLStore_RejectsAKeyOfTheWrongLength(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.yaml")
	s, err := NewYAMLStore(path, WithEncryptionKey(make([]byte, 16)))
	if err == nil {
		s.Close()
		t.Fatal("accepted a 16-byte key; AES-256 needs 32")
	}
}
