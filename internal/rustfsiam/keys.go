package rustfsiam

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"ur-backupos/internal/state"
)

// SourceKeys is the S3 key pair of one source on its way from the engine to
// the vault. It never prints or marshals its values.
type SourceKeys struct{ Access, Secret []byte }

func (SourceKeys) String() string               { return "[S3 keys]" }
func (SourceKeys) GoString() string             { return "[S3 keys]" }
func (SourceKeys) MarshalJSON() ([]byte, error) { return nil, errors.New("S3 keys are not marshaled") }

// Clear overwrites both values.
func (k SourceKeys) Clear() {
	clear(k.Access)
	clear(k.Secret)
}

func lowerHex(b []byte) bool {
	for _, c := range b {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

const accessKeyMark = "ubos"

// sourceMark starts every access key of one source, so a user left behind
// without a policy can still be attributed.
func sourceMark(source string) string {
	return accessKeyMark + digestHex(source)[:8]
}

func digestHex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// ValidSourceKeys checks the exact form createUser generates for this source.
func ValidSourceKeys(source string, k SourceKeys) bool {
	return len(k.Access) == 20 && len(k.Secret) == 40 && strings.HasPrefix(string(k.Access), sourceMark(source)) &&
		lowerHex(k.Access[len(accessKeyMark):]) && lowerHex(k.Secret)
}

func randomHex(read func([]byte) (int, error), n int) ([]byte, error) {
	seed := make([]byte, n)
	defer clear(seed)
	if _, err := read(seed); err != nil {
		return nil, err
	}
	return hex.AppendEncode(nil, seed), nil
}

// createUser adds one enabled user with fresh keys, binds it to the policy
// and reads the binding back. It removes the user again when a step fails.
func (p Provisioner) createUser(ctx context.Context, source, policy string) (keys SourceKeys, err error) {
	read := p.Random
	if read == nil {
		read = rand.Read
	}
	suffix, err := randomHex(read, 4)
	if err != nil {
		return SourceKeys{}, ErrProvision
	}
	secret, err := randomHex(read, 20)
	if err != nil {
		return SourceKeys{}, ErrProvision
	}
	access := sourceMark(source) + string(suffix)
	taken, err := p.Admin.UserExists(ctx, access)
	if err != nil || taken {
		clear(secret)
		if err == nil {
			err = step("generated access key already taken")
		}
		return SourceKeys{}, err
	}
	defer func() {
		if err != nil {
			clear(secret)
			keys = SourceKeys{}
			// A lost answer to add-user may still have created the user.
			cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if exists, listErr := p.Admin.UserExists(cleanup, access); listErr != nil {
				err = errors.Join(err, listErr)
			} else if exists {
				err = errors.Join(err, p.Admin.RemoveUser(cleanup, access))
			}
		}
	}()
	if err = p.Admin.AddUser(ctx, access, secret); err != nil {
		return SourceKeys{}, err
	}
	if err = p.Admin.AttachPolicy(ctx, access, policy); err != nil {
		return SourceKeys{}, err
	}
	bound, err := p.Admin.UserPolicy(ctx, access)
	if err != nil {
		return SourceKeys{}, err
	}
	if bound != policy {
		err = step("engine reports a different policy for the new user")
		return SourceKeys{}, err
	}
	return SourceKeys{Access: []byte(access), Secret: secret}, nil
}

// KeyReferences are the vault references of one source's key pair.
type KeyReferences struct{ Access, Secret state.VaultReference }

// SourceKeyReferences returns the stored key pair of a source. The secret key
// is written last and only once, so its presence proves that the current
// access key belongs to it; a lone access key is an interrupted attempt.
func SourceKeyReferences(ctx context.Context, store Store, caller state.VaultCaller, source, repository string) (refs KeyReferences, complete bool, err error) {
	vault, err := store.ListVault(ctx, caller)
	if err != nil {
		return refs, false, step("vault unavailable")
	}
	for _, s := range vault {
		// The vault keeps one key set per target, so a target serves one source.
		if s.RepositoryID == repository && s.SourceID != source {
			return KeyReferences{}, false, step("target already belongs to another source")
		}
		var ref *state.VaultReference
		purpose := ""
		switch s.ID {
		case AccessKeySecretID(source):
			ref, purpose = &refs.Access, "s3-access-key"
		case SecretKeySecretID(source):
			ref, purpose = &refs.Secret, "s3-secret-key"
		default:
			continue
		}
		if s.SourceID != source || s.RepositoryID != repository || s.Purpose != purpose || s.Version < 1 {
			return KeyReferences{}, false, step("vault holds foreign keys under the names of this source")
		}
		*ref = state.VaultReference{ID: s.ID, Version: s.Version}
	}
	if refs.Secret.Version > 1 || refs.Secret.Version == 1 && refs.Access.Version < 1 {
		return KeyReferences{}, false, step("vault holds an inconsistent key pair for this source")
	}
	return refs, refs.Secret.Version == 1, nil
}

// StoreSourceKeys is the vault part of provisioning: access key first, secret
// key last. It never replaces a complete pair; after an interruption it stores
// the access key again as the next version.
func StoreSourceKeys(ctx context.Context, store Store, caller state.VaultCaller, source, repository string, keys SourceKeys) (KeyReferences, error) {
	if !ValidSourceKeys(source, keys) {
		return KeyReferences{}, step("unexpected key format")
	}
	refs, complete, err := SourceKeyReferences(ctx, store, caller, source, repository)
	if err != nil {
		return KeyReferences{}, err
	}
	if complete {
		return KeyReferences{}, step("source already has S3 keys in the vault")
	}
	ak := state.VaultSecret{ID: AccessKeySecretID(source), SourceID: source, RepositoryID: repository, Purpose: "s3-access-key"}
	sk := state.VaultSecret{ID: SecretKeySecretID(source), SourceID: source, RepositoryID: repository, Purpose: "s3-secret-key"}
	if err = store.PutVaultSecret(ctx, caller, ak, refs.Access.Version, keys.Access); err != nil {
		return KeyReferences{}, step("storing the access key in the vault")
	}
	if err = store.PutVaultSecret(ctx, caller, sk, 0, keys.Secret); err != nil {
		return KeyReferences{}, step("storing the secret key in the vault")
	}
	return KeyReferences{Access: state.VaultReference{ID: ak.ID, Version: refs.Access.Version + 1}, Secret: state.VaultReference{ID: sk.ID, Version: 1}}, nil
}
