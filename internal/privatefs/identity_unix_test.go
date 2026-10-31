//go:build linux || darwin

package privatefs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

func TestDirectoryIdentityPreservesPersistedSourceProfileEncoding(t *testing.T) {
	root := t.TempDir()
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	// This is the pre-extraction source-profile wire encoding, not a second
	// production implementation. Old immutable bundles must remain readable.
	stat := info.Sys().(*syscall.Stat_t)
	legacy := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", runtime.GOOS, stat.Dev, stat.Ino)))
	got, err := DirectoryIdentity(info)
	if err != nil || got != hex.EncodeToString(legacy[:]) {
		t.Fatal("persisted identity format changed", err)
	}
	if _, err := DirectoryIdentity(nil); err == nil {
		t.Fatal("nil identity accepted")
	}
	file := filepath.Join(root, "file")
	if os.WriteFile(file, nil, 0600) != nil {
		t.Fatal("fixture")
	}
	regular, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DirectoryIdentity(regular); err == nil {
		t.Fatal("file accepted as directory")
	}
}
