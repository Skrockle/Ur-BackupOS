//go:build linux && amd64

package restic

import (
	"bytes"
	"encoding/binary"
	"golang.org/x/sys/unix"
	"os"
	"testing"
	"time"
	"ur-backupos/internal/testsupport"
)

func TestRootMetadataRefusesModeChangeThatWouldRewriteProtectedACL(t *testing.T) {
	f, err := os.Open(testsupport.TempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Chmod(0700); err != nil {
		t.Fatal(err)
	}
	acl := make([]byte, 4+5*8)
	binary.LittleEndian.PutUint32(acl, 2)
	entries := [][3]uint32{{1, 7, ^uint32(0)}, {2, 4, uint32(os.Geteuid() + 1)}, {4, 0, ^uint32(0)}, {16, 0, ^uint32(0)}, {32, 0, ^uint32(0)}}
	for i, entry := range entries {
		pos := 4 + i*8
		binary.LittleEndian.PutUint16(acl[pos:], uint16(entry[0]))
		binary.LittleEndian.PutUint16(acl[pos+2:], uint16(entry[1]))
		binary.LittleEndian.PutUint32(acl[pos+4:], entry[2])
	}
	if err := unix.Fsetxattr(int(f.Fd()), "system.posix_acl_access", acl, 0); err != nil {
		t.Fatal("synthetic ACL fixture unsupported", err)
	}
	attrs, err := rootXattrs(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	var before unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &before); err != nil {
		t.Fatal(err)
	}
	n := rootMetadata{UID: before.Uid, GID: before.Gid, Mode: os.ModeDir | 0755, ModTime: time.Unix(1700000000, 123), AccessTime: time.Unix(1700000000, 456)}
	for name, value := range attrs {
		n.Attributes = append(n.Attributes, rootAttribute{name, value})
	}
	if err := applyRootMetadata(f, n); err == nil {
		t.Fatal("mode change on unqualified access ACL accepted")
	}
	var after unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &after); err != nil {
		t.Fatal(err)
	}
	checked, err := rootXattrs(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode != before.Mode || after.Mtim != before.Mtim || after.Atim != before.Atim || !bytes.Equal(checked["system.posix_acl_access"], attrs["system.posix_acl_access"]) {
		t.Fatal("refused root chmod rewrote protected access ACL or metadata")
	}
}

func TestRootMetadataHeldDescriptorAppliesAndChecks(t *testing.T) {
	path := testsupport.TempDir(t)
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	n := rootMetadata{UID: st.Uid, GID: st.Gid, Mode: os.ModeDir | 0755, ModTime: time.Unix(1700000000, 123), AccessTime: time.Unix(1700000000, 456), Attributes: []rootAttribute{{"user.synthetic", []byte("root value")}}}
	attrs, err := rootXattrs(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range attrs {
		n.Attributes = append(n.Attributes, rootAttribute{name, value})
	}
	if err := applyRootMetadata(f, n); err != nil {
		t.Fatal(err)
	}
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	if st.Mode&07777 != 0755 || st.Mtim.Sec != n.ModTime.Unix() || st.Mtim.Nsec != 123 || st.Atim.Sec != n.AccessTime.Unix() || st.Atim.Nsec != 456 {
		t.Fatal("required root attributes differ")
	}
	value := make([]byte, 64)
	size, err := unix.Fgetxattr(int(f.Fd()), "user.synthetic", value)
	if err != nil || !bytes.Equal(value[:size], []byte("root value")) {
		t.Fatal("root xattr differs", err)
	}
}

func TestRootMetadataRefusesUnsupportedBeforeMutation(t *testing.T) {
	for _, kind := range []string{"foreign-owner", "foreign-group", "unexpected-xattr", "protected-xattr", "unsearchable-mode"} {
		t.Run(kind, func(t *testing.T) {
			f, err := os.Open(testsupport.TempDir(t))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := f.Chmod(0700); err != nil {
				t.Fatal(err)
			}
			var before unix.Stat_t
			if err := unix.Fstat(int(f.Fd()), &before); err != nil {
				t.Fatal(err)
			}
			n := rootMetadata{UID: before.Uid, GID: before.Gid, Mode: os.ModeDir | 0755, ModTime: time.Unix(1700000000, 123), AccessTime: time.Unix(1700000000, 456)}
			attrs, err := rootXattrs(int(f.Fd()))
			if err != nil {
				t.Fatal(err)
			}
			for name, value := range attrs {
				n.Attributes = append(n.Attributes, rootAttribute{name, value})
			}
			switch kind {
			case "foreign-owner":
				n.UID++
			case "foreign-group":
				n.GID++
			case "unexpected-xattr":
				if err := unix.Fsetxattr(int(f.Fd()), "user.unexpected", []byte("retain"), 0); err != nil {
					t.Fatal(err)
				}
			case "protected-xattr":
				n.Attributes = append(n.Attributes, rootAttribute{"security.unqualified", []byte("never set")})
			case "unsearchable-mode":
				n.Mode = os.ModeDir | 0400
			}
			if err := applyRootMetadata(f, n); err == nil {
				t.Fatal("unsupported root metadata accepted")
			}
			var after unix.Stat_t
			if err := unix.Fstat(int(f.Fd()), &after); err != nil {
				t.Fatal(err)
			}
			if after.Mode != before.Mode || after.Uid != before.Uid || after.Gid != before.Gid || after.Mtim != before.Mtim || after.Atim != before.Atim {
				t.Fatal("refused profile mutated root")
			}
		})
	}
}

// The host policy labels the box root; a foreign label of the client original
// must neither fail the check nor be applied.
func TestRootMetadataIgnoresForeignHostLabel(t *testing.T) {
	f, err := os.Open(testsupport.TempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Chmod(0700); err != nil {
		t.Fatal(err)
	}
	var before unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &before); err != nil {
		t.Fatal(err)
	}
	n := rootMetadata{UID: before.Uid, GID: before.Gid, Mode: os.ModeDir | 0700, ModTime: time.Unix(1700000000, 123), AccessTime: time.Unix(1700000000, 456)}
	attrs, err := rootXattrs(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range attrs {
		if name != hostLabelAttribute {
			n.Attributes = append(n.Attributes, rootAttribute{name, value})
		}
	}
	n.Attributes = append(n.Attributes, rootAttribute{hostLabelAttribute, []byte("unconfined_u:object_r:foreign_t:s0")})
	if err := applyRootMetadata(f, n); err != nil {
		t.Fatal("foreign host label refused:", err)
	}
	after, err := rootXattrs(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if string(after[hostLabelAttribute]) == "unconfined_u:object_r:foreign_t:s0" {
		t.Fatal("foreign host label applied")
	}
}
