//go:build linux && amd64

package restic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
)

type restoreTargetState struct {
	entries                  map[string]unix.Stat_t
	root                     unix.Stat_t
	actualBuffer, wantBuffer []byte
}

func clearRestoreTargetScratch(state *restoreTargetState) {
	if state != nil {
		clear(state.actualBuffer)
		clear(state.wantBuffer)
	}
}

func restoreOpenNode(root *os.Root, name string, node nativeTreeNode) (*os.File, error) {
	anchor, err := root.OpenFile(name, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, ErrIdentity
	}
	var held unix.Stat_t
	kind := uint32(unix.S_IFREG)
	if node.Type == "dir" {
		kind = unix.S_IFDIR
	}
	if node.Type == "symlink" {
		kind = unix.S_IFLNK
	}
	if unix.Fstat(int(anchor.Fd()), &held) != nil || held.Mode&unix.S_IFMT != kind {
		anchor.Close()
		return nil, ErrIdentity
	}
	if node.Type == "symlink" {
		return anchor, nil
	}
	defer anchor.Close()
	// Reopen only the already type-checked held inode. Never invoke a device
	// open operation while merely inspecting an unexpected target entry.
	flags := unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOATIME
	if node.Type == "dir" {
		flags |= unix.O_DIRECTORY
	}
	f, err := os.OpenFile("/proc/self/fd/"+strconv.Itoa(int(anchor.Fd())), flags, 0)
	if err != nil {
		return nil, ErrIdentity
	}
	var actual unix.Stat_t
	if unix.Fstat(int(f.Fd()), &actual) != nil || !sameRestoreStat(held, actual, false) {
		f.Close()
		return nil, ErrIdentity
	}
	return f, nil
}
func restoreLinkXattrs(root *os.Root, name string, held unix.Stat_t) (map[string][]byte, error) {
	parent, err := root.OpenFile(path.Dir(name), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NOATIME, 0)
	if err != nil {
		return nil, ErrIdentity
	}
	defer parent.Close()
	leaf := path.Base(name)
	fdpath := "/proc/self/fd/" + strconv.Itoa(int(parent.Fd())) + "/" + leaf
	attrs, err := readBoundedXattrs(func(buf []byte) (int, error) { return unix.Llistxattr(fdpath, buf) }, func(key string, buf []byte) (int, error) { return unix.Lgetxattr(fdpath, key, buf) })
	var named unix.Stat_t
	if err != nil || unix.Fstatat(int(parent.Fd()), leaf, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameRestoreStat(held, named, false) {
		return nil, ErrIdentity
	}
	return attrs, nil
}

func inspectRestoreNode(root *os.Root, name string, node nativeTreeNode, serviceOwner bool) (unix.Stat_t, error) {
	var st unix.Stat_t
	f, err := restoreOpenNode(root, name, node)
	if err != nil {
		return st, err
	}
	defer f.Close()
	if unix.Fstat(int(f.Fd()), &st) != nil {
		return st, ErrIdentity
	}
	kind := uint32(unix.S_IFREG)
	if node.Type == "dir" {
		kind = unix.S_IFDIR
	}
	if node.Type == "symlink" {
		kind = unix.S_IFLNK
	}
	if st.Mode&unix.S_IFMT != kind || !restoredOwner(st, *node.UID, *node.GID, serviceOwner) || st.Mode&07777 != uint32(node.Mode.Perm()) || st.Mtim.Sec != node.ModTime.Unix() || st.Mtim.Nsec != int64(node.ModTime.Nanosecond()) || node.Type == "file" && (st.Size < 0 || uint64(st.Size) != node.Size) {
		return st, ErrIdentity
	}
	if node.Type == "symlink" && st.Nlink != 1 {
		return st, ErrIdentity
	}
	var attrs map[string][]byte
	if node.Type == "symlink" {
		buf := make([]byte, 4097)
		count, err := unix.Readlinkat(int(f.Fd()), "", buf)
		target := node.LinkTarget
		if node.LinkTargetRaw != nil {
			target = string(node.LinkTargetRaw)
		}
		if err != nil || count > 4096 || string(buf[:count]) != target {
			return st, ErrIdentity
		}
		attrs, err = restoreLinkXattrs(root, name, st)
		if err != nil {
			return st, err
		}
	} else {
		attrs, err = rootXattrs(int(f.Fd()))
		if err != nil {
			return st, err
		}
	}
	// The host policy assigns the SELinux label of every restored node; the
	// label of the client original is foreign and not compared (see
	// hostLabelAttribute). Every other attribute must match exactly.
	delete(attrs, hostLabelAttribute)
	expectedCount := 0
	for _, attr := range node.Attributes {
		if attr.Name != hostLabelAttribute {
			expectedCount++
		}
	}
	if len(attrs) != expectedCount {
		return st, ErrIdentity
	}
	for _, attr := range node.Attributes {
		if attr.Name != hostLabelAttribute && !equalRootAttribute(attrs, attr.Name, attr.Value) {
			return st, ErrIdentity
		}
	}
	var after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &after) != nil || !sameRestoreStat(st, after, false) {
		return st, ErrIdentity
	}
	return after, nil
}

