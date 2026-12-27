// Package privatefs shares the native owner/ancestor/link protections used by
// state and offline key storage. Same-user/root compromise is outside this boundary.
package privatefs

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const maxFile = 64 << 10
const maxBoundedFile = 244 << 20

// Destination resolves a trusted parent without following the destination leaf.
func Destination(path string) (string, error) {
	if !Supported() || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("private path must be native, absolute and clean")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", errors.New("private parent unavailable")
	}
	for current := parent; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err != nil || !TrustedDirectory(info) {
			return "", errors.New("private ancestor is not trusted")
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func SyncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return errors.New("open private directory for flush")
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil || closeErr != nil {
		return errors.New("private directory flush not confirmed")
	}
	return nil
}

func openPrivate(root *os.Root, name string, limit int) (*os.File, error) {
	reject := errors.New("private file rejected")
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !PrivateOwned(info) || info.Size() < 1 || info.Size() > int64(limit) {
		return nil, reject
	}
	f, err := openFile(root, name, os.O_RDONLY)
	if err != nil {
		return nil, reject
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() || !PrivateOwned(actual) {
		f.Close()
		return nil, reject
	}
	return f, nil
}
func read(root *os.Root, name string, limit int) ([]byte, error) {
	f, err := openPrivate(root, name, limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		return nil, errors.New("private file rejected")
	}
	return data, nil
}

// OpenPrivate retains a checked read-only descriptor for native execution or
// hashing. It never follows the leaf or accepts another user's/hardlinked file.
func OpenPrivate(path string, limit int) (*os.File, error) {
	if limit < 1 || limit > maxBoundedFile {
		return nil, errors.New("invalid private file limit")
	}
	path, err := Destination(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, errors.New("private parent unavailable")
	}
	defer root.Close()
	return openPrivate(root, filepath.Base(path), limit)
}

// ReadPrivate accepts bounded regular files owned only by the current user.
func ReadPrivate(path string, limit int) ([]byte, error) {
	if limit < 1 || limit > maxBoundedFile {
		return nil, errors.New("invalid private file limit")
	}
	path, err := Destination(path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, errors.New("private parent unavailable")
	}
	defer root.Close()
	return read(root, filepath.Base(path), limit)
}

func validName(name string) bool {
	return name != "" && len(name) <= 64 && name != ".complete" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\\x00") && filepath.Base(name) == name
}

func validKind(kind string) bool {
	if kind == "" || len(kind) > 64 {
		return false
	}
	for _, r := range kind {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// CreateBundle never replaces an existing path. An interruption before marker
// publication leaves an incomplete directory. A failed final flush may leave a
// complete bundle whose durability was not confirmed; neither case is success.
// The marker is metadata only; loaders still authenticate the complete contents.
func CreateBundle(path, kind string, files map[string][]byte) error {
	return createBundle(path, kind, files, SyncDirectory)
}

func createBundle(path, kind string, files map[string][]byte, flush func(string) error) error {
	return createBoundedBundle(path, kind, files, maxFile, flush)
}

// CreateBoundedBundle is reserved for explicit local recovery operations. Every
// caller supplies its own bound; normal key bundles keep the 64-KiB limit.
func CreateBoundedBundle(path, kind string, files map[string][]byte, limit int) error {
	return createBoundedBundle(path, kind, files, limit, SyncDirectory)
}

func createBoundedBundle(path, kind string, files map[string][]byte, limit int, flush func(string) error) error {
	if limit < 1 || limit > maxBoundedFile {
		return errors.New("invalid bundle size limit")
	}
	if !validKind(kind) || len(files) < 1 || len(files) > 8 {
		return errors.New("invalid private bundle")
	}
	names := make([]string, 0, len(files))
	for name, data := range files {
		if !validName(name) || len(data) < 1 || len(data) > limit {
			return errors.New("invalid private bundle member")
		}
		names = append(names, name)
	}
	sort.Strings(names)
	path, err := Destination(path)
	if err != nil {
		return err
	}
	if err = os.Mkdir(path, 0700); err != nil {
		return errors.New("create new private bundle")
	}
	root, err := openBundle(path)
	if err != nil {
		return err
	}
	defer root.Close()
	write := func(name string, data []byte) error {
		f, err := openFile(root, name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			return errors.New("create private bundle member")
		}
		n, writeErr := f.Write(data)
		syncErr := f.Sync()
		closeErr := f.Close()
		if writeErr != nil || n != len(data) || syncErr != nil || closeErr != nil {
			return errors.New("private bundle write not confirmed")
		}
		return nil
	}
	for _, name := range names {
		if err = write(name, files[name]); err != nil {
			return err
		}
	}
	if err = flush(path); err != nil {
		return err
	}
	if err = write(".complete", []byte(kind+"\n")); err != nil {
		return err
	}
	if err = flush(path); err != nil {
		return err
	}
	return flush(filepath.Dir(path))
}

func openBundle(path string) (*os.Root, error) {
	reject := errors.New("private bundle directory rejected")
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !PrivateOwned(info) {
		return nil, reject
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, reject
	}
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(info, actual) || !PrivateOwned(actual) {
		root.Close()
		return nil, reject
	}
	return root, nil
}

func ReadBundle(path, kind string, names []string) (map[string][]byte, error) {
	return ReadBoundedBundle(path, kind, names, maxFile)
}

func ReadBoundedBundle(path, kind string, names []string, limit int) (map[string][]byte, error) {
	if limit < 1 || limit > maxBoundedFile {
		return nil, errors.New("invalid bundle size limit")
	}
	if !validKind(kind) || len(names) < 1 || len(names) > 8 {
		return nil, errors.New("invalid private bundle request")
	}
	path, err := Destination(path)
	if err != nil {
		return nil, err
	}
	root, err := openBundle(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	marker, err := read(root, ".complete", 65)
	if err != nil || !bytes.Equal(marker, []byte(kind+"\n")) {
		return nil, errors.New("private bundle incomplete or wrong kind")
	}
	result := make(map[string][]byte, len(names))
	for _, name := range names {
		if !validName(name) || result[name] != nil {
			return nil, errors.New("invalid private bundle member request")
		}
		data, err := read(root, name, limit)
		if err != nil {
			return nil, err
		}
		result[name] = data
	}
	return result, nil
}
