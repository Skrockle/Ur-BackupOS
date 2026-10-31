//go:build linux && amd64

package sourceguard

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRestoreBoundaryInIsolatedProcess(t *testing.T) {
	if _, err := ABI(); err != nil || os.Geteuid() == 0 {
		t.Skip("unprivileged Landlock ABI >=6 required; no restore qualification")
	}
	base := t.TempDir()
	for _, name := range []string{"repository", "repository/locks", "target", "runtime", "outside"} {
		if err := os.Mkdir(filepath.Join(base, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"repository/data", "outside/original"} {
		if err := os.WriteFile(filepath.Join(base, name), []byte("synthetic-preserved"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(base, "outside"), filepath.Join(base, "target/escape")); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "target/untrusted-program"), program, 0700); err != nil {
		t.Fatal(err)
	}
	var held []*os.File
	for _, path := range []string{"repository", "target", "runtime", self, "repository/locks"} {
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		held = append(held, f)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, mode := range []string{"probe", "lock-alias", "target-overlap", "missing-lock", "source-profile"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, self, "-test.run=^TestRestoreBoundaryChild$")
			cmd.ExtraFiles = held
			cmd.Env = []string{"URBACKUPOS_RESTORE_GUARD_CHILD=" + mode, "RESTORE_TEST_BASE=" + base, "RESTORE_TEST_PORT=" + strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)}
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("isolated restore boundary %s: %v %s", mode, err, output)
			}
		})
	}
	for _, name := range []string{"repository/data", "outside/original"} {
		data, err := os.ReadFile(filepath.Join(base, name))
		if err != nil || string(data) != "synthetic-preserved" {
			t.Fatal("original content changed", name, err)
		}
	}
}

func TestRestoreBoundaryChild(t *testing.T) {
	mode := os.Getenv("URBACKUPOS_RESTORE_GUARD_CHILD")
	if mode == "" {
		return
	}
	f := RestoreFiles{Repository: os.NewFile(3, "repository"), Target: os.NewFile(4, "target"), Runtime: os.NewFile(5, "runtime"), Binary: os.NewFile(6, "binary"), RepositoryLocks: os.NewFile(7, "locks")}
	switch mode {
	case "lock-alias":
		f.RepositoryLocks = f.Target
	case "target-overlap":
		f.Target = f.Repository
	case "missing-lock":
		f.RepositoryLocks = nil
	case "source-profile":
		if SealForExec(Files{Source: f.Repository, Repository: f.Target, Runtime: f.Runtime, Binary: f.Binary}) != nil {
			os.Exit(60)
		}
		if err := os.Symlink("data", "/proc/self/fd/4/source-profile-symlink"); !errors.Is(err, os.ErrPermission) {
			os.Exit(61)
		}
		os.Exit(0)
	}
	// The public restore entry refuses ordinary writable host mounts. The lower
	// level policy below is tested separately; it cannot claim metadata isolation.
	if SealRestoreForExec(f) == nil {
		os.Exit(78)
	}
	if mode != "probe" {
		if ValidateRestoreFiles(f) == nil {
			os.Exit(62)
		}
		os.Exit(0)
	}
	if sealForExec(Files{Source: f.Repository, Repository: f.Target, Runtime: f.Runtime, Binary: f.Binary}, &f) != nil {
		os.Exit(63)
	}
	// Test-only operations stay on the locked restricted thread, then exit.
	if data, err := os.ReadFile("/proc/self/fd/3/data"); err != nil || string(data) != "synthetic-preserved" {
		os.Exit(64)
	}
	for _, path := range []string{"/proc/self/fd/3/data", filepath.Join(os.Getenv("RESTORE_TEST_BASE"), "outside/original"), "/proc/self/fd/4/escape/original"} {
		if err := os.WriteFile(path, []byte("forbidden"), 0600); !errors.Is(err, os.ErrPermission) {
			os.Exit(65)
		}
	}
	if err := os.Remove("/proc/self/fd/3/data"); !errors.Is(err, os.ErrPermission) {
		os.Exit(66)
	}
	if err := os.Rename("/proc/self/fd/3/data", "/proc/self/fd/3/replaced"); !errors.Is(err, os.ErrPermission) {
		os.Exit(67)
	}
	for _, path := range []string{"/proc/self/fd/7/reader-lock", "/proc/self/fd/4/restored", "/proc/self/fd/5/scratch"} {
		if err := os.WriteFile(path, []byte("allowed"), 0600); err != nil {
			os.Exit(68)
		}
	}
	if err := os.Remove("/proc/self/fd/7/reader-lock"); err != nil {
		os.Exit(69)
	}
	if err := os.Symlink("restored", "/proc/self/fd/4/restored-link"); err != nil {
		os.Exit(70)
	}
	if err := os.Link("/proc/self/fd/4/restored", "/proc/self/fd/4/restored-hardlink"); err != nil {
		os.Exit(71)
	}
	for _, path := range []string{"/proc/self/fd/5/scratch-link", "/proc/self/fd/7/lock-link"} {
		if err := os.Symlink("restored", path); !errors.Is(err, os.ErrPermission) {
			os.Exit(72)
		}
	}
	if err := unix.Mkfifo("/proc/self/fd/4/forbidden-fifo", 0600); !errors.Is(err, unix.EACCES) {
		os.Exit(73)
	}
	port, err := strconv.Atoi(os.Getenv("RESTORE_TEST_PORT"))
	if err != nil {
		os.Exit(74)
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		os.Exit(75)
	}
	if err := unix.Connect(fd, &unix.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}}); !errors.Is(err, unix.EACCES) {
		os.Exit(76)
	}
	unix.Close(fd)
	if err := unix.Exec("/proc/self/fd/4/untrusted-program", []string{"forbidden"}, nil); !errors.Is(err, unix.EACCES) {
		os.Exit(77)
	}
	os.Exit(0)
}
