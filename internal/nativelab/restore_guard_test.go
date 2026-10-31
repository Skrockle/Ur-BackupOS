//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/restoreview"
	"ur-backupos/internal/sourceguard"

	"golang.org/x/sys/unix"
)

func TestNativeRestoreBoundaryPreservesRepositoryAndOriginal(t *testing.T) {
	l := newLab(t)
	if _, err := sourceguard.ABI(); err != nil {
		t.Fatal("explicit restore boundary qualification requires Landlock ABI >=6")
	}
	source := filepath.Join(l.root, "source")
	generateDataset(t, source)
	want, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	l.run(t, 0, "init", "--repository-version", "2")
	point := l.backup(t)
	repoBefore, err := manifest(l.repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, filepath.Join(l.root, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	// A live same-name replacement must remain unchanged throughout restores.
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "original-marker"), []byte("synthetic-must-survive"), 0600); err != nil {
		t.Fatal(err)
	}
	originalRoot, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	parentMounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := nativeexec.OpenBinary(l.bin, resticDigest)
	if err != nil {
		t.Fatal(err)
	}
	defer binary.Close()
	run := func(name string, expected int, arguments func(string) []string) string {
		t.Helper()
		target := filepath.Join(l.root, name)
		if err := os.Mkdir(target, 0700); err != nil {
			t.Fatal(err)
		}
		if name == "nonempty-target-attack" {
			if err := os.WriteFile(filepath.Join(target, "unrelated"), []byte("synthetic-preserved"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		var held []*os.File
		for _, path := range []string{l.repo, target, filepath.Join(l.root, "tmp"), filepath.Join(l.repo, "locks")} {
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			held = append(held, f)
		}
		limit := time.Minute
		if name == "snapshot-delete-attack" {
			limit = 2 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		c, err := l.command(ctx, "version")
		if err != nil {
			t.Fatal(err)
		}
		defer c.reader.Close()
		c.cmd.Path = self
		c.cmd.Args = []string{self, "-test.run=^TestNativeRestoreGuardExecHelper$", "--", "--repo", "/repository", "--password-file", "/proc/self/fd/4", "--json", "--no-cache"}
		c.cmd.Args = append(c.cmd.Args, arguments(target)...)
		c.cmd.ExtraFiles = append([]*os.File{binary, c.reader}, held...)
		if name == "lock-binding-attack" {
			c.cmd.ExtraFiles[5] = held[1]
		}
		c.cmd.SysProcAttr, err = restoreview.Attributes()
		if err != nil {
			t.Fatal(err)
		}
		c.cmd.Env = append(c.cmd.Env, "URBACKUPOS_NATIVE_RESTORE_EXEC=1", "TZ=UTC")
		if name == "metadata-probe" {
			c.cmd.Env = append(c.cmd.Env, "URBACKUPOS_RESTORE_VIEW_PROBE=1")
		}
		runtime.LockOSThread()
		func() {
			defer runtime.UnlockOSThread()
			err = c.cmd.Start()
			if err != nil {
				return
			}
			joined := false
			defer func() {
				if !joined {
					c.cmd.Process.Kill()
					c.cmd.Wait()
				}
			}()
			if name == "restore-target" {
				inspectStoppedRestoreEngine(t, c.cmd.Process.Pid, binary)
			}
			err = c.cmd.Wait()
			joined = true
		}()
		code := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal("restore helper failed before native execution")
			}
			code = exit.ExitCode()
		}
		if bytes.Contains(c.out.Bytes(), bytes.TrimSpace(l.password)) || bytes.Contains(c.stderr.Bytes(), bytes.TrimSpace(l.password)) {
			t.Fatal("secret in confined native output")
		}
		if code != expected || !nativeexec.GroupQuiet(c.cmd.Process.Pid) {
			t.Logf("bounded synthetic native diagnostic: %.4096s", c.stderr.Bytes())
			t.Fatalf("confined restore %s: expected quiescent exit %d, got %d (output withheld)", name, expected, code)
		}
		if name == "snapshot-delete-attack" && !bytes.Contains(c.stderr.Bytes(), []byte("read-only file system")) {
			t.Fatal("deletion attack did not reach repository read-only denial")
		}
		return target
	}
	beforeRejected, err := os.ReadDir(filepath.Join(l.root, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	run("lock-binding-attack", 124, func(string) []string { return []string{"version"} })
	occupied := run("nonempty-target-attack", 124, func(string) []string { return []string{"version"} })
	if data, err := os.ReadFile(filepath.Join(occupied, "unrelated")); err != nil || string(data) != "synthetic-preserved" {
		t.Fatal("rejected occupied target changed", err)
	}
	afterRejected, err := os.ReadDir(filepath.Join(l.root, "tmp"))
	if err != nil || len(beforeRejected) != len(afterRejected) {
		t.Fatal("rejected setup created runtime artifacts", err)
	}
	run("metadata-probe", 0, func(string) []string { return []string{"version"} })
	target := run("restore-target", 0, func(string) []string {
		return []string{"restore", point.SnapshotID + ":" + source, "--target", "/target/content", "--verify", "--overwrite", "never"}
	})
	got, err := manifest(filepath.Join(target, "content"))
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("confined restore manifest differs", err)
	}
	a, err := os.Stat(filepath.Join(target, "content", "hardlink.txt"))
	b, otherErr := os.Stat(filepath.Join(target, "content", "small/file-000.txt"))
	if err != nil || otherErr != nil || !os.SameFile(a, b) {
		t.Fatal("confined restore lost native hardlink identity")
	}
	// These intentionally wrong native arguments exercise the kernel boundary,
	// not a future public restore-plan decoder. Normal native locks stay enabled.
	run("repo-write-attack", 1, func(string) []string {
		return []string{"restore", point.SnapshotID + ":" + source, "--target", "/repository/forbidden-target", "--verify", "--overwrite", "never"}
	})
	run("source-write-attack", 1, func(string) []string {
		return []string{"restore", point.SnapshotID + ":" + source, "--target", source, "--verify", "--overwrite", "never"}
	})
	run("snapshot-delete-attack", -1, func(string) []string {
		return []string{"forget", point.SnapshotID}
	})
	// The deliberately killed attack used a normal host-PID native lock.
	// Wait and the process group were checked before stale-only unlock.
	l.run(t, 0, "unlock")
	marker, err := os.ReadFile(filepath.Join(source, "original-marker"))
	if err != nil || string(marker) != "synthetic-must-survive" {
		t.Fatal("confined restore changed original replacement", err)
	}
	currentRoot, err := os.Stat(source)
	if err != nil || originalRoot.Mode() != currentRoot.Mode() || !originalRoot.ModTime().Equal(currentRoot.ModTime()) {
		t.Fatal("original root metadata changed", err)
	}
	currentMounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil || !bytes.Equal(parentMounts, currentMounts) {
		t.Fatal("parent mount view changed", err)
	}
	repoAfter, err := manifest(l.repo)
	if err != nil || !reflect.DeepEqual(repoBefore, repoAfter) {
		t.Fatal("confined restore or attacks changed repository", err)
	}
	l.run(t, 0, "check", "--read-data")
	t.Logf("actual pinned restic restore under distinct private user/mount/network view and read-only repository/verified locks-child/writable isolated target rights: %d manifest entries, content/mode/mtime/xattr/symlink/hardlink verified; normal native locks enabled; repository/source writes and snapshot deletion denied; repository bytes and original preserved", len(got))
}

func TestNativeRestoreGuardExecHelper(t *testing.T) {
	if os.Getenv("URBACKUPOS_NATIVE_RESTORE_EXEC") != "1" {
		return
	}
	f := sourceguard.RestoreFiles{Binary: os.NewFile(3, "binary"), Repository: os.NewFile(5, "repository"), Target: os.NewFile(6, "target"), Runtime: os.NewFile(7, "runtime"), RepositoryLocks: os.NewFile(8, "locks")}
	var arguments []string
	for i, argument := range os.Args {
		if argument == "--" {
			arguments = append([]string{"restic"}, os.Args[i+1:]...)
			break
		}
	}
	environment := []string{"HOME=/scratch", "TMPDIR=/scratch", "PATH=/", "GOMAXPROCS=2", "TZ=UTC"}
	if len(arguments) < 2 || nativeexec.VerifyBinary(f.Binary, resticDigest) != nil {
		os.Exit(126)
	}
	var setupErr error
	f, setupErr = restoreview.Enter(f)
	if setupErr != nil {
		os.Stderr.WriteString(setupErr.Error())
		os.Exit(124)
	}
	if os.Getenv("URBACKUPOS_RESTORE_VIEW_PROBE") == "1" {
		probeRestoreView(f)
	}
	if unix.CloseRange(9, ^uint(0), unix.CLOSE_RANGE_CLOEXEC) != nil || sourceguard.SealRestoreForExec(f) != nil {
		os.Exit(126)
	}
	err := unix.Exec("/engine", arguments, environment)
	runtime.KeepAlive(f)
	if err != nil {
		os.Exit(127)
	}
}

func probeRestoreView(f sourceguard.RestoreFiles) {
	// Test-only checks run on Enter's locked trusted setup thread and exit. The
	// metadata checks intentionally precede Landlock to prove the mount boundary.
	for _, fd := range []int{3, 5, 6, 7, 8} {
		var status unix.Stat_t
		if !errors.Is(unix.Fstat(fd, &status), unix.EBADF) {
			os.Exit(90)
		}
	}
	for _, path := range []string{"/proc/1/root", "/proc/self/root", "/proc/sys", "/home"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			os.Exit(91)
		}
	}
	if err := os.Chmod("/repository/config", 0600); !errors.Is(err, unix.EROFS) {
		os.Exit(92)
	}
	if err := unix.Fchmod(int(f.Repository.Fd()), 0700); !errors.Is(err, unix.EROFS) {
		os.Exit(93)
	}
	if err := unix.Fchmod(int(f.Binary.Fd()), 0700); !errors.Is(err, unix.EROFS) {
		os.Exit(94)
	}
	if err := unix.Setxattr("/repository/config", "user.restore-forbidden", []byte("synthetic"), 0); !errors.Is(err, unix.EROFS) {
		os.Exit(95)
	}
	if err := os.Chtimes("/repository/config", time.Unix(1, 0), time.Unix(1, 0)); !errors.Is(err, unix.EROFS) {
		os.Exit(96)
	}
	if err := os.Chown("/repository/config", os.Geteuid(), os.Getegid()); !errors.Is(err, unix.EROFS) {
		os.Exit(97)
	}
	if err := os.Mkdir("/forbidden", 0700); !errors.Is(err, unix.EROFS) {
		os.Exit(98)
	}
	for _, path := range []string{"/repository/locks/probe", "/target/probe", "/scratch/probe"} {
		if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
			os.Exit(99)
		}
	}
	if os.Remove("/repository/locks/probe") != nil {
		os.Exit(100)
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps, empty [2]unix.CapUserData
	if unix.Capget(&header, &caps[0]) != nil || caps != empty || os.Geteuid() == 0 {
		os.Exit(101)
	}
	if value, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); err != nil || value != 1 {
		os.Exit(102)
	}
	udp, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		os.Exit(103)
	}
	if unix.Sendto(udp, []byte("synthetic-loopback"), 0, &unix.SockaddrInet4{Port: 9, Addr: [4]byte{127, 0, 0, 1}}) == nil {
		os.Exit(104)
	}
	unix.Close(udp)
	program, err := os.ReadFile("/engine")
	if err != nil {
		os.Exit(105)
	}
	if os.WriteFile("/target/untrusted-executable", program, 0700) != nil {
		os.Exit(106)
	}
	if err := unix.Exec("/target/untrusted-executable", []string{"restic", "forbidden-exec-probe"}, nil); !errors.Is(err, unix.EACCES) {
		os.Exit(107)
	}
	os.Exit(0)
}

