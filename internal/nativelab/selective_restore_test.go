//go:build linux && amd64

package nativelab

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"ur-backupos/internal/literalpaths"
)

// Engine semantics only: this does not advertise a productive restore profile.
func TestNativeSelectiveRestoreLiteralAndStreamSemantics(t *testing.T) {
	l := newLab(t)
	l.run(t, 0, "init")
	source := filepath.Join(l.root, "source")
	for _, dir := range []string{"parent", "parent/pick[1]*?", "parent/pick11xx"} {
		if err := os.Mkdir(filepath.Join(source, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"parent/pick[1]*?/data": "selected directory bytes",
		"parent/pick11xx/data":  "unselected glob lookalike",
		"parent/!file[2]*?.txt": "selected literal file bytes",
		"parent/!file22xx.txt":  "unselected file lookalike",
		"parent/hard-a":         "selected hardlink bytes",
		"parent/sibling":        "unselected sibling",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(source, name), []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(source, "parent/hard-a"), filepath.Join(source, "parent/hard-b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", filepath.Join(source, "parent/link")); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chmod(filepath.Join(source, "parent"), 0o710); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(source, "parent"), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	point := l.backup(t)
	if err := os.Rename(source, source+"-absent"); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(l.root, "restored")
	args := []string{"restore", point.SnapshotID + ":" + source, "--target", target, "--verify", "--overwrite", "never"}
	for _, name := range []string{"parent/pick[1]*?", "parent/!file[2]*?.txt", "parent/hard-a", "parent/link"} {
		args = append(args, "--include", "/"+literalpaths.LiteralPattern(name))
	}
	l.run(t, 0, args...)
	var names []string
	err := filepath.WalkDir(target, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(target, path)
		if err != nil {
			return err
		}
		if name != "." {
			names = append(names, filepath.ToSlash(name))
		}
		return nil
	})
	want := []string{"parent", "parent/!file[2]*?.txt", "parent/hard-a", "parent/link", "parent/pick[1]*?", "parent/pick[1]*?/data"}
	if err != nil || !reflect.DeepEqual(names, want) {
		t.Fatalf("literal selection inventory: %v, %v", names, err)
	}
	for _, name := range []string{"parent/pick[1]*?/data", "parent/!file[2]*?.txt", "parent/hard-a"} {
		data, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || string(data) != files[name] {
			t.Fatalf("selected content mismatch: %s", name)
		}
	}
	parent, err := os.Stat(filepath.Join(target, "parent"))
	if err != nil {
		t.Fatal(err)
	}
	if parent.Mode().Perm() != 0o710 || !parent.ModTime().Equal(stamp) {
		t.Fatal("unselected ancestor metadata lost")
	}
	var hard unix.Stat_t
	if err := unix.Lstat(filepath.Join(target, "parent/hard-a"), &hard); err != nil || hard.Nlink != 1 {
		t.Fatal("partial hardlink group not reduced to selected aliases")
	}
	if link, err := os.Readlink(filepath.Join(target, "parent/link")); err != nil || link != "../outside" {
		t.Fatal("selected symlink changed")
	}
	file := l.run(t, 0, "dump", "--archive", "tar", point.SnapshotID+":"+source, "/parent/!file[2]*?.txt")
	if string(file) != files["parent/!file[2]*?.txt"] {
		t.Fatal("file dump is not expected raw bytes")
	}
	stream := l.run(t, 0, "dump", "--archive", "tar", point.SnapshotID+":"+source, "/parent/pick[1]*?")
	reader := tar.NewReader(bytes.NewReader(stream))
	header, err := reader.Next()
	if err != nil || header.Name != "parent/pick[1]*?/data" || header.Typeflag != tar.TypeReg {
		t.Fatalf("selected directory TAR layout: %v, %v", header, err)
	}
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != files["parent/pick[1]*?/data"] {
		t.Fatal("directory dump content mismatch")
	}
	if _, err := reader.Next(); err != io.EOF {
		t.Fatal("unexpected additional selected directory TAR entries")
	}
	// Native exit zero alone does not prove a selected name existed. The
	// controller must resolve every selection against authenticated Nodes.
	for _, name := range []string{"parent/missing", "parent/link/child"} {
		emptyTarget, err := os.MkdirTemp(l.root, "unmatched-")
		if err != nil {
			t.Fatal(err)
		}
		l.run(t, 0, "restore", point.SnapshotID+":"+source, "--target", emptyTarget, "--verify", "--overwrite", "never", "--include", "/"+literalpaths.LiteralPattern(name))
		entries, err := os.ReadDir(emptyTarget)
		if err != nil || len(entries) != 0 {
			t.Fatal("unmatched or symlink-descendant selector unexpectedly restored entries")
		}
	}
	t.Log("literal anchored selection, ancestor mode/mtime, partial hardlinks, symlink and directory-TAR/file-raw semantics confirmed; no productive selective profile enabled")
}
