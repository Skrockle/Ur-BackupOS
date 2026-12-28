// Package nativeexec shares the pinned native process and descriptor boundary.
// Callers are trusted internal engine owners with fixed commands and flags.
package nativeexec

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"ur-backupos/internal/privatefs"
)

// MaxProgramBytes bounds a native program that is read or copied.
const MaxProgramBytes = 128 << 20

var ErrUnavailable = errors.New("qualified native process unavailable")

// OpenBinary retains the checked read-only executable, preventing path swaps.
// The expected digest must come from the trusted versioned backend profile.
func OpenBinary(path, expected string) (*os.File, error) {
	f, e := privatefs.OpenPrivate(path, MaxProgramBytes)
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
	if e != nil || !info.Mode().IsRegular() || !privatefs.PrivateOwned(info) || info.Size() > MaxProgramBytes || info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return ErrUnavailable
	}
	digest := sha256.New()
	n, e := io.Copy(digest, io.NewSectionReader(f, 0, MaxProgramBytes+1))
	if e != nil || n > MaxProgramBytes || hex.EncodeToString(digest.Sum(nil)) != expected {
		return ErrUnavailable
	}
	return nil
}

// InstallCopy keeps a private copy of an installed program at path. OpenBinary
// accepts only files of the running user, while a package installs programs for
// root; the digest decides, not the owner of the source.
func InstallCopy(source, path, digest string) error {
	if f, err := OpenBinary(path, digest); err == nil {
		return f.Close()
	}
	in, err := os.Open(source)
	if err != nil {
		return errors.New("release program unavailable")
	}
	defer in.Close()
	temporary := path + ".new"
	if err = os.Remove(temporary); err != nil && !os.IsNotExist(err) {
		return errors.New("private program copy unavailable")
	}
	out, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return errors.New("private program copy unavailable")
	}
	sum := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(out, sum), io.LimitReader(in, MaxProgramBytes+1))
	syncErr := out.Sync()
	if closeErr := out.Close(); copyErr != nil || syncErr != nil || closeErr != nil || hex.EncodeToString(sum.Sum(nil)) != digest {
		_ = os.Remove(temporary)
		return errors.New("release program does not match its digest")
	}
	if os.Rename(temporary, path) != nil {
		return errors.New("private program copy unavailable")
	}
	return privatefs.SyncDirectory(filepath.Dir(path))
}
