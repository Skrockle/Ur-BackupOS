//go:build linux && amd64

package sourceguard

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unsafe"
	"ur-backupos/internal/privatefs"

	"golang.org/x/sys/unix"
)

func ABI() (int, error) {
	version, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 || version < 6 {
		return 0, ErrBoundary
	}
	return int(version), nil
}

const read = unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR
const write = read | unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_REFER | unix.LANDLOCK_ACCESS_FS_TRUNCATE
const handled = write | unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK | unix.LANDLOCK_ACCESS_FS_MAKE_FIFO | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK | unix.LANDLOCK_ACCESS_FS_MAKE_SYM | unix.LANDLOCK_ACCESS_FS_IOCTL_DEV

func directoryName(file *os.File) (string, error) {
	if file == nil {
		return "", ErrBoundary
	}
	identity, e := file.Stat()
	if e != nil || !identity.IsDir() {
		return "", ErrBoundary
	}
	name, e := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10))
	if e != nil || !filepath.IsAbs(name) || filepath.Clean(name) != name || name == "/" {
		return "", ErrBoundary
	}
	canonical, e := filepath.EvalSymlinks(name)
	if e != nil || canonical != name {
		return "", ErrBoundary
	}
	current, e := os.Lstat(name)
	if e != nil || !os.SameFile(identity, current) {
		return "", ErrBoundary
	}
	return name, nil
}

func overlap(a, b string) bool {
	rel, e := filepath.Rel(a, b)
	return e == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// SealForExec permanently restricts the calling OS thread and its descendants.
// Call ONLY in an isolated launcher. On success the thread remains locked: the
// caller must immediately syscall.Exec on this thread or exit the process.
// Never continue ordinary Go work, unlock the thread, or use os/exec afterward.
// On ANY error the launcher must exit, never run the engine without the boundary.
func SealForExec(files Files) error {
	return sealForExec(files, nil)
}

// SealRestoreForExec must only run in a dedicated unprivileged launcher.
// The calling thread stays locked on success and must exec or exit immediately.
// Repository data stays read-only; only its verified locks child is writable.
// Symlink creation is allowed solely in Target, never in Runtime or Repository.
// A prepared private filesystem view is mandatory; this does not create it.
func SealRestoreForExec(files RestoreFiles) error {
	for _, role := range []struct {
		file             *os.File
		readonly, noexec bool
	}{
		{files.Repository, true, true}, {files.Binary, true, false},
		{files.RepositoryLocks, false, true}, {files.Target, false, true}, {files.Runtime, false, true},
	} {
		var status unix.Statfs_t
		if role.file == nil || unix.Fstatfs(int(role.file.Fd()), &status) != nil || (status.Flags&unix.ST_RDONLY != 0) != role.readonly || (status.Flags&unix.ST_NOEXEC != 0) != role.noexec {
			return ErrBoundary
		}
	}
	return sealForExec(Files{Source: files.Repository, Repository: files.Target, Runtime: files.Runtime, Binary: files.Binary}, &files)
}

// ValidateRestoreFiles validates held roots without changing thread rights.
// It neither grants execution nor establishes a namespace or process boundary.
func ValidateRestoreFiles(files RestoreFiles) error {
	var names []string
	for _, file := range []*os.File{files.Repository, files.Target, files.Runtime} {
		name, err := directoryName(file)
		if err != nil {
			return ErrBoundary
		}
		for _, prior := range names {
			if overlap(name, prior) || overlap(prior, name) {
				return ErrBoundary
			}
		}
		names = append(names, name)
	}
	for _, file := range []*os.File{files.Repository, files.RepositoryLocks, files.Target, files.Runtime} {
		if file == nil {
			return ErrBoundary
		}
		info, err := file.Stat()
		if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
			return ErrBoundary
		}
	}
	lockName, err := directoryName(files.RepositoryLocks)
	held, he := files.RepositoryLocks.Stat()
	current, ce := os.Lstat(filepath.Join(names[0], "locks"))
	if err != nil || he != nil || ce != nil || lockName != filepath.Join(names[0], "locks") || !current.IsDir() || !os.SameFile(current, held) {
		return ErrBoundary
	}
	return nil
}

func sealForExec(files Files, restore *RestoreFiles) error {
	runtime.LockOSThread()
	ok := false
	defer func() {
		if !ok {
			runtime.UnlockOSThread()
		}
	}()
	if _, e := ABI(); e != nil {
		return ErrBoundary
	}
	if restore != nil {
		if os.Geteuid() == 0 {
			return ErrBoundary
		}
		header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
		var caps [2]unix.CapUserData
		if unix.Capget(&header, &caps[0]) != nil {
			return ErrBoundary
		}
		for _, cap := range caps {
			if cap.Effective != 0 || cap.Permitted != 0 {
				return ErrBoundary
			}
		}
		var empty [2]unix.CapUserData
		if unix.Capset(&header, &empty[0]) != nil || unix.Capget(&header, &caps[0]) != nil || caps != empty {
			return ErrBoundary
		}
	}
	var names []string
	for _, file := range []*os.File{files.Source, files.Repository, files.Runtime} {
		name, e := directoryName(file)
		if e != nil {
			return ErrBoundary
		}
		for _, prior := range names {
			if overlap(name, prior) || overlap(prior, name) {
				return ErrBoundary
			}
		}
		names = append(names, name)
	}
	if restore != nil {
		if ValidateRestoreFiles(*restore) != nil {
			return ErrBoundary
		}
	}
	if files.Binary == nil {
		return ErrBoundary
	}
	info, e := files.Binary.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return ErrBoundary
	}
	attr := unix.LandlockRulesetAttr{Handled_access_fs: handled, Handled_access_net: unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP, Scoped: unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return ErrBoundary
	}
	defer unix.Close(int(fd))
	for i, file := range []*os.File{files.Source, files.Repository, files.Runtime, files.Binary} {
		rights := uint64(read)
		if i == 1 || i == 2 {
			rights = write
		}
		if restore != nil && i == 1 {
			rights |= unix.LANDLOCK_ACCESS_FS_MAKE_SYM
		}
		if i == 3 {
			rights = unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_READ_FILE
		}
		rule := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(file.Fd())}
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, fd, unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
			return ErrBoundary
		}
		runtime.KeepAlive(file)
	}
	if restore != nil {
		rule := unix.LandlockPathBeneathAttr{Allowed_access: write, Parent_fd: int32(restore.RepositoryLocks.Fd())}
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, fd, unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 {
			return ErrBoundary
		}
		runtime.KeepAlive(restore)
	}
	if unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil {
		return ErrBoundary
	}
	_, _, errno = unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0)
	runtime.KeepAlive(files)
	if errno != 0 {
		return ErrBoundary
	}
	ok = true
	return nil
}
