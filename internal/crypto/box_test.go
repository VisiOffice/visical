package crypto

import (
	"bytes"
	"strings"
	"testing"
)

func TestBoxEncryptDecrypt(t *testing.T) {
	box, err := NewRandomBox()
	if err != nil {
		t.Fatalf("NewRandomBox: %v", err)
	}
	secret := []byte(`{"access_token":"ya29.secret","refresh_token":"1//refresh"}`)
	enc, err := box.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if strings.Contains(enc, "ya29.secret") || strings.Contains(enc, "refresh") {
		t.Fatalf("plaintext leaked into ciphertext")
	}
	dec, err := box.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if !bytes.Equal(dec, secret) {
		t.Fatalf("roundtrip mismatch: got %q", dec)
	}

	// Wrong key fails authentication.
	other, _ := NewRandomBox()
	if _, err := other.Decrypt(enc); err == nil {
		t.Fatalf("expected decryption with wrong key to fail")
	}
}
