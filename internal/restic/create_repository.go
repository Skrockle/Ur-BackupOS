package restic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// maxRepositoryPrefixes bounds the interrupted attempts in one bucket.
const maxRepositoryPrefixes = 5

// ErrRepositoryExists reports a repository the stored password cannot open.
var ErrRepositoryExists = errors.New("bucket holds a repository with another password")

// CreatedRepository names the usable repository of one new bucket.
type CreatedRepository struct {
	Prefix, NativeRepositoryID, NativeConfigSHA256 string
}

type repositoryInitializer struct {
	inspect  func(prefix string) (config []byte, used bool, err error)
	create   func(prefix string) error
	identity func(prefix string) (string, error)
}

// CreateObjectRepository creates the encrypted repository of one prepared
// source and may be repeated at any time. The password must already be in the
// vault, so a crash never leaves data nobody can open. The engine refuses a
// prefix with a key but no configuration, and object lock keeps that key:
// an interrupted attempt is left alone and the next prefix is used.
func CreateObjectRepository(ctx context.Context, store *state.Store, binary, runtimeDirectory, vaultIdentity string, b Binding) (CreatedRepository, error) {
	none := CreatedRepository{}
	b.Prefix, b.RepositoryKind = "r1", "s3"
	if store == nil || !validS3Binding(b) {
		return none, ErrUnavailable
	}
	root, guard, err := openAgentCompletionRuntime(Config{RuntimeDirectory: runtimeDirectory})
	if err != nil {
		return none, ErrUnavailable
	}
	defer root.Close()
	defer guard.Close()
	e, err := openEngine(binary, runtimeDirectory, guard)
	if err != nil {
		return none, err
	}
	defer e.binary.Close()
	use := func(ref state.VaultReference, consume func(io.Reader) error) error {
		return store.UseOwnerSecret(ctx, ref, vaultIdentity, consume)
	}
	creds, err := readS3Credentials(b, use)
	if err != nil {
		return none, err
	}
	defer clear(creds.AccessKey)
	defer clear(creds.SecretKey)
	var password []byte
	defer func() { clear(password) }()
	if err = use(b.Password, func(r io.Reader) (err error) {
		password, err = io.ReadAll(io.LimitReader(r, 1025))
		return err
	}); err != nil {
		return none, ErrUnavailable
	}
	at := func(prefix string) Binding { b := b; b.Prefix = prefix; return b }
	return createRepository(repositoryInitializer{
		inspect: func(prefix string) ([]byte, bool, error) {
			repository, err := openObjectRepository(at(prefix), creds)
			if err != nil {
				return nil, false, err
			}
			defer repository.Close()
			return repository.Inspect(ctx)
		},
		create: func(prefix string) error {
			_, err := e.invoke(ctx, at(prefix), password, creds, time.Time{}, "init", "--repository-version", "2")
			return err
		},
		identity: func(prefix string) (string, error) {
			result, err := e.invoke(ctx, at(prefix), password, creds, time.Time{}, "cat", "config")
			if err != nil {
				// Exit 12 is the engine's answer to a wrong password.
				if result.Exit == 12 {
					return "", ErrRepositoryExists
				}
				return "", err
			}
			var c struct {
				ID      string `json:"id"`
				Version int    `json:"version"`
			}
			if strictjson.ValidateFields(result.Stdout) != nil || json.Unmarshal(result.Stdout, &c) != nil || !digestID(c.ID) || c.Version != 2 {
				return "", ErrProtocol
			}
			return c.ID, nil
		},
	})
}

func createRepository(i repositoryInitializer) (CreatedRepository, error) {
	for n := 1; n <= maxRepositoryPrefixes; n++ {
		prefix := fmt.Sprintf("r%d", n)
		config, used, err := i.inspect(prefix)
		if err != nil {
			return CreatedRepository{}, err
		}
		if config == nil && !used {
			// The storage decides, not the exit code: a lost answer after the
			// last write is a finished repository.
			createErr := i.create(prefix)
			if config, _, err = i.inspect(prefix); err != nil {
				return CreatedRepository{}, err
			}
			if config == nil {
				return CreatedRepository{}, errors.Join(ErrEngine, createErr)
			}
		}
		if config == nil {
			continue
		}
		id, err := i.identity(prefix)
		if err != nil {
			return CreatedRepository{}, err
		}
		sum := sha256.Sum256(config)
		return CreatedRepository{Prefix: prefix, NativeRepositoryID: id, NativeConfigSHA256: hex.EncodeToString(sum[:])}, nil
	}
	return CreatedRepository{}, errors.New("too many interrupted repositories in the bucket")
}
