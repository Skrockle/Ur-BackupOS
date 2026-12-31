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
	"slices"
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
	// ResticFrom lists older engines whose runtimes this release keeps running.
	ResticFrom []string `json:"restic_from,omitempty"`
	// Manifest is the digest of the slot manifest, Unpacked its total size.
	Manifest string `json:"manifest"`
	Unpacked int64  `json:"unpacked"`
	// Base is set in a small package. It fits this one version only and leaves
	// out the files that version already has.
	Base *Base `json:"base,omitempty"`
}

// Base names the system that a small package builds on.
type Base struct {
	Version  int64  `json:"version"`
	Name     string `json:"name"`
	Commit   string `json:"commit"`
	Manifest string `json:"manifest"`
}

// valid: a stable version never builds on a development build.
func (b Base) valid(r Release) bool {
	return b.Version >= r.MinimumVersion && b.Version < r.Version && numbered(b.Name, b.Version) && b.Name != r.Name && (ChannelOf(b.Name) == Stable || ChannelOf(r.Name) == Dev) && commitPattern.MatchString(b.Commit) && validDigest(b.Manifest)
}

const (
	product = "urbackupos-appliance"
	// MaxUnpacked leaves room for the file system in a slot of 4 GiB.
	MaxUnpacked = 3600 << 20
	// MaxArchive bounds the compressed slot, MaxPackage the uploaded file.
	MaxArchive = 2 << 30
	MaxPackage = MaxArchive + 4<<20
	maxEngines = 8
)

var (
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func (r Release) valid() bool {
	for _, digest := range r.ResticFrom {
		if !validDigest(digest) || digest == r.Restic {
			return false
		}
	}
	if r.Base != nil && !r.Base.valid(r) {
		return false
	}
	return len(r.ResticFrom) <= maxEngines && r.Schema == 1 && r.Product == product && r.Version > 0 && r.MinimumVersion > 0 && r.MinimumVersion <= r.Version &&
		numbered(r.Name, r.Version) && commitPattern.MatchString(r.Commit) && r.StateSchema > 0 &&
		validDigest(r.Restic) && validDigest(r.RustFS) && validDigest(r.Manifest) && r.Unpacked > 0 && r.Unpacked <= MaxUnpacked
}

func validDigest(s string) bool {
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == s
}

// Installed is what the running, confirmed system knows about itself.
type Installed struct {
	Version     int64
	Commit      string
	StateSchema int
	// Channel is the one this system follows; empty means Stable.
	Channel string
	// Manifest is the digest of the running slot, if an update wrote it.
	Manifest string
	Restic   string
	RustFS   string
	// Engines are the restic programs that existing plans were set up with.
	Engines []string
}

// Reasons why a genuine package does not fit the installed system.
var (
	ErrNotNewer   = errors.New("this version is not newer than the installed one")
	ErrTooOld     = errors.New("the installed version is too old for this update")
	ErrSchema     = errors.New("the update has an older state schema")
	ErrRestic     = errors.New("the update does not know the restic version of this system or its plans")
	ErrRustFS     = errors.New("the update changes the RustFS version")
	ErrBase       = errors.New("this small update builds on another version")
	ErrPackage    = errors.New("the update package is damaged or incomplete")
	ErrSignature  = errors.New("the update package is not signed by a trusted key")
	ErrExpired    = errors.New("the update package has expired")
	ErrNoTrust    = errors.New("this system trusts no release key")
	errParameters = errors.New("invalid release parameters")
)

// Accept decides before anything is written. The release has to know every
// restic in use, or it would refuse existing plans. A changed RustFS is refused:
// the old system might no longer read the pool after a rollback.
func (r Release) Accept(have Installed) error {
	switch {
	case ChannelOf(r.Name) == Dev && have.Channel != Dev:
		return ErrChannel
	case !Follows(have.Version, r.Version, have.Channel):
		return ErrNotNewer
	case have.Version < r.MinimumVersion:
		return ErrTooOld
	case r.Base != nil && (have.Version != r.Base.Version || have.Commit != r.Base.Commit || have.Manifest != "" && have.Manifest != r.Base.Manifest):
		return ErrBase
	case r.StateSchema < have.StateSchema:
		return ErrSchema
	case !r.knowsRestic(have.Restic) || slices.ContainsFunc(have.Engines, func(e string) bool { return !r.knowsRestic(e) }):
		return ErrRestic
	case r.RustFS != have.RustFS:
		return ErrRustFS
	}
	return nil
}

func (r Release) knowsRestic(digest string) bool {
	return digest == r.Restic || slices.Contains(r.ResticFrom, digest)
}
