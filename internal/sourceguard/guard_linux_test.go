//go:build linux && amd64

package sourceguard

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

func TestBoundaryInIsolatedProcess(t *testing.T) {
	abi, e := ABI()
	if e != nil {
		t.Skip("Landlock ABI >=6 unavailable; no source boundary qualification")
	}
	base := t.TempDir()
	for _, name := range []string{"source", "repository", "runtime", "outside"} {
		if e := os.Mkdir(filepath.Join(base, name), 0o700); e != nil {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"source/approved", "outside/foreign"} {
		if e := os.WriteFile(filepath.Join(base, name), []byte("synthetic-content"), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Symlink(filepath.Join(base, "outside"), filepath.Join(base, "source", "escape")); e != nil {
		t.Fatal(e)
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	var held []*os.File
	for _, path := range []string{filepath.Join(base, "source"), filepath.Join(base, "repository"), filepath.Join(base, "runtime"), self} {
		f, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		held = append(held, f)
	}
	if e := os.Rename(filepath.Join(base, "source"), filepath.Join(base, "held-source")); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(base, "source"), 0o700); e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"probe", "overlap"} {
		cmd := exec.Command(self, "-test.run=^TestBoundaryChild$")
		cmd.ExtraFiles = held
		cmd.Env = []string{"URBACKUPOS_SOURCE_GUARD_CHILD=" + mode, "GUARD_TEST_BASE=" + base, "GUARD_TEST_PORT=" + strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)}
		if output, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("isolated boundary %s failed: %v %s", mode, e, output)
		}
	}
	t.Logf("Landlock ABI %d: held-root read, separate writes, source write/truncate, foreign content, symlink escape and TCP denial checked in child", abi)
}

func TestBoundaryChild(t *testing.T) {
	mode := os.Getenv("URBACKUPOS_SOURCE_GUARD_CHILD")
	if mode == "" {
		return
	}
	base := os.Getenv("GUARD_TEST_BASE")
	files := Files{Source: os.NewFile(3, "source"), Repository: os.NewFile(4, "repository"), Runtime: os.NewFile(5, "runtime"), Binary: os.NewFile(6, "binary")}
	if mode == "overlap" {
		files.Repository = files.Source
		if SealForExec(files) == nil {
			os.Exit(10)
		}
		os.Exit(0)
	}
	// Demonstrate ordinary DAC allows the synthetic outside file beforehand.
	if _, e := os.ReadFile(filepath.Join(base, "outside", "foreign")); e != nil {
		os.Exit(11)
	}
	if SealForExec(files) != nil {
		os.Exit(12)
	}
	// Test-only probes execute on the sealed, locked OS thread, then exit.
	if _, e := os.ReadFile("/proc/self/fd/3/approved"); e != nil {
		os.Exit(13)
	}
	for _, path := range []string{filepath.Join(base, "outside", "foreign"), "/proc/self/fd/3/escape/foreign"} {
		if _, e := os.ReadFile(path); !errors.Is(e, os.ErrPermission) {
			os.Exit(14)
		}
	}
	if e := os.WriteFile("/proc/self/fd/3/approved", []byte("forbidden"), 0o600); !errors.Is(e, os.ErrPermission) {
		os.Exit(15)
	}
	if e := os.Truncate("/proc/self/fd/3/approved", 0); !errors.Is(e, os.ErrPermission) {
		os.Exit(16)
	}
	for _, name := range []string{"repository", "runtime"} {
		if e := os.WriteFile(filepath.Join(base, name, "created"), []byte("allowed"), 0o600); e != nil {
			os.Exit(17)
		}
	}
	port, e := strconv.Atoi(os.Getenv("GUARD_TEST_PORT"))
	if e != nil {
		os.Exit(18)
	}
	fd, e := unix.Socket(unix.AF_INET, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if e != nil {
		os.Exit(19)
	}
	if e := unix.Connect(fd, &unix.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}}); !errors.Is(e, unix.EACCES) {
		os.Exit(20)
	}
	unix.Close(fd)
	os.Exit(0)
}
