// Package secrets stores bounded secrets in the standard age v1 format. Only
// native X25519 keys are accepted; no plugin, SSH or passphrase dispatch occurs.
package secrets

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"filippo.io/age"

	"ur-backupos/internal/privatefs"
)

const (
	MaxPlaintext  = 16 << 10
	MaxCiphertext = 32 << 10
)

func Seal(plaintext []byte, recipient string) ([]byte, error) {
	reject := errors.New("secret encryption rejected")
	if len(plaintext) == 0 || len(plaintext) > MaxPlaintext || len(recipient) > 128 {
		return nil, reject
	}
	key, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		return nil, reject
	}
	var output bytes.Buffer
	writer, err := age.Encrypt(&output, key)
	if err != nil {
		return nil, reject
	}
	if _, err = writer.Write(plaintext); err != nil {
		return nil, reject
	}
	if err = writer.Close(); err != nil || output.Len() > MaxCiphertext {
		return nil, reject
	}
	return output.Bytes(), nil
}

func Unseal(ciphertext []byte, identity string) ([]byte, error) {
	reject := errors.New("secret decryption rejected")
	if len(ciphertext) == 0 || len(ciphertext) > MaxCiphertext || len(identity) > 128 {
		return nil, reject
	}
	key, err := age.ParseX25519Identity(identity)
	if err != nil {
		return nil, reject
	}
	reader, err := age.Decrypt(bytes.NewReader(ciphertext), key)
	if err != nil {
		return nil, reject
	}
	// Decrypt authenticates individual chunks while reading. Never return a prefix
	// before final EOF: truncation or a corrupt final chunk must yield no secret.
	plaintext, err := io.ReadAll(io.LimitReader(reader, MaxPlaintext+1))
	if err != nil || len(plaintext) == 0 || len(plaintext) > MaxPlaintext {
		return nil, reject
	}
	return plaintext, nil
}

func InitializeIdentity(destination string) error {
	key, err := age.GenerateX25519Identity()
	if err != nil {
		return errors.New("generate secret identity")
	}
	return privatefs.CreateBundle(destination, "age-identity-v1", map[string][]byte{"identity.txt": []byte(key.String() + "\n"), "recipient.txt": []byte(key.Recipient().String() + "\n")})
}

func ReadRecipient(path string) (string, error) {
	data, err := privatefs.ReadPrivate(path, 128)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(string(data))
	if _, err = age.ParseX25519Recipient(text); err != nil {
		return "", errors.New("recipient file rejected")
	}
	return text, nil
}

func ReadIdentity(path string) (string, error) {
	data, err := privatefs.ReadPrivate(path, 128)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(string(data))
	if _, err = age.ParseX25519Identity(text); err != nil {
		return "", errors.New("identity file rejected")
	}
	return text, nil
}
