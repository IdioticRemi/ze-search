// Package secrets encrypts small values (API keys) at rest with AES-256-GCM.
// The key is derived from ZE_SECRET_KEY; without it, secrets can't be stored.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

const (
	prefix = "v1."
	// ProviderSecretsPurpose authenticates provider secret ciphertexts in none mode.
	ProviderSecretsPurpose = "provider.secrets"
)

// IsSealed reports whether s carries the legacy v1 sealed ciphertext prefix.
func IsSealed(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), prefix)
}

var (
	ErrNoKey     = errors.New("ZE_SECRET_KEY is not set; secrets can't be stored")
	ErrMalformed = errors.New("malformed secret")
	// ErrDecrypt usually means ZE_SECRET_KEY changed since the value was stored.
	ErrDecrypt = errors.New("can't decrypt secret (was ZE_SECRET_KEY changed?)")
)

// Box seals and opens secrets. A nil *Box means encryption is unavailable.
type Box struct {
	aead   cipher.AEAD
	prefix string
}

// MinKeyLen guards against trivially guessable secrets in legacy none mode.
const MinKeyLen = 16

// New derives an AES-256 key from secret (legacy v1 format). Returns (nil, nil)
// for an empty secret so callers can run without encryption (and refuse to store secrets).
func New(secret string) (*Box, error) {
	if secret == "" {
		return nil, nil
	}
	if len(secret) < MinKeyLen {
		return nil, errors.New("ZE_SECRET_KEY must be at least 16 characters (e.g. `openssl rand -base64 32`)")
	}
	// The secret is expected to be high-entropy random data, so a plain hash
	// is an adequate KDF; domain-separated to allow other derived keys later.
	key := sha256.Sum256([]byte("ze-search/secrets/v1\x00" + secret))
	return newBoxWithPrefix(key[:], prefix)
}

func newBoxWithPrefix(key []byte, pfx string) (*Box, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead, prefix: pfx}, nil
}

// Seal encrypts plaintext. purpose is authenticated (not encrypted) so a
// ciphertext stored for one field can't be replayed into another.
func (b *Box) Seal(purpose string, plaintext []byte) (string, error) {
	if b == nil {
		return "", ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, plaintext, []byte(purpose))
	return b.prefix + base64.RawURLEncoding.EncodeToString(ct), nil
}

// Open decrypts a value produced by Seal with the same purpose.
func (b *Box) Open(purpose, sealed string) ([]byte, error) {
	if b == nil {
		return nil, ErrNoKey
	}
	raw, ok := strings.CutPrefix(sealed, b.prefix)
	if !ok {
		return nil, ErrMalformed
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(data) < b.aead.NonceSize()+b.aead.Overhead() {
		return nil, ErrMalformed
	}
	n := b.aead.NonceSize()
	pt, err := b.aead.Open(nil, data[:n], data[n:], []byte(purpose))
	if err != nil {
		return nil, ErrDecrypt
	}
	return pt, nil
}
