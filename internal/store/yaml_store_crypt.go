package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

// encryptedHeader starts every encrypted store file, so a file written before
// a key was set is still read as plain YAML and rewritten encrypted.
const encryptedHeader = "gdc-store-v1:aes-256-gcm\n"

// Option configures a YAMLStore.
type Option func(*YAMLStore) error

// WithEncryptionKey makes the store encrypt its file at rest with AES-256-GCM.
// The key must be 32 bytes.
func WithEncryptionKey(key []byte) Option {
	return func(s *YAMLStore) error {
		if len(key) != 32 {
			return fmt.Errorf("yaml store: encryption key is %d bytes, want 32", len(key))
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return fmt.Errorf("yaml store: encryption key: %w", err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return fmt.Errorf("yaml store: encryption key: %w", err)
		}
		s.aead = aead
		return nil
	}
}

func isEncrypted(data []byte) bool {
	return bytes.HasPrefix(data, []byte(encryptedHeader))
}

func (s *YAMLStore) seal(plain []byte) ([]byte, error) {
	if s.aead == nil {
		return plain, nil
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("yaml store: nonce: %w", err)
	}
	out := append([]byte(encryptedHeader), nonce...)
	return s.aead.Seal(out, nonce, plain, []byte(encryptedHeader)), nil
}

func (s *YAMLStore) open(data []byte) ([]byte, error) {
	if s.aead == nil {
		return nil, errors.New("yaml store: the store file is encrypted, set STORE_ENCRYPTION_KEY to read it")
	}
	body := data[len(encryptedHeader):]
	if len(body) < s.aead.NonceSize() {
		return nil, errors.New("yaml store: encrypted store file is truncated")
	}
	nonce, sealed := body[:s.aead.NonceSize()], body[s.aead.NonceSize():]
	plain, err := s.aead.Open(nil, nonce, sealed, []byte(encryptedHeader))
	if err != nil {
		return nil, fmt.Errorf("yaml store: cannot decrypt the store file, wrong STORE_ENCRYPTION_KEY? %w", err)
	}
	return plain, nil
}
