// Package nativeexec shares the pinned native process and descriptor boundary.
// Callers are trusted internal engine owners with fixed commands and flags.
package nativeexec

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"ur-backupos/internal/privatefs"
)

var ErrUnavailable = errors.New("qualified native process unavailable")

// OpenBinary retains the checked read-only executable, preventing path swaps.
// The expected digest must come from the trusted versioned backend profile.
func OpenBinary(path, expected string) (*os.File, error) {
	f, e := privatefs.OpenPrivate(path, 64<<20)
	if e != nil {
		return nil, ErrUnavailable
	}
	if VerifyBinary(f, expected) != nil {
		f.Close()
		return nil, ErrUnavailable
	}
	return f, nil
}

// VerifyBinary checks a held read-only program without changing its shared
// descriptor offset. The digest comes only from a trusted build profile.
func VerifyBinary(f *os.File, expected string) error {
	if !Supported() || f == nil || len(expected) != 64 || !readOnlyBinary(f) {
		return ErrUnavailable
	}
	decoded, e := hex.DecodeString(expected)
	if e != nil || hex.EncodeToString(decoded) != expected {
		return ErrUnavailable
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || !privatefs.PrivateOwned(info) || info.Size() > 64<<20 || info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return ErrUnavailable
	}
	digest := sha256.New()
	n, e := io.Copy(digest, io.NewSectionReader(f, 0, 64<<20+1))
	if e != nil || n > 64<<20 || hex.EncodeToString(digest.Sum(nil)) != expected {
		return ErrUnavailable
	}
	return nil
}
