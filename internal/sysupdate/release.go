// Package sysupdate defines the signed update package of the appliance: which
// release it carries, who may sign it and which installed system may take it.
//
// TUF supplies the signature protocol. The offline root key names the release
// key and can replace it; the release key signs packages. The package knows no
// devices, starts nothing and holds no private key on the appliance.
package sysupdate

import (
	"encoding/hex"
	"errors"
	"regexp"
)

// Release describes one system version. All fields are signed.
type Release struct {
	Schema  int    `json:"schema"`
	Product string `json:"product"`
	// Version orders releases; Name is what people see.
	Version int64  `json:"version"`
	Name    string `json:"name"`
	Commit  string `json:"commit"`
	// MinimumVersion is the oldest installed version that may be updated.
	MinimumVersion int64 `json:"minimum_version"`
	StateSchema    int   `json:"state_schema"`
	// Restic and RustFS are the SHA-256 of the engine programs.
	Restic string `json:"restic"`
	RustFS string `json:"rustfs"`
	// Manifest is the digest of the slot manifest, Unpacked its total size.
	Manifest string `json:"manifest"`
	Unpacked int64  `json:"unpacked"`
}

const (
	product = "urbackupos-appliance"
	// MaxUnpacked leaves room for the file system in a slot of 4 GiB.
	MaxUnpacked = 3600 << 20
	// MaxArchive bounds the compressed slot, MaxPackage the uploaded file.
	MaxArchive = 2 << 30
	MaxPackage = MaxArchive + 4<<20
)

var (
	namePattern   = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,4}){1,2}$`)
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func (r Release) valid() bool {
	return r.Schema == 1 && r.Product == product && r.Version > 0 && r.MinimumVersion > 0 && r.MinimumVersion <= r.Version &&
		namePattern.MatchString(r.Name) && commitPattern.MatchString(r.Commit) && r.StateSchema > 0 &&
		validDigest(r.Restic) && validDigest(r.RustFS) && validDigest(r.Manifest) && r.Unpacked > 0 && r.Unpacked <= MaxUnpacked
}

func validDigest(s string) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == s
}

// Installed is what the running, confirmed system knows about itself.
type Installed struct {
	Version     int64
	StateSchema int
	Restic      string
	RustFS      string
}

// Reasons why a genuine package does not fit the installed system.
var (
	ErrNotNewer   = errors.New("this version is not newer than the installed one")
	ErrTooOld     = errors.New("the installed version is too old for this update")
	ErrSchema     = errors.New("the update has an older state schema")
	ErrRestic     = errors.New("the update changes the restic version")
	ErrRustFS     = errors.New("the update changes the RustFS version")
	ErrPackage    = errors.New("the update package is damaged or incomplete")
	ErrSignature  = errors.New("the update package is not signed by a trusted key")
	ErrExpired    = errors.New("the update package has expired")
	ErrNoTrust    = errors.New("this system trusts no release key")
	errParameters = errors.New("invalid release parameters")
)

// Accept decides before anything is written. Changed engines are refused until
// existing runtimes and pools have a checked transition; otherwise the new
// system would refuse their plans, or the old one could no longer read the pool
// after a rollback.
func (r Release) Accept(have Installed) error {
	switch {
	case r.Version <= have.Version:
		return ErrNotNewer
	case have.Version < r.MinimumVersion:
		return ErrTooOld
	case r.StateSchema < have.StateSchema:
		return ErrSchema
	case r.Restic != have.Restic:
		return ErrRestic
	case r.RustFS != have.RustFS:
		return ErrRustFS
	}
	return nil
}
