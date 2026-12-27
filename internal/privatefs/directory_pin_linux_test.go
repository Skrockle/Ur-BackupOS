package privatefs

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func openDirectory(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestDirectoryPinUsesTheFileSystemAndTheInode(t *testing.T) {
	base := t.TempDir()
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	if os.Mkdir(a, 0o700) != nil || os.Mkdir(b, 0o700) != nil {
		t.Fatal("fixture")
	}
	first, second := openDirectory(t, a), openDirectory(t, b)
	pin, err := PinDirectory(first)
	if err != nil {
		t.Fatal(err)
	}
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(first.Fd()), &fs); err != nil {
		t.Fatal(err)
	}
	known := fs.Type == unix.XFS_SUPER_MAGIC || fs.Type == unix.EXT4_SUPER_MAGIC || fs.Type == unix.BTRFS_SUPER_MAGIC
	if (pin.Stable != "") != known || pin.Valid(1) == known || pin.Valid(2) != known {
		t.Fatalf("type %x: %+v", fs.Type, pin)
	}
	if !pin.Matches(first) || pin.Matches(second) || (DirectoryPin{}).Matches(first) {
		t.Fatal("wrong directory recognized")
	}
	if known {
		if !(DirectoryPin{Root: "other device number", Stable: pin.Stable}).Matches(first) {
			t.Fatal("device number decides next to a known file system")
		}
		if (DirectoryPin{Root: pin.Root, Stable: "other file system"}).Matches(first) {
			t.Fatal("same device number and inode on another file system recognized")
		}
	}
	if file, err := os.Create(filepath.Join(base, "file")); err != nil {
		t.Fatal(err)
	} else if _, err = PinDirectory(file); err == nil {
		t.Fatal("file accepted as directory")
	}
}

// A file system without an own identifier keeps the old rule, visibly as
// format 1, and is never completed.
func TestFileSystemWithoutIdentifierKeepsTheOldRule(t *testing.T) {
	proc := openDirectory(t, "/proc/self/task")
	pin, err := PinDirectory(proc)
	if err != nil || pin.Stable != "" || pin.Format() != 1 || !pin.Matches(proc) {
		t.Fatal(pin, err)
	}
	bundle := t.TempDir()
	if err := os.Chmod(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	if again, err := pin.Adopt(bundle, []byte("record"), proc); err != nil || again != pin {
		t.Fatal(again, err)
	}
	if entries, _ := os.ReadDir(bundle); len(entries) != 0 {
		t.Fatal("completion written")
	}
}
