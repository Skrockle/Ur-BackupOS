//go:build linux && amd64

package nativelab

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	agentRestoreACL     = "system.posix_acl_access"
	agentOutsideContent = "synthetic-outside-link-target"
)

type agentRestoreMetadata struct {
	files   map[string]fileProof
	uid     uint32
	gid     uint32
	acl     []byte
	outside string
}

func newAgentRestoreMetadata(t *testing.T, source string) agentRestoreMetadata {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(filepath.Dir(source), "outside-agent-source")
	must(os.WriteFile(outside, []byte(agentOutsideContent), 0o600))
	must(os.Symlink("../"+filepath.Base(outside), filepath.Join(source, "outside-link")))
	kept := filepath.Join(source, "kept.txt")
	must(os.Link(kept, filepath.Join(source, "hard-link")))
	must(os.Symlink("kept.txt", filepath.Join(source, "in-tree-link")))
	must(unix.Setxattr(kept, "user.urbackupos-lab", []byte("synthetic-agent-xattr"), 0))
	// Linux POSIX ACL xattr v2: owner, named user, owning group, mask, other.
	const undefined = ^uint32(0)
	entries := [][3]uint32{{1, 6, undefined}, {2, 4, uint32(os.Geteuid() + 1)}, {4, 0, undefined}, {16, 4, undefined}, {32, 0, undefined}}
	acl := make([]byte, 4+8*len(entries))
	binary.LittleEndian.PutUint32(acl, 2)
	for i, entry := range entries {
		pos := 4 + 8*i
		binary.LittleEndian.PutUint16(acl[pos:], uint16(entry[0]))
		binary.LittleEndian.PutUint16(acl[pos+2:], uint16(entry[1]))
		binary.LittleEndian.PutUint32(acl[pos+4:], entry[2])
	}
	must(unix.Setxattr(kept, agentRestoreACL, acl, 0))
	modified := time.Unix(1_700_000_000, 123_456_789)
	must(os.Chtimes(kept, modified, modified))
	var st unix.Stat_t
	must(unix.Lstat(kept, &st))
	files, err := manifest(source)
	must(err)
	if _, ok := files["cache/private.txt"]; !ok || files["kept.txt"].Xattr != "synthetic-agent-xattr" {
		t.Fatal("metadata or exclusion control is missing from source fixture")
	}
	for path := range files {
		if path == "cache" || strings.HasPrefix(path, "cache/") {
			delete(files, path)
		}
	}
	return agentRestoreMetadata{files: files, uid: st.Uid, gid: st.Gid, acl: acl, outside: outside}
}

func (m agentRestoreMetadata) compareACL(path string) error {
	got := make([]byte, len(m.acl)+1)
	n, err := unix.Getxattr(path, agentRestoreACL, got)
	if err != nil {
		return err
	}
	if !bytes.Equal(m.acl, got[:n]) {
		return errors.New("POSIX ACL differs")
	}
	return nil
}

func (m agentRestoreMetadata) check(t *testing.T, root string) {
	t.Helper()
	got, err := manifest(root) // WalkDir and Lstat do not follow the link targets.
	if err != nil || !reflect.DeepEqual(got, m.files) {
		t.Fatal("restored inventory/content/mode/mtime/xattr/link text differs", err)
	}
	kept := filepath.Join(root, "kept.txt")
	var original, alias unix.Stat_t
	if err := unix.Lstat(kept, &original); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lstat(filepath.Join(root, "hard-link"), &alias); err != nil {
		t.Fatal(err)
	}
	if original.Uid != m.uid || original.Gid != m.gid || original.Dev != alias.Dev || original.Ino != alias.Ino || original.Nlink != 2 {
		t.Fatal("restored ownership or hardlink identity differs")
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(root), filepath.Base(m.outside))); !os.IsNotExist(err) {
		t.Fatal("external symlink target was materialized beside the restore root", err)
	}
	if data, err := os.ReadFile(m.outside); err != nil || string(data) != agentOutsideContent {
		t.Fatal("restore modified file outside the isolated target", err)
	}
	if err := m.compareACL(kept); err != nil {
		t.Fatal("restored ACL differs or is missing", err)
	}
	if err := unix.Removexattr(kept, agentRestoreACL); err != nil {
		t.Fatal("cannot remove ACL for negative control", err)
	}
	if err := m.compareACL(kept); !errors.Is(err, unix.ENODATA) {
		t.Fatal("ACL loss control was not detected", err)
	}
}
