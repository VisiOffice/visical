package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const prefixV1 = "v1:"

// Box performs authenticated AES-256-GCM encryption for secrets at rest (such as OAuth tokens).
type Box struct {
	aead cipher.AEAD
}

// NewBox constructs a Box from a 32-byte key (raw 64-char hex, base64, or derived via SHA-256 for dev passphrases).
func NewBox(keyMaterial string) (*Box, error) {
	if keyMaterial == "" {
		return nil, errors.New("encryption key is required")
	}
	var key []byte
	if len(keyMaterial) == 64 {
		if b, err := hex.DecodeString(keyMaterial); err == nil && len(b) == 32 {
			key = b
		}
	}
	if key == nil {
		if b, err := base64.StdEncoding.DecodeString(keyMaterial); err == nil && len(b) == 32 {
			key = b
		}
	}
	if key == nil {
		sum := sha256.Sum256([]byte(keyMaterial))
		key = sum[:]
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// NewRandomBox creates an ephemeral key Box (useful for tests or dev when no key is configured).
func NewRandomBox() (*Box, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	return NewBox(hex.EncodeToString(raw[:]))
}

func (b *Box) Encrypt(plaintext []byte) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, plaintext, nil)
	return prefixV1 + base64.StdEncoding.EncodeToString(ct), nil
}

func (b *Box) Decrypt(encoded string) ([]byte, error) {
	if !strings.HasPrefix(encoded, prefixV1) {
		return nil, errors.New("unsupported ciphertext format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, prefixV1))
	if err != nil {
		return nil, fmt.Errorf("decode ciphertext: %w", err)
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns {
		return nil, errors.New("ciphertext too short")
	}
	nonce, ct := raw[:ns], raw[ns:]
	return b.aead.Open(nil, nonce, ct, nil)
}
