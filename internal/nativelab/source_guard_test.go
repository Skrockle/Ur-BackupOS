//go:build linux && amd64

package nativelab

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/sourceguard"
	"ur-backupos/internal/sourceprofile"

	"golang.org/x/sys/unix"
)

func TestNativeSourceGuardBackupAndForeignReadDenial(t *testing.T) {
	l := newLab(t)
	abi, e := sourceguard.ABI()
	if e != nil {
		t.Fatal("explicit native source qualification requires Landlock ABI >=6")
	}
	source, outside := filepath.Join(l.root, "source"), filepath.Join(l.root, "outside")
	for _, path := range []string{filepath.Join(source, "payload"), outside} {
		if e := os.Mkdir(path, 0o700); e != nil {
			t.Fatal(e)
		}
	}
	for path, content := range map[string]string{filepath.Join(source, "payload", "approved.txt"): "synthetic-approved", filepath.Join(outside, "foreign.txt"): "synthetic-outside-must-not-be-opened"} {
		if e := os.WriteFile(path, []byte(content), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Symlink(outside, filepath.Join(source, "outside-link")); e != nil {
		t.Fatal(e)
	}
	want, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	l.run(t, 0, "init", "--repository-version", "2")
	profile := sourceprofile.Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: source, Consistency: "live-files", ExplicitLive: true, Paths: []string{"payload", "outside-link"}}
	binding := agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
	bundle := filepath.Join(l.root, "source-profile")
	protected := []string{l.repo, filepath.Join(l.root, "tmp"), l.bin}
	if e := sourceprofile.Initialize(bundle, profile, binding, protected); e != nil {
		t.Fatal(e)
	}
	profileHandle, e := sourceprofile.Open(bundle, binding, protected)
	if e != nil {
		t.Fatal(e)
	}
	defer profileHandle.Close()
	rootFD, e := profileHandle.DuplicateRootForExec()
	if e != nil {
		t.Fatal(e)
	}
	defer rootFD.Close()
	binary, e := nativeexec.OpenBinary(l.bin, resticDigest)
	if e != nil {
		t.Fatal(e)
	}
	defer binary.Close()
	held := []*os.File{rootFD}
	for _, path := range []string{l.repo, filepath.Join(l.root, "tmp")} {
		f, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		held = append(held, f)
	}
	if e := os.Rename(source, filepath.Join(l.root, "held-source")); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(source, 0o700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(source, "replacement.txt"), []byte("unapproved-replacement"), 0o600); e != nil {
		t.Fatal(e)
	}
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	run := func(paths ...string) (*invocation, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		c, e := l.command(ctx, "version")
		if e != nil {
			t.Fatal(e)
		}
		defer c.reader.Close()
		c.cmd.Path = self
		c.cmd.Args = []string{self, "-test.run=^TestNativeSourceGuardExecHelper$", "--", "--repo", l.repo, "--password-file", "/proc/self/fd/4", "--json", "--no-cache", "backup", "--host", "native-lab", "--tag", "qualification", "--"}
		c.cmd.Args = append(c.cmd.Args, paths...)
		c.cmd.ExtraFiles = append([]*os.File{binary, c.reader}, held...)
		c.cmd.Env = append(c.cmd.Env, "URBACKUPOS_NATIVE_SOURCE_EXEC=1", "TZ=UTC")
		err := c.cmd.Run()
		code := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal("source launcher failed before native exit")
			}
			code = exit.ExitCode()
		}
		if !nativeexec.GroupQuiet(c.cmd.Process.Pid) {
			t.Fatal("source launcher process group still live")
		}
		return c, code
	}
	safe, code := run("/proc/self/fd/5/payload", "/proc/self/fd/5/outside-link")
	if code != 0 {
		t.Fatalf("confined native backup failed with exit %d (output withheld)", code)
	}
	summary, e := parseSummary(safe.out.Bytes())
	if e != nil || summary.TotalFiles != 1 {
		t.Fatal("confined native file summary rejected", e)
	}
	for _, path := range []string{filepath.Join(outside, "foreign.txt"), "/proc/self/fd/5/outside-link/foreign.txt", filepath.Join(source, "replacement.txt")} {
		attack, code := run(path)
		if code != 3 {
			t.Fatalf("foreign native source read: exit %d want partial-source rejection 3 (output withheld)", code)
		}
		if _, e := parseSummary(attack.out.Bytes()); e == nil {
			t.Fatal("foreign native source produced a complete file backup")
		}
	}
	l.run(t, 0, "check", "--read-data")
	target := filepath.Join(l.root, "confined-restore")
	l.run(t, 0, "restore", summary.SnapshotID+":/proc/self/fd/5", "--target", target, "--verify", "--overwrite", "never")
	got, e := manifest(target)
	if e != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("confined native restore differs", e)
	}
	var system unix.Utsname
	if unix.Uname(&system) != nil {
		t.Fatal("native host kernel identity unavailable")
	}
	host, e := os.Hostname()
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("host=%s kernel=%s Landlock ABI %d: pinned native exec, held-root replacement, backup/restore, direct/intermediate-link/replacement denial exit3, healthy repository", host, unix.ByteSliceToString(system.Release[:]), abi)
}

func TestNativeSourceGuardExecHelper(t *testing.T) {
	if os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC") != "1" {
		return
	}
	files := sourceguard.Files{Binary: os.NewFile(3, "binary"), Source: os.NewFile(5, "source"), Repository: os.NewFile(6, "repository"), Runtime: os.NewFile(7, "runtime")}
	var args []string
	for i, arg := range os.Args {
		if arg == "--" {
			args = append([]string{"restic"}, os.Args[i+1:]...)
			break
		}
	}
	environment := os.Environ()
	if len(args) < 2 || sourceguard.SealForExec(files) != nil {
		os.Exit(126)
	}
	// syscall.Exec stays on the locked, restricted thread and replaces all Go
	// runtime threads. Never use os/exec after thread-local Landlock enforcement.
	err := unix.Exec("/proc/self/fd/3", args, environment)
	runtime.KeepAlive(files)
	if err != nil {
		os.Exit(127)
	}
}
