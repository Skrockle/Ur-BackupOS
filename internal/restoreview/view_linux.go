//go:build linux && amd64

package restoreview

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/sourceguard"

	"golang.org/x/sys/unix"
)

// Attributes belongs only on an explicitly owned dedicated launcher command.
// Its caller must hold the creating OS thread through Wait (Pdeathsig contract).
// Namespace capabilities are temporary, never capabilities in the host user NS.
func Attributes() (*syscall.SysProcAttr, error) {
	uid, gid := os.Geteuid(), os.Getegid()
	if uid <= 0 || gid <= 0 {
		return nil, ErrView
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if unix.Capget(&header, &caps[0]) != nil {
		return nil, ErrView
	}
	for _, cap := range caps {
		if cap.Effective != 0 || cap.Permitted != 0 {
			return nil, ErrView
		}
	}
	return &syscall.SysProcAttr{
		Setpgid: true, Pdeathsig: unix.SIGKILL,
		Cloneflags:                 unix.CLONE_NEWUSER | unix.CLONE_NEWNS | unix.CLONE_NEWNET,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}},
		GidMappingsEnableSetgroups: false,
		AmbientCaps:                []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_SYS_CHROOT},
	}, nil
}

func ownNamespace() bool {
	if os.Getpid() <= 1 || os.Getppid() <= 0 || os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return false
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	want := uint32(1<<unix.CAP_SYS_ADMIN | 1<<unix.CAP_SYS_CHROOT)
	if unix.Capget(&header, &caps[0]) != nil || caps[0].Effective != want || caps[0].Permitted != want || caps[1].Effective != 0 || caps[1].Permitted != 0 {
		return false
	}
	for _, mapping := range []struct {
		name string
		id   int
	}{{"uid_map", os.Geteuid()}, {"gid_map", os.Getegid()}} {
		data, err := os.ReadFile("/proc/self/" + mapping.name)
		want := strconv.Itoa(mapping.id)
		parts := strings.Fields(string(data))
		if err != nil || len(data) > 1024 || len(parts) != 3 || parts[0] != want || parts[1] != want || parts[2] != "1" {
			return false
		}
	}
	var current unix.Stat_t
	if unix.Stat("/proc/self/ns/user", &current) != nil {
		return false
	}
	for _, kind := range []string{"mnt", "net"} {
		fd, err := unix.Open("/proc/self/ns/"+kind, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return false
		}
		owner, err := unix.IoctlRetInt(fd, unix.NS_GET_USERNS)
		unix.Close(fd)
		if err != nil {
			return false
		}
		var owned unix.Stat_t
		err = unix.Fstat(owner, &owned)
		unix.Close(owner)
		if err != nil || owned.Dev != current.Dev || owned.Ino != current.Ino {
			return false
		}
	}
	return true
}

func bind(source, target string, readonly, execute bool) error {
	if err := unix.Mount(source, target, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("%w: attach (%s)", ErrView, err)
	}
	var original unix.Statfs_t
	if unix.Statfs(target, &original) != nil {
		return ErrView
	}
	flags := uintptr(unix.MS_BIND | unix.MS_REMOUNT | unix.MS_NOSUID | unix.MS_NODEV)
	if original.Flags&unix.ST_RELATIME != 0 {
		flags |= unix.MS_RELATIME
	}
	if original.Flags&unix.ST_NOATIME != 0 {
		flags |= unix.MS_NOATIME
	}
	if original.Flags&unix.ST_NODIRATIME != 0 {
		flags |= unix.MS_NODIRATIME
	}
	if readonly {
		flags |= unix.MS_RDONLY
	}
	if !execute {
		flags |= unix.MS_NOEXEC
	}
	if err := unix.Mount("", target, "", flags, ""); err != nil {
		return fmt.Errorf("%w: remount (%s)", ErrView, err)
	}
	var status unix.Statfs_t
	if unix.Statfs(target, &status) != nil || (status.Flags&unix.ST_RDONLY != 0) != readonly {
		return ErrView
	}
	return nil
}

// An inherited FD can still reference the parent's mount object. The kernel
// refuses to bind such a mount into this new namespace. Reopen in the cloned
// view and verify inode identity before using a held FD as the mount source.
func reopen(file *os.File) (*os.File, error) {
	name, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", file.Fd()))
	if err != nil || !filepath.IsAbs(name) || filepath.Clean(name) != name {
		return nil, ErrView
	}
	canonical, err := filepath.EvalSymlinks(name)
	if err != nil || canonical != name {
		return nil, ErrView
	}
	opened, err := os.Open(name)
	if err != nil {
		return nil, ErrView
	}
	prior, pe := file.Stat()
	current, ce := opened.Stat()
	if pe != nil || ce != nil || !os.SameFile(prior, current) {
		opened.Close()
		return nil, ErrView
	}
	return opened, nil
}