func sameRestoreStat(a, b unix.Stat_t, atime bool) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Nlink == b.Nlink && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim && (!atime || a.Atim == b.Atim)
}
func restoreFileGroup(name string, node nativeTreeNode) string {
	if node.Links > 1 {
		return objectDigest(struct{ Device, Inode uint64 }{node.DeviceID, node.Inode})
	}
	return "file:" + name
}

// clearSpecialModes removes the saved setuid, setgid and sticky bits from the
// target. They were given for the saved owner; the files now belong to the
// service user, and a program must not run with its rights. Where the service
// may not set these bits, the engine leaves such an entry with the mode it was
// created with. Every other mode is a deviation.
func clearSpecialModes(ctx context.Context, root *os.Root, c *restoreCatalog) error {
	if !c.ServiceOwner {
		if len(c.Special) != 0 {
			return ErrProtocol
		}
		return nil
	}
	for name, bits := range c.Special {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		node := c.Root
		if name != "." {
			node = c.Entries[name]
		}
		f, err := restoreOpenNode(root, name, node)
		if err != nil {
			return err
		}
		var st unix.Stat_t
		err = unix.Fstat(int(f.Fd()), &st)
		mode := uint32(node.Mode.Perm())
		created := uint32(0o600)
		if node.Type == "dir" {
			created = 0o700
		}
		if err != nil || !restoredOwner(st, *node.UID, *node.GID, true) || st.Mode&0o7777&^bits != mode && st.Mode&0o7777 != created {
			f.Close()
			return ErrIdentity
		}
		if st.Mode&0o7777 != mode {
			if err = unix.Fchmod(int(f.Fd()), mode); err == nil {
				err = f.Sync()
			}
		}
		if f.Close() != nil || err != nil {
			return ErrUnavailable
		}
	}
	return nil
}
func inspectRestoreTarget(ctx context.Context, root *os.Root, c *restoreCatalog) (*restoreTargetState, error) {
	if root == nil || c == nil || len(c.Entries) > maxRestoreEntries {
		return nil, ErrUnavailable
	}
	state := &restoreTargetState{entries: map[string]unix.Stat_t{}}
	err := clearSpecialModes(ctx, root, c)
	if err != nil {
		return nil, err
	}
	state.root, err = inspectRestoreNode(root, ".", c.Root, c.ServiceOwner)
	if err != nil {
		return nil, err
	}
	var walk func(string, int) error
	walk = func(prefix string, depth int) error {
		if depth > 64 || ctx.Err() != nil {
			return ErrUnavailable
		}
		dir := prefix
		if dir == "" {
			dir = "."
		}
		f, err := root.OpenFile(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOATIME, 0)
		if err != nil {
			return ErrIdentity
		}
		defer f.Close()
		for {
			entries, readErr := f.ReadDir(256)
			if readErr != nil && readErr != io.EOF {
				return ErrIdentity
			}
			for _, entry := range entries {
				if ctx.Err() != nil {
					return ErrUnavailable
				}
				if !treeComponent(entry.Name()) {
					return ErrIdentity
				}
				name := path.Join(prefix, entry.Name())
				node, exists := c.Entries[name]
				if !exists {
					return ErrIdentity
				}
				if _, duplicate := state.entries[name]; duplicate {
					return ErrIdentity
				}
				st, err := inspectRestoreNode(root, name, node, c.ServiceOwner)
				if err != nil {
					return err
				}
				state.entries[name] = st
				if node.Type == "dir" {
					if err := walk(name, depth+1); err != nil {
						return err
					}
				}
			}
			if readErr == io.EOF {
				break
			}
		}
		return nil
	}
	if err := walk("", 0); err != nil {
		return nil, err
	}
	if len(state.entries) != len(c.Entries) {
		return nil, ErrIdentity
	}
	groups := map[string]string{}
	reverse := map[string]string{}
	counts := map[string]uint64{}
	for name, node := range c.Entries {
		if node.Type == "file" {
			counts[restoreFileGroup(name, node)]++
		}
	}
	for name, node := range c.Entries {
		if node.Type != "file" {
			continue
		}
		st := state.entries[name]
		group := restoreFileGroup(name, node)
		actual := objectDigest(struct{ Device, Inode uint64 }{uint64(st.Dev), st.Ino})
		if st.Nlink != counts[group] {
			return nil, ErrIdentity
		}
		if previous, exists := groups[group]; exists && previous != actual {
			return nil, ErrIdentity
		}
		groups[group] = actual
		if previous, exists := reverse[actual]; exists && previous != group {
			return nil, ErrIdentity
		}
		reverse[actual] = group
	}
	return state, nil
}

type restoreContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r restoreContextReader) Read(buf []byte) (int, error) {
	if r.ctx.Err() != nil {
		return 0, ErrUnavailable
	}
	return r.r.Read(buf)
}
func compareRestoreFile(ctx context.Context, root *os.Root, name string, node nativeTreeNode, expected io.Reader, state *restoreTargetState) (string, error) {
	st, exists := state.entries[name]
	if !exists {
		return "", ErrIdentity
	}
	f, err := restoreOpenNode(root, name, node)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var before unix.Stat_t
	if unix.Fstat(int(f.Fd()), &before) != nil || !sameRestoreStat(st, before, false) {
		return "", ErrIdentity
	}
	wantHash := sha256.New()
	// A stream visits files sequentially. Reuse one bounded buffer pair rather
	// than allocating 64 KiB and creating GC work for every small file.
	if state.actualBuffer == nil {
		state.actualBuffer = make([]byte, 32<<10)
		state.wantBuffer = make([]byte, 32<<10)
	}
	actualBuf, wantBuf := state.actualBuffer, state.wantBuffer
	actualReader, wantReader := restoreContextReader{ctx, f}, restoreContextReader{ctx, expected}
	for remaining := node.Size; remaining > 0; {
		length := uint64(len(actualBuf))
		if remaining < length {
			length = remaining
		}
		if _, err := io.ReadFull(actualReader, actualBuf[:length]); err != nil {
			return "", ErrIdentity
		}
		if _, err := io.ReadFull(wantReader, wantBuf[:length]); err != nil {
			return "", ErrProtocol
		}
		if !bytes.Equal(actualBuf[:length], wantBuf[:length]) {
			return "", ErrIdentity
		}
		_, _ = wantHash.Write(wantBuf[:length])
		remaining -= length
	}
	var extra [1]byte
	if n, err := actualReader.Read(extra[:]); n != 0 || err != io.EOF {
		return "", ErrIdentity
	}
	if n, err := wantReader.Read(extra[:]); n != 0 || err != io.EOF {
		return "", ErrProtocol
	}
	var after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &after) != nil || !sameRestoreStat(before, after, true) {
		return "", ErrIdentity
	}
	return hex.EncodeToString(wantHash.Sum(nil)), nil
}

func normalizeRestoreTargetTimes(ctx context.Context, root *os.Root, c *restoreCatalog, state *restoreTargetState) error {
	names := make([]string, 0, len(c.Entries)+1)
	for name := range c.Entries {
		names = append(names, name)
	}
	sort.Strings(names)
	names = append(names, ".")
	for _, name := range names {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		node := c.Root
		before := state.root
		if name != "." {
			node = c.Entries[name]
			before = state.entries[name]
		}
		actual, err := inspectRestoreNode(root, name, node, c.ServiceOwner)
		if err != nil || !sameRestoreStat(before, actual, false) {
			return ErrIdentity
		}
		f, err := restoreOpenNode(root, name, node)
		if err != nil {
			return err
		}
		times := []unix.Timespec{{Sec: node.AccessTime.Unix(), Nsec: int64(node.AccessTime.Nanosecond())}, {Sec: node.ModTime.Unix(), Nsec: int64(node.ModTime.Nanosecond())}}
		flags := unix.AT_EMPTY_PATH
		if node.Type == "symlink" {
			flags |= unix.AT_SYMLINK_NOFOLLOW
		}
		if actual.Atim != times[0] {
			err = unix.UtimesNanoAt(int(f.Fd()), "", times, flags)
		}
		if err == nil && node.Type != "symlink" {
			err = f.Sync()
		}
		var after unix.Stat_t
		if err == nil {
			err = unix.Fstat(int(f.Fd()), &after)
		}
		f.Close()
		if err != nil || after.Atim != times[0] || after.Mtim != times[1] || after.Dev != before.Dev || after.Ino != before.Ino || after.Mode != before.Mode || after.Nlink != before.Nlink || after.Uid != before.Uid || after.Gid != before.Gid || after.Size != before.Size {
			return ErrIdentity
		}
		if node.Type == "symlink" {
			parent, err := root.OpenFile(path.Dir(name), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NOATIME, 0)
			if err != nil {
				return ErrIdentity
			}
			err = parent.Sync()
			parent.Close()
			if err != nil {
				return ErrUnavailable
			}
		}
		if name == "." {
			state.root = after
		} else {
			state.entries[name] = after
			if node.Type == "file" && after.Nlink > 1 {
				for alias, old := range state.entries {
					if old.Dev == after.Dev && old.Ino == after.Ino {
						state.entries[alias] = after
					}
				}
			}
		}
	}
	return checkRestoreTargetStable(ctx, root, c, state)
}
func checkRestoreTargetStable(ctx context.Context, root *os.Root, c *restoreCatalog, state *restoreTargetState) error {
	for name, before := range state.entries {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		f, err := restoreOpenNode(root, name, c.Entries[name])
		if err != nil {
			return err
		}
		var after unix.Stat_t
		err = unix.Fstat(int(f.Fd()), &after)
		f.Close()
		if err != nil || !sameRestoreStat(before, after, true) {
			return ErrIdentity
		}
	}
	f, err := restoreOpenNode(root, ".", c.Root)
	if err != nil {
		return err
	}
	defer f.Close()
	var after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &after) != nil || !sameRestoreStat(state.root, after, true) {
		return ErrIdentity
	}
	return nil
}
