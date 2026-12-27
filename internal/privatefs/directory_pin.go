package privatefs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"ur-backupos/internal/strictjson"
)

// DirectoryPin recognizes one directory again after a restart
// (docs/architecture/2026-12-27-directory-identity.md).
//
// Root is the device and inode at the time of the record. The device number
// follows the order in which the kernel found the disks, so it says nothing
// after a restart; it stays as a name that other records are bound to. Stable
// is built from the identifier of the file system and the inode. When it is
// known it alone decides. Without it, as in records of format 1 and on file
// systems without an own identifier, only Root can decide.
type DirectoryPin struct{ Root, Stable string }

var errDirectoryPin = errors.New("directory identity rejected")

// PinDirectory describes an open directory. Stable stays empty where the file
// system has no reliable identifier.
func PinDirectory(f *os.File) (DirectoryPin, error) {
	var p DirectoryPin
	info, err := f.Stat()
	if err != nil {
		return p, errDirectoryPin
	}
	if p.Root, err = DirectoryIdentity(info); err != nil {
		return p, err
	}
	kind, id, inode, err := filesystemIdentifier(f)
	if err != nil {
		return DirectoryPin{}, errDirectoryPin
	}
	if id != "" {
		sum := sha256.Sum256(fmt.Appendf(nil, "directory-v2:%s:%s:%d", kind, id, inode))
		p.Stable = hex.EncodeToString(sum[:])
	}
	return p, nil
}

// Format is the version of a record that holds the pin.
func (p DirectoryPin) Format() int {
	if p.Stable == "" {
		return 1
	}
	return 2
}

// Valid reports whether the pin is a complete record of the given format.
func (p DirectoryPin) Valid(format int) bool {
	digest := func(value string) bool {
		data, err := hex.DecodeString(value)
		return err == nil && len(data) == sha256.Size && hex.EncodeToString(data) == value
	}
	return digest(p.Root) && (format == 1 && p.Stable == "" || format == 2 && digest(p.Stable))
}

// Matches reports whether the open directory is the pinned one.
func (p DirectoryPin) Matches(f *os.File) bool {
	now, err := PinDirectory(f)
	if err != nil {
		return false
	}
	if p.Stable != "" {
		return now.Stable == p.Stable
	}
	return p.Root != "" && now.Root == p.Root
}

type adoptedPin struct {
	Format         int    `json:"format"`
	RecordDigest   string `json:"record_digest"`
	RootIdentity   string `json:"root_identity"`
	StableIdentity string `json:"stable_identity"`
}

// Adopt completes a pin of format 1. The record itself cannot change, because
// other records hold its digest. The stable identity is therefore kept in an
// own file next to it in its bundle directory, and only written while the old
// identity still matches. Once it exists it alone decides. A damaged or foreign
// file is an error, never a reason to fall back.
func (p DirectoryPin) Adopt(bundle string, record []byte, f *os.File) (DirectoryPin, error) {
	if p.Stable != "" {
		return p, nil
	}
	if !p.Valid(1) {
		return p, errDirectoryPin
	}
	sum := sha256.Sum256(record)
	want := adoptedPin{Format: 2, RecordDigest: hex.EncodeToString(sum[:]), RootIdentity: p.Root}
	name := "directory-identity-" + p.Root[:16] + ".json"
	root, err := openBundle(bundle)
	if err != nil {
		return p, errDirectoryPin
	}
	defer root.Close()
	if _, err = root.Lstat(name); err == nil {
		data, err := read(root, name, 4096)
		var got adoptedPin
		if err != nil || strictjson.Decode(data, &got) != nil {
			return p, errDirectoryPin
		}
		want.StableIdentity = got.StableIdentity
		adopted := DirectoryPin{p.Root, got.StableIdentity}
		if got != want || !adopted.Valid(2) {
			return p, errDirectoryPin
		}
		return adopted, nil
	} else if !os.IsNotExist(err) {
		return p, errDirectoryPin
	}
	now, err := PinDirectory(f)
	if err != nil {
		return p, errDirectoryPin
	}
	if now.Root != p.Root || now.Stable == "" {
		return p, nil // Matches decides with the old identity
	}
	want.StableIdentity = now.Stable
	data, err := json.Marshal(want)
	if err != nil || writeAdopted(root, bundle, name, data) != nil {
		return p, nil // still the pinned directory; the next start tries again
	}
	return DirectoryPin{p.Root, now.Stable}, nil
}

func writeAdopted(root *os.Root, bundle, name string, data []byte) error {
	partial := "." + name + ".new"
	if err := root.Remove(partial); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := openFile(root, partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = root.Rename(partial, name); err != nil {
		return err
	}
	return SyncDirectory(filepath.Clean(bundle))
}
