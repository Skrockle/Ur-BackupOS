//go:build linux && amd64

package restic

import (
	"bytes"
	"golang.org/x/sys/unix"
	"os"
	"strings"
)

// hostLabelAttribute is the SELinux label. The kernel and the host policy
// assign it to every new box root; the label of the client original names a
// foreign policy and cannot be reproduced. It is neither compared, created,
// removed nor modified, and every other non-user attribute stays refused.
const hostLabelAttribute = "security.selinux"

func rootXattrs(fd int) (map[string][]byte, error) {
	return readBoundedXattrs(func(buf []byte) (int, error) { return unix.Flistxattr(fd, buf) }, func(name string, buf []byte) (int, error) { return unix.Fgetxattr(fd, name, buf) })
}
func readBoundedXattrs(list func([]byte) (int, error), get func(string, []byte) (int, error)) (map[string][]byte, error) {
	n, err := list(nil)
	if err != nil || n < 0 || n > 64<<10 {
		return nil, ErrUnavailable
	}
	buf := make([]byte, n)
	n, err = list(buf)
	if err != nil || n > len(buf) {
		return nil, ErrUnavailable
	}
	buf = buf[:n]
	out := make(map[string][]byte)
	total := 0
	for len(buf) > 0 {
		end := bytes.IndexByte(buf, 0)
		if end <= 0 || end > 255 || len(out) >= 256 {
			return nil, ErrUnavailable
		}
		name := string(buf[:end])
		buf = buf[end+1:]
		if _, exists := out[name]; exists {
			return nil, ErrUnavailable
		}
		size, err := get(name, nil)
		if err != nil || size < 0 || size > 64<<10 {
			return nil, ErrUnavailable
		}
		total += size
		if total > 256<<10 {
			return nil, ErrUnavailable
		}
		value := make([]byte, size)
		actual, err := get(name, value)
		if err != nil || actual != size {
			return nil, ErrUnavailable
		}
		out[name] = value
	}
	return out, nil
}

// Only a held descriptor inside a quiescent, newly reserved box reaches here.
// Non-user attributes are never created, removed or modified by this profile.
func applyRootMetadata(f *os.File, n rootMetadata) error {
	return applyOwnedRootMetadata(f, n, false)
}

func applyOwnedRootMetadata(f *os.File, n rootMetadata, serviceOwner bool) error {
	if f == nil || n.Mode & ^(os.ModeDir|os.ModePerm) != 0 || n.Mode&os.ModeDir == 0 || n.Mode.Perm()&0500 != 0500 {
		return ErrUnavailable
	}
	fd := int(f.Fd())
	var before unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Mode&unix.S_IFMT != unix.S_IFDIR || !restoredOwner(before, n.UID, n.GID, serviceOwner) {
		return ErrIdentity
	}
	actual, err := rootXattrs(fd)
	if err != nil {
		return err
	}
	delete(actual, hostLabelAttribute)
	expected := make(map[string][]byte, len(n.Attributes))
	for _, attr := range n.Attributes {
		if attr.Name != hostLabelAttribute {
			expected[attr.Name] = attr.Value
		}
	}
	for name := range actual {
		if _, exists := expected[name]; !exists {
			return ErrIdentity
		}
	}
	for name, value := range expected {
		if !strings.HasPrefix(name, "user.") && !equalRootAttribute(actual, name, value) {
			return ErrUnavailable
		}
	}
	if before.Mode&07777 != uint32(n.Mode.Perm()) {
		// chmod also changes a POSIX access ACL's mask, even if we never call
		// setxattr for it. This profile must refuse that indirect ACL write.
		if _, exists := actual["system.posix_acl_access"]; exists {
			return ErrUnavailable
		}
		if unix.Fchmod(fd, uint32(n.Mode.Perm())) != nil {
			return ErrUnavailable
		}
	}
	for name, value := range expected {
		if strings.HasPrefix(name, "user.") && !equalRootAttribute(actual, name, value) && unix.Fsetxattr(fd, name, value, 0) != nil {
			return ErrUnavailable
		}
	}
	times := []unix.Timespec{{Sec: n.AccessTime.Unix(), Nsec: int64(n.AccessTime.Nanosecond())}, {Sec: n.ModTime.Unix(), Nsec: int64(n.ModTime.Nanosecond())}}
	if unix.UtimesNanoAt(fd, "", times, unix.AT_EMPTY_PATH) != nil || f.Sync() != nil {
		return ErrUnavailable
	}
	var after unix.Stat_t
	if unix.Fstat(fd, &after) != nil || after.Dev != before.Dev || after.Ino != before.Ino || after.Uid != before.Uid || after.Gid != before.Gid || after.Mode&07777 != uint32(n.Mode.Perm()) || after.Atim != times[0] || after.Mtim != times[1] {
		return ErrIdentity
	}
	checked, err := rootXattrs(fd)
	if err == nil {
		delete(checked, hostLabelAttribute)
	}
	if err != nil || len(checked) != len(expected) {
		return ErrIdentity
	}
	for name, value := range expected {
		if !equalRootAttribute(checked, name, value) {
			return ErrIdentity
		}
	}
	return nil
}

// restoredOwner: the target belongs to the service user in any case. Only for
// files of another computer may the saved owner differ from it; nobody else
// is accepted as the owner of the target.
func restoredOwner(st unix.Stat_t, uid, gid uint32, serviceOwner bool) bool {
	if st.Uid != uint32(os.Geteuid()) {
		return false
	}
	if serviceOwner {
		return st.Gid == uint32(os.Getegid())
	}
	return st.Uid == uid && st.Gid == gid
}

func equalRootAttribute(attrs map[string][]byte, name string, value []byte) bool {
	actual, exists := attrs[name]
	return exists && bytes.Equal(actual, value)
}
