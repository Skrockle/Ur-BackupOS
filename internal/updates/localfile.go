package updates

import (
	"errors"
	"io"
	"os"
	"runtime"
)

// ReadLocal only accepts bounded regular files, never symlinks or devices.
func ReadLocal(path string, limit int64, private bool) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() > limit || before.Size() < 1 {
		return nil, errors.New("invalid local update input")
	}
	if private && runtime.GOOS != "windows" && before.Mode().Perm()&0077 != 0 {
		return nil, errors.New("update credential must be owner-only")
	}
	f, err := openLocal(path)
	if err != nil {
		return nil, errors.New("open local update input")
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return nil, errors.New("local update input changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("read bounded update input")
	}
	return data, nil
}
