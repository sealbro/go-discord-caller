package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

// Sealer encrypts a file's contents at rest with AES-256-GCM. The header
// starts every sealed file and names its format, so a file written before a
// key was set is still read as plain and rewritten sealed.
type Sealer struct {
	aead   cipher.AEAD
	header []byte
}

// NewSealer returns a Sealer for a 32-byte key. A nil key gives a nil Sealer,
// which leaves files plain.
func NewSealer(key []byte, header string) (*Sealer, error) {
	if key == nil {
		return nil, nil
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("encryption key is %d bytes, want 32", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("encryption key: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("encryption key: %w", err)
	}
	return &Sealer{aead: aead, header: []byte(header)}, nil
}

// IsSealed reports whether data starts with header.
func IsSealed(data []byte, header string) bool {
	return bytes.HasPrefix(data, []byte(header))
}

// Seal encrypts plain. A nil Sealer returns it unchanged.
func (s *Sealer) Seal(plain []byte) ([]byte, error) {
	if s == nil {
		return plain, nil
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}
	out := append(append([]byte(nil), s.header...), nonce...)
	return s.aead.Seal(out, nonce, plain, s.header), nil
}

// Open decrypts sealed data.
func (s *Sealer) Open(data []byte) ([]byte, error) {
	if s == nil {
		return nil, errors.New("the file is encrypted, set STORE_ENCRYPTION_KEY to read it")
	}
	body := data[len(s.header):]
	if len(body) < s.aead.NonceSize() {
		return nil, errors.New("encrypted file is truncated")
	}
	nonce, sealed := body[:s.aead.NonceSize()], body[s.aead.NonceSize():]
	plain, err := s.aead.Open(nil, nonce, sealed, s.header)
	if err != nil {
		return nil, fmt.Errorf("cannot decrypt, wrong STORE_ENCRYPTION_KEY? %w", err)
	}
	return plain, nil
}