func inspectStoppedRestoreEngine(t *testing.T, pid int, binary *os.File) {
	t.Helper()
	held, err := binary.Stat()
	if err != nil {
		t.Fatal(err)
	}
	pidfd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pidfd)
	until := time.Now().Add(5 * time.Second)
	stopped := false
	for time.Now().Before(until) {
		current, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
		if err == nil && os.SameFile(held, current) {
			if err := unix.PidfdSendSignal(pidfd, unix.SIGSTOP, nil, 0); err != nil {
				t.Fatal(err)
			}
			stopped = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !stopped {
		t.Fatal("native restore engine was not observed before completion")
	}
	defer unix.PidfdSendSignal(pidfd, unix.SIGCONT, nil, 0)
	var status []byte
	for time.Now().Before(until) {
		status, err = os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(status), "State:\tT") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !strings.Contains(string(status), "State:\tT") {
		t.Fatal("native stop was not confirmed")
	}
	current, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || !os.SameFile(held, current) {
		t.Fatal("stopped process changed native engine")
	}
	checked := 0
	for _, line := range strings.Split(string(status), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		switch fields[0] {
		case "CapInh:", "CapPrm:", "CapEff:", "CapAmb:":
			value, err := strconv.ParseUint(fields[1], 16, 64)
			if err != nil || value != 0 {
				t.Fatal("native engine retained namespace capabilities")
			}
			checked++
		case "NoNewPrivs:":
			if fields[1] != "1" {
				t.Fatal("native engine lost no-new-privileges")
			}
			checked++
		}
	}
	if checked != 5 {
		t.Fatal("native privilege evidence incomplete")
	}
	for _, kind := range []string{"user", "mnt", "net", "pid"} {
		parent, err := os.Stat("/proc/self/ns/" + kind)
		if err != nil {
			t.Fatal(err)
		}
		child, err := os.Stat(fmt.Sprintf("/proc/%d/ns/%s", pid, kind))
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(parent, child) != (kind == "pid") {
			t.Fatal("native namespace profile changed", kind)
		}
	}
	root, err := os.Open(fmt.Sprintf("/proc/%d/root", pid))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var filesystem unix.Statfs_t
	if unix.Fstatfs(int(root.Fd()), &filesystem) != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		t.Fatal("native filesystem root is not read-only")
	}
	t.Log("actual restic engine stopped via pidfd and confirmed State T/executable before inspection: zero permitted/effective/inheritable/ambient capabilities, no-new-privileges, distinct user/mount/network namespaces, original PID namespace, read-only private root")
}
