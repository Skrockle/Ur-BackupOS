//go:build linux || darwin

package sourcemanifest

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestBuildRefusesSpecialFiles(t *testing.T) {
	root := fixtureTree(t)
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Skip("fifo unsupported", err)
	}
	handle, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if entries, err := Build(handle.FS()); err == nil || entries != nil {
		t.Fatal("special file produced a weaker manifest")
	}
}
