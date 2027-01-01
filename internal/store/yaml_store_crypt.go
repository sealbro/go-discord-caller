package store

import (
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
		if key == nil {
			key = []byte{}
		}
		sealer, err := NewSealer(key, encryptedHeader)
		if err != nil {
			return fmt.Errorf("yaml store: %w", err)
		}
		s.sealer = sealer
		return nil
	}
}

func isEncrypted(data []byte) bool {
	return IsSealed(data, encryptedHeader)
}

func (s *YAMLStore) seal(plain []byte) ([]byte, error) {
	out, err := s.sealer.Seal(plain)
	if err != nil {
		return nil, fmt.Errorf("yaml store: %w", err)
	}
	return out, nil
}

func (s *YAMLStore) open(data []byte) ([]byte, error) {
	plain, err := s.sealer.Open(data)
	if err != nil {
		return nil, fmt.Errorf("yaml store: %w", err)
	}
	return plain, nil
}
