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
	if !Supported() || len(expected) != 64 {
		return nil, ErrUnavailable
	}
	decoded, e := hex.DecodeString(expected)
	if e != nil || hex.EncodeToString(decoded) != expected {
		return nil, ErrUnavailable
	}
	f, e := privatefs.OpenPrivate(path, 64<<20)
	if e != nil {
		return nil, ErrUnavailable
	}
	digest := sha256.New()
	n, e := io.Copy(digest, io.LimitReader(f, 64<<20+1))
	if e != nil || n > 64<<20 || hex.EncodeToString(digest.Sum(nil)) != expected {
		f.Close()
		return nil, ErrUnavailable
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		f.Close()
		return nil, ErrUnavailable
	}
	return f, nil
}
