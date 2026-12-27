package state

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
)

// EnsureVault prepares the vault with its own key bundle in keyDir (#33). It
// may be repeated after any interruption: an existing key is used and never
// replaced, and a vault that already exists must belong to exactly this key.
// An initialized vault without its key is an error, because a new key could
// not read what the vault holds.
func (s *Store) EnsureVault(ctx context.Context, c VaultCaller, keyDir string) error {
	reject := func(what string) error { return errors.New("vault setup rejected: " + what) }
	var recipient string
	var pending int
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT recipient,recovery_pending FROM vault_config WHERE id=1").Scan(&recipient, &pending)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return reject("vault state unreadable")
	}
	if pending != 0 {
		return reject("vault recovery is not finished")
	}
	_, statErr := os.Lstat(keyDir)
	if errors.Is(statErr, os.ErrNotExist) && recipient == "" {
		if err = createVaultKey(keyDir); err != nil {
			return reject("vault key not created")
		}
	} else if statErr != nil {
		return reject("vault key unavailable")
	}
	bundle, err := privatefs.ReadBundle(keyDir, "age-identity-v1", []string{"identity.txt", "recipient.txt"})
	if err != nil {
		return reject("vault key incomplete or not private")
	}
	defer clear(bundle["identity.txt"])
	identity, err := age.ParseX25519Identity(strings.TrimSpace(string(bundle["identity.txt"])))
	if err != nil {
		return reject("vault key unreadable")
	}
	public := identity.Recipient().String()
	if strings.TrimSpace(string(bundle["recipient.txt"])) != public {
		return reject("vault key files do not belong together")
	}
	if recipient != "" {
		if recipient != public {
			return reject("vault belongs to another key")
		}
		return nil
	}
	return s.InitializeVault(ctx, c, filepath.Join(keyDir, "recipient.txt"))
}

// createVaultKey builds the bundle beside its final place and renames it, so
// keyDir never holds half a key. A leftover beside it was never in use: the
// vault is initialized only from keyDir.
func createVaultKey(keyDir string) error {
	work := keyDir + ".new"
	if err := os.RemoveAll(work); err != nil {
		return err
	}
	if err := secrets.InitializeIdentity(work); err != nil {
		return err
	}
	if err := os.Rename(work, keyDir); err != nil {
		return err
	}
	return privatefs.SyncDirectory(filepath.Dir(keyDir))
}