// Enter changes only a dedicated child created by Attributes. It must never be
// called in a controller or normal worker. On any error the caller MUST exit,
// never continue, unlock its OS thread, retry or execute without this view.
// On success it stays locked; apply the Landlock/FD whitelist then exec directly.
// The original Files are consumed and closed before namespace capabilities drop.
func Enter(files Files) (Files, error) {
	runtime.LockOSThread()
	if !ownNamespace() {
		return Files{}, fmt.Errorf("%w: namespace", ErrView)
	}
	if sourceguard.ValidateRestoreFiles(files) != nil {
		return Files{}, fmt.Errorf("%w: roots", ErrView)
	}
	if nativeexec.VerifyBinary(files.Binary, nativeexec.ResticLinuxAMD64Digest) != nil {
		return Files{}, fmt.Errorf("%w: engine", ErrView)
	}
	// Empty is a defensive check, not proof of fresh target creation/admission.
	// The later shared destination owner must supply that independent authority.
	target, err := os.Open(fmt.Sprintf("/proc/self/fd/%d", files.Target.Fd()))
	if err != nil {
		return Files{}, fmt.Errorf("%w: target", ErrView)
	}
	entries, readErr := target.ReadDir(1)
	closeErr := target.Close()
	if len(entries) != 0 || readErr != io.EOF || closeErr != nil {
		return Files{}, fmt.Errorf("%w: target", ErrView)
	}
	// A new mount namespace owned by the current new user namespace was verified
	// above. Never perform a mount before making its propagation recursively private.
	if unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, "") != nil {
		return Files{}, fmt.Errorf("%w: propagation", ErrView)
	}
	root, err := os.MkdirTemp(fmt.Sprintf("/proc/self/fd/%d", files.Runtime.Fd()), "restore-view-")
	if err != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	options := fmt.Sprintf("mode=0700,size=16m,nr_inodes=128,uid=%d,gid=%d", os.Geteuid(), os.Getegid())
	if unix.Mount("tmpfs", root, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, options) != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	for _, name := range []string{"repository", "target", "scratch", "proc", "proc/self", "proc/self/fd"} {
		if os.Mkdir(filepath.Join(root, name), 0700) != nil {
			return Files{}, fmt.Errorf("%w: setup", ErrView)
		}
	}
	f, err := os.OpenFile(filepath.Join(root, "engine"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	if f.Close() != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	for _, mount := range []struct {
		file              *os.File
		path              string
		readonly, execute bool
	}{
		{files.Binary, "engine", true, true},
		{files.Repository, "repository", true, false},
		{files.RepositoryLocks, "repository/locks", false, false},
		{files.Target, "target", false, false},
		{files.Runtime, "scratch", false, false},
	} {
		held, err := reopen(mount.file)
		if err != nil {
			return Files{}, fmt.Errorf("%w: reopen-%s", ErrView, mount.path)
		}
		defer held.Close()
		if err := bind(fmt.Sprintf("/proc/self/fd/%d", held.Fd()), filepath.Join(root, mount.path), mount.readonly, mount.execute); err != nil {
			return Files{}, fmt.Errorf("%w: bind-%s (%v)", ErrView, mount.path, err)
		}
	}
	if bind("/proc/self/fd", filepath.Join(root, "proc/self/fd"), true, false) != nil {
		return Files{}, fmt.Errorf("%w: proc", ErrView)
	}
	if unix.Mount("", root, "", unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "") != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	if unix.Chroot(root) != nil || unix.Chdir("/") != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	var opened []*os.File
	for _, name := range []string{"/repository", "/repository/locks", "/target", "/scratch", "/engine"} {
		f, err := os.Open(name)
		if err != nil {
			for _, prior := range opened {
				prior.Close()
			}
			return Files{}, fmt.Errorf("%w: setup", ErrView)
		}
		opened = append(opened, f)
	}
	for _, original := range []*os.File{files.Repository, files.RepositoryLocks, files.Target, files.Runtime, files.Binary} {
		if original.Close() != nil {
			return Files{}, fmt.Errorf("%w: setup", ErrView)
		}
	}
	// No inherited descriptor may retain a writable host mount view of the repo.
	// Returned FDs refer only to the new mounts. Ambient and thread capabilities
	// are removed before nativeexec/Landlock handoff; UID stays non-root.
	if unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0) != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var empty, observed [2]unix.CapUserData
	if unix.Capset(&header, &empty[0]) != nil || unix.Capget(&header, &observed[0]) != nil || observed != empty || unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil {
		return Files{}, fmt.Errorf("%w: setup", ErrView)
	}
	out := Files{Repository: opened[0], RepositoryLocks: opened[1], Target: opened[2], Runtime: opened[3], Binary: opened[4]}
	if sourceguard.ValidateRestoreFiles(out) != nil || nativeexec.VerifyBinary(out.Binary, nativeexec.ResticLinuxAMD64Digest) != nil {
		return Files{}, fmt.Errorf("%w: view-roots", ErrView)
	}
	return out, nil
}
