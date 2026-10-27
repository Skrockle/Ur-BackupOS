package secrets

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"filippo.io/age"
)

func TestAuthenticatedRoundTrip(t *testing.T) {
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	marker := []byte("synthetic-secret-marker")
	encrypted, err := Seal(marker, key.Recipient().String())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encrypted, marker) || bytes.Contains(encrypted, []byte(key.String())) {
		t.Fatal("plaintext in ciphertext")
	}
	got, err := Unseal(encrypted, key.String())
	if err != nil || !bytes.Equal(got, marker) {
		t.Fatal("round trip", err)
	}
	// Verify interoperability with the upstream reader, independently of our wrapper.
	r, err := age.Decrypt(bytes.NewReader(encrypted), key)
	if err != nil {
		t.Fatal(err)
	}
	native, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(native, marker) {
		t.Fatal("standard age format", err)
	}
	broken := bytes.Clone(encrypted)
	broken[len(broken)-1] ^= 1
	for _, input := range [][]byte{broken, encrypted[:len(encrypted)-1], encrypted[:len(encrypted)/2], append(bytes.Clone(encrypted), 1), bytes.Repeat([]byte("x"), MaxCiphertext+1)} {
		got, err := Unseal(input, key.String())
		if err == nil || got != nil {
			t.Fatal("unauthenticated output")
		}
	}
	if got, err := Unseal(encrypted, other.String()); err == nil || got != nil {
		t.Fatal("wrong identity")
	}
	for _, invalid := range []string{"bad", key.String(), strings.Repeat("x", 1024)} {
		if _, err := Seal(marker, invalid); err == nil {
			t.Fatal("invalid recipient")
		}
	}
	if _, err := Seal(bytes.Repeat([]byte("x"), MaxPlaintext+1), key.Recipient().String()); err == nil {
		t.Fatal("oversized plaintext")
	}
	// Parser errors must never quote a supplied key/marker.
	if _, err := Unseal(encrypted, string(marker)); err == nil || strings.Contains(err.Error(), string(marker)) {
		t.Fatal("unsafe error")
	}
}
