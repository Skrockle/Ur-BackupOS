package sysupdate

import (
	"crypto"
	"crypto/ed25519"
	"errors"
	"slices"
	"time"

	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

const (
	rootLifetime = 5 * 365 * 24 * time.Hour
	// An uploaded file may be used weeks after its release.
	packageLifetime = 180 * 24 * time.Hour
	maxRoot         = 64 << 10
)

// The release key holds every role below the root. Separate online keys would
// only help a server that signs by itself, and there is none.
var releaseRoles = []string{metadata.TARGETS, metadata.SNAPSHOT, metadata.TIMESTAMP}

// Trust is the public root and the two private keys. It is returned only to the
// offline release tool.
type Trust struct {
	Root       []byte
	RootKey    ed25519.PrivateKey
	ReleaseKey ed25519.PrivateKey
}

// NewTrust creates the first root and both keys.
func NewTrust(now time.Time) (Trust, error) {
	_, rootKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		return Trust{}, err
	}
	root := metadata.Root(now.UTC().Add(rootLifetime))
	public, err := metadata.KeyFromPublicKey(rootKey.Public())
	if err != nil {
		return Trust{}, err
	}
	if err = root.Signed.AddKey(public, metadata.ROOT); err != nil {
		return Trust{}, err
	}
	return issue(root, rootKey)
}

// ReplaceReleaseKey issues the next root with a new release key. Packages of the
// old key stop being accepted by every system that has seen the new root.
func ReplaceReleaseKey(current []byte, rootKey ed25519.PrivateKey, now time.Time) (Trust, error) {
	root, err := parseRoot(current)
	if err != nil {
		return Trust{}, err
	}
	for _, role := range releaseRoles {
		for _, id := range slices.Clone(root.Signed.Roles[role].KeyIDs) {
			if err = root.Signed.RevokeKey(id, role); err != nil {
				return Trust{}, err
			}
		}
	}
	root.Signed.Version++
	root.Signed.Expires = now.UTC().Add(rootLifetime).Truncate(time.Second)
	root.ClearSignatures()
	return issue(root, rootKey)
}

func issue(root *metadata.Metadata[metadata.RootType], rootKey ed25519.PrivateKey) (Trust, error) {
	_, releaseKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		return Trust{}, err
	}
	public, err := metadata.KeyFromPublicKey(releaseKey.Public())
	if err != nil {
		return Trust{}, err
	}
	for _, role := range releaseRoles {
		if err = root.Signed.AddKey(public, role); err != nil {
			return Trust{}, err
		}
	}
	if err = sign(root, rootKey); err != nil {
		return Trust{}, err
	}
	if root.VerifyDelegate(metadata.ROOT, root) != nil {
		return Trust{}, errors.New("this is not the root key")
	}
	data, err := root.ToBytes(false)
	if err != nil || len(data) > maxRoot {
		return Trust{}, errParameters
	}
	return Trust{Root: data, RootKey: rootKey, ReleaseKey: releaseKey}, nil
}

func parseRoot(data []byte) (*metadata.Metadata[metadata.RootType], error) {
	if len(data) == 0 || len(data) > maxRoot {
		return nil, ErrNoTrust
	}
	root, err := metadata.Root().FromBytes(data)
	if err != nil || root.VerifyDelegate(metadata.ROOT, root) != nil {
		return nil, ErrNoTrust
	}
	return root, nil
}

// NewestRoot returns the root with the higher version: the one shipped with the
// system or the one a former package brought along. Without a shipped root the
// system trusts nobody.
func NewestRoot(shipped, stored []byte) ([]byte, error) {
	a, err := parseRoot(shipped)
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return shipped, nil
	}
	b, err := parseRoot(stored)
	if err != nil {
		return nil, err
	}
	if b.Signed.Version > a.Signed.Version {
		return stored, nil
	}
	return shipped, nil
}

func sign[T metadata.Roles](value *metadata.Metadata[T], key ed25519.PrivateKey) error {
	if len(key) != ed25519.PrivateKeySize {
		return errParameters
	}
	signer, err := signature.LoadSigner(key, crypto.Hash(0))
	if err != nil {
		return err
	}
	_, err = value.Sign(signer)
	return err
}
