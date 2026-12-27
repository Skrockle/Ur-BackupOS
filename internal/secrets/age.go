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
	return seal(plaintext, recipient, MaxPlaintext, MaxCiphertext)
}

const MaxRecoveryPlaintext = 242 << 20
const MaxRecoveryCiphertext = 243 << 20

// Recovery uses a separately bounded standard tar payload. Ordinary secret and
// PKI limits remain unchanged; these larger limits are for explicit local CLI.
func SealRecovery(plaintext []byte, recipient string) ([]byte, error) {
	return seal(plaintext, recipient, MaxRecoveryPlaintext, MaxRecoveryCiphertext)
}
func UnsealRecovery(ciphertext []byte, identity string) ([]byte, error) {
	return unseal(ciphertext, identity, MaxRecoveryPlaintext, MaxRecoveryCiphertext)
}

// Large bundles (LUKS header backups of a whole disk pool: 16 MiB of
// effectively random data per disk) use their own bound. It is deliberately
// finite, to keep the in-memory handling predictable.
const MaxBundlePlaintext = 256 << 20
const MaxBundleCiphertext = 257 << 20

func SealBundle(plaintext []byte, recipient string) ([]byte, error) {
	return seal(plaintext, recipient, MaxBundlePlaintext, MaxBundleCiphertext)
}
func UnsealBundle(ciphertext []byte, identity string) ([]byte, error) {
	return unseal(ciphertext, identity, MaxBundlePlaintext, MaxBundleCiphertext)
}

func seal(plaintext []byte, recipient string, maxPlain, maxCipher int) ([]byte, error) {
	reject := errors.New("secret encryption rejected")
	if len(plaintext) == 0 || len(plaintext) > maxPlain || len(recipient) > 128 {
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
	if err = writer.Close(); err != nil || output.Len() > maxCipher {
		return nil, reject
	}
	return output.Bytes(), nil
}

func Unseal(ciphertext []byte, identity string) ([]byte, error) {
	return unseal(ciphertext, identity, MaxPlaintext, MaxCiphertext)
}

func unseal(ciphertext []byte, identity string, maxPlain, maxCipher int) ([]byte, error) {
	reject := errors.New("secret decryption rejected")
	if len(ciphertext) == 0 || len(ciphertext) > maxCipher || len(identity) > 128 {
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
	plaintext, err := io.ReadAll(io.LimitReader(reader, int64(maxPlain)+1))
	if err != nil || len(plaintext) == 0 || len(plaintext) > maxPlain {
		clear(plaintext)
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

// RecipientOf derives the public half of a recovery key, to check a typed key
// against a stored recipient.
func RecipientOf(identity string) (string, error) {
	id, err := age.ParseX25519Identity(identity)
	if err != nil {
		return "", errors.New("invalid recovery key")
	}
	return id.Recipient().String(), nil
}
