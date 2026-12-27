//go:build linux && amd64

package sourceguard

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"

	"ur-backupos/internal/testsupport"
)

// The filter cannot be removed, so it is tried in an own process. A change to
// the own user is refused too: the rule is about the call, not the owner.
func TestDenyOwnerChangeRefusesOnlyChown(t *testing.T) {
	if path := os.Getenv("UBOS_TEST_DENY_OWNER"); path != "" {
		runtime.LockOSThread()
		if DenyOwnerChange() != nil {
			os.Exit(10)
		}
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			os.Exit(11)
		}
		for i, err := range []error{unix.Lchown(path, 65534, 65534), unix.Chown(path, os.Geteuid(), os.Getegid()), unix.Fchown(int(f.Fd()), 0, 0), unix.Fchownat(unix.AT_FDCWD, path, 1, 1, unix.AT_SYMLINK_NOFOLLOW)} {
			if !errors.Is(err, os.ErrPermission) || err != unix.EPERM {
				os.Exit(12 + i)
			}
		}
		// Every other metadata call keeps its own result.
		if unix.Chmod(path, 0o640) != nil || unix.Chmod(path+"-missing", 0o640) != unix.ENOENT || unix.Setxattr(path, "invalid", nil, 0) != unix.EOPNOTSUPP {
			os.Exit(20)
		}
		// Inherited through exec: the engine is started this way.
		if unix.Exec("/usr/bin/chown", []string{"chown", "65534", path}, nil) != nil {
			os.Exit(21)
		}
	}
	path := filepath.Join(testsupport.TempDir(t), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestDenyOwnerChangeRefusesOnlyChown$")
	command.Env = append(os.Environ(), "UBOS_TEST_DENY_OWNER="+path)
	out, err := command.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatal(err, string(out))
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatal(info, err)
	}
}
