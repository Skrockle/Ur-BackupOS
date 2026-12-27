//go:build linux && amd64

package nativelab

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"ur-backupos/internal/nativeexec"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/strictjson"
)

const resticDigest = native.LinuxAMD64Digest
const maxOutput = 4 << 20

type cappedOutput struct{ bytes.Buffer }

func (b *cappedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxOutput {
		return 0, errors.New("native output limit")
	}
	return b.Buffer.Write(p)
}

type nativeLab struct {
	bin, root, repo string
	password        []byte
}
type invocation struct {
	cmd         *exec.Cmd
	out, stderr *cappedOutput
	reader      *os.File
}

func (l nativeLab) command(ctx context.Context, args ...string) (*invocation, error) {
	r, w, e := os.Pipe()
	if e != nil {
		return nil, e
	}
	if _, e = w.Write(l.password); e != nil {
		r.Close()
		w.Close()
		return nil, e
	}
	w.Close()
	options := []string{"--repo", l.repo, "--password-file", "/proc/self/fd/3", "--json", "--no-cache"}
	options = append(options, args...)
	cmd := exec.CommandContext(ctx, l.bin, options...)
	cmd.Dir = l.root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + l.root, "TMPDIR=" + filepath.Join(l.root, "tmp"), "GOMAXPROCS=2"}
	cmd.ExtraFiles = []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		e := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if e == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return e
	}
	cmd.WaitDelay = 3 * time.Second
	out, stderr := &cappedOutput{}, &cappedOutput{}
	cmd.Stdout = out
	cmd.Stderr = stderr
	return &invocation{cmd, out, stderr, r}, nil
}
func (l nativeLab) run(t *testing.T, expected int, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, e := l.command(ctx, args...)
	if e != nil {
		t.Fatal("native command preparation failed")
	}
	defer c.reader.Close()
	e = c.cmd.Run()
	code := 0
	if e != nil {
		var exit *exec.ExitError
		if errors.As(e, &exit) {
			code = exit.ExitCode()
		} else {
			code = -1
		}
	}
	if code != expected {
		t.Fatalf("native %s: expected exit %d, got %d (output withheld)", args[0], expected, code)
	}
	marker := bytes.TrimSpace(l.password)
	if bytes.Contains(c.out.Bytes(), marker) || bytes.Contains(c.stderr.Bytes(), marker) {
		t.Fatal("secret in native output")
	}
	return append([]byte(nil), c.out.Bytes()...)
}
func newLab(t *testing.T) nativeLab {
	t.Helper()
	bin := os.Getenv("URBACKUPOS_NATIVE_RESTIC_BIN")
	parent := os.Getenv("URBACKUPOS_NATIVE_LAB_PARENT")
	if bin == "" && parent == "" {
		t.Skip("explicit native lab opt-in required")
	}
	if !filepath.IsAbs(bin) || !filepath.IsAbs(parent) {
		t.Fatal("absolute engine and lab parent required")
	}
	canonical, e := filepath.EvalSymlinks(bin)
	if e != nil || canonical != bin {
		t.Fatal("engine must be a regular canonical path")
	}
	f, e := os.Open(bin)
	if e != nil {
		t.Fatal("native engine unavailable")
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, 128<<20+1))
	f.Close()
	if e != nil || n > 128<<20 || hex.EncodeToString(h.Sum(nil)) != resticDigest {
		t.Fatal("native binary digest rejected")
	}
	info, e := os.Lstat(parent)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatal("lab parent must be an existing private directory")
	}
	canonical, e = filepath.EvalSymlinks(parent)
	if e != nil || canonical != parent {
		t.Fatal("lab parent symlinks rejected")
	}
	root, e := os.MkdirTemp(parent, "restic-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := os.RemoveAll(root); e != nil {
			t.Error("owned fixture cleanup failed")
		}
	})
	for _, dir := range []string{"source", "tmp"} {
		if e = os.Mkdir(filepath.Join(root, dir), 0o700); e != nil {
			t.Fatal(e)
		}
	}
	seed := make([]byte, 32)
	if _, e = rand.Read(seed); e != nil {
		t.Fatal(e)
	}
	password := make([]byte, 65)
	hex.Encode(password, seed)
	clear(seed)
	password[64] = '\n'
	t.Cleanup(func() { clear(password) })
	return nativeLab{bin: bin, root: root, repo: filepath.Join(root, "repository"), password: password}
}

type backupSummary struct {
	MessageType     string  `json:"message_type"`
	SnapshotID      string  `json:"snapshot_id"`
	FilesNew        uint64  `json:"files_new"`
	FilesChanged    uint64  `json:"files_changed"`
	FilesUnmodified uint64  `json:"files_unmodified"`
	DataBlobs       uint64  `json:"data_blobs"`
	TreeBlobs       uint64  `json:"tree_blobs"`
	DataAdded       uint64  `json:"data_added"`
	DataPacked      uint64  `json:"data_added_packed"`
	TotalFiles      uint64  `json:"total_files_processed"`
	TotalBytes      uint64  `json:"total_bytes_processed"`
	Duration        float64 `json:"total_duration"`
}

func parseSummary(data []byte) (backupSummary, error) {
	var result backupSummary
	count := 0
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if strictjson.ValidateFields(line) != nil {
			return result, errors.New("invalid native JSON")
		}
		var envelope map[string]json.RawMessage
		if e := json.Unmarshal(line, &envelope); e != nil {
			return result, e
		}
		var kind string
		if e := json.Unmarshal(envelope["message_type"], &kind); e != nil {
			return result, e
		}
		if kind == "summary" {
			count++
			if e := json.Unmarshal(line, &result); e != nil {
				return result, e
			}
		}
	}
	if scanner.Err() != nil || count != 1 || result.MessageType != "summary" || !nativeID(result.SnapshotID) || result.TotalFiles == 0 || result.TotalBytes == 0 {
		return backupSummary{}, errors.New("complete native summary missing")
	}
	return result, nil
}
func nativeID(s string) bool {
	if len(s) != 64 {
		return false
	}
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && strings.ToLower(s) == s
}

type snapshot struct {
	ID, Tree, Hostname string
	Paths, Tags        []string
}

func (l nativeLab) snapshots(t *testing.T) []snapshot {
	t.Helper()
	b := l.run(t, 0, "snapshots")
	if strictjson.ValidateFields(b) != nil {
		t.Fatal("invalid snapshot inventory")
	}
	var out []snapshot
	if e := json.Unmarshal(b, &out); e != nil || len(out) > 16 {
		t.Fatal("native inventory rejected")
	}
	for _, s := range out {
		if !nativeID(s.ID) || !nativeID(s.Tree) || s.Hostname != "native-lab" {
			t.Fatal("invalid native snapshot identity")
		}
	}
	return out
}
func (l nativeLab) backup(t *testing.T) backupSummary {
	t.Helper()
	b := l.run(t, 0, "backup", "--host", "native-lab", "--tag", "qualification", "--", filepath.Join(l.root, "source"))
	summary, e := parseSummary(b)
	if e != nil {
		t.Fatal(e)
	}
	found := 0
	for _, s := range l.snapshots(t) {
		if s.ID == summary.SnapshotID && reflect.DeepEqual(s.Paths, []string{filepath.Join(l.root, "source")}) && reflect.DeepEqual(s.Tags, []string{"qualification"}) {
			found++
		}
	}
	if found != 1 {
		t.Fatal("no independently confirmed snapshot")
	}
	return summary
}

type fileProof struct {
	Mode              uint32
	Size              int64
	Modified          int64
	Hash, Link, Xattr string
}

func manifest(root string) (map[string]fileProof, error) {
	out := map[string]fileProof{}
	e := filepath.WalkDir(root, func(path string, entry os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		if rel == "." {
			return nil
		}
		info, e := os.Lstat(path)
		if e != nil {
			return e
		}
		p := fileProof{Mode: uint32(info.Mode()), Modified: info.ModTime().UnixNano()}
		switch {
		case info.Mode().IsRegular():
			f, e := os.Open(path)
			if e != nil {
				return e
			}
			h := sha256.New()
			n, e := io.Copy(h, f)
			f.Close()
			if e != nil {
				return e
			}
			p.Hash = hex.EncodeToString(h.Sum(nil))
			p.Size = n
			b := make([]byte, 512)
			nattr, e := unix.Getxattr(path, "user.urbackupos-lab", b)
			if e == nil {
				p.Xattr = string(b[:nattr])
			} else if e != unix.ENODATA {
				return e
			}
		case info.Mode()&os.ModeSymlink != 0:
			p.Link, e = os.Readlink(path)
			if e != nil {
				return e
			}
			p.Modified = 0
		case info.IsDir():
			p.Modified = 0
		default:
			return errors.New("unexpected dataset file type")
		}
		out[rel] = p
		return nil
	})
	return out, e
}
func generateDataset(t *testing.T, root string) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.Mkdir(filepath.Join(root, "small"), 0o750))
	for i := 0; i < 256; i++ {
		must(os.WriteFile(filepath.Join(root, "small", fmt.Sprintf("file-%03d.txt", i)), bytes.Repeat([]byte("synthetic-backup-content\n"), 64), 0o640))
	}
	must(os.WriteFile(filepath.Join(root, "compressible.bin"), bytes.Repeat([]byte("urbackupos-native-fixture-"), 1<<20), 0o600))
	random := make([]byte, 8<<20)
	_, e := rand.Read(random)
	must(e)
	must(os.WriteFile(filepath.Join(root, "random.bin"), random, 0o640))
	clear(random)
	mutable := make([]byte, 4<<20)
	_, e = rand.Read(mutable)
	must(e)
	must(os.WriteFile(filepath.Join(root, "mutable.bin"), mutable, 0o600))
	clear(mutable)
	must(os.WriteFile(filepath.Join(root, "-Übersicht 空.txt"), []byte("synthetic unicode content\n"), 0o640))
	must(os.WriteFile(filepath.Join(root, "empty"), nil, 0o600))
	must(os.Link(filepath.Join(root, "small", "file-000.txt"), filepath.Join(root, "hardlink.txt")))
	must(os.Symlink("small/file-001.txt", filepath.Join(root, "symlink.txt")))
	must(unix.Setxattr(filepath.Join(root, "mutable.bin"), "user.urbackupos-lab", []byte("synthetic-xattr"), 0))
	stamp := time.Date(2026, 1, 1, 2, 3, 4, 0, time.UTC)
	must(filepath.WalkDir(root, func(path string, entry os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		return os.Chtimes(path, stamp, stamp)
	}))
}
func treeBytes(t *testing.T, root string) int64 {
	t.Helper()
	var n int64
	e := filepath.WalkDir(root, func(path string, entry os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if entry.Type().IsRegular() {
			info, e := entry.Info()
			if e != nil {
				return e
			}
			n += info.Size()
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return n
}

type phaseResult struct {
	Name             string
	Summary          backupSummary
	RepositoryGrowth int64
}
type nativeReport struct {
	Host, Kernel, Engine, EngineSHA256 string
	At                                 time.Time
	FileEntries                        int
	LogicalBytes                       int64
	Phases                             []phaseResult
	Checks                             []string
	Limits                             []string
}

func TestNativeResticBackupRestore(t *testing.T) {
	l := newLab(t)
	kernel, e := os.ReadFile("/proc/sys/kernel/osrelease")
	if e != nil {
		t.Fatal(e)
	}
	host, e := os.Hostname()
	if e != nil {
		t.Fatal(e)
	}
	report := nativeReport{Host: host, Kernel: strings.TrimSpace(string(kernel)), At: time.Now().UTC(), Engine: "restic " + native.Version + " ubos.1 linux/amd64 (pinned dependency profile)", EngineSHA256: resticDigest, Limits: []string{"local repository only; no rest-server/TLS/append-only qualification", "no source-read or network-byte measurement", "no LUKS, full-media or physical crash qualification", "no production adapter/agent or backup readiness"}}
	source := filepath.Join(l.root, "source")
	generateDataset(t, source)
	initial, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	report.FileEntries = len(initial)
	for _, p := range initial {
		report.LogicalBytes += p.Size
	}
	l.run(t, 0, "init", "--repository-version", "2")
	last := treeBytes(t, l.repo)
	for _, name := range []string{"initial", "unchanged", "partial-change"} {
		if name == "partial-change" {
			file, e := os.OpenFile(filepath.Join(source, "mutable.bin"), os.O_WRONLY, 0)
			if e != nil {
				t.Fatal(e)
			}
			data := make([]byte, 512<<10)
			if _, e = rand.Read(data); e != nil {
				t.Fatal(e)
			}
			_, e = file.WriteAt(data, 1<<20)
			clear(data)
			if e != nil {
				t.Fatal(e)
			}
			if e = file.Sync(); e != nil {
				t.Fatal(e)
			}
			file.Close()
		}
		summary := l.backup(t)
		size := treeBytes(t, l.repo)
		report.Phases = append(report.Phases, phaseResult{name, summary, size - last})
		last = size
	}
	if !unchangedFileData(report.Phases[0].Summary, report.Phases[1].Summary) {
		t.Fatalf("unchanged source file-data invariant failed: %+v", report.Phases[1].Summary)
	}
	if report.Phases[2].Summary.FilesChanged != 1 || report.Phases[2].Summary.DataAdded >= report.Phases[0].Summary.DataAdded {
		t.Fatal("partial change not incremental")
	}
	modified, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	// Original path no longer exists while the two separate restore points are read.
	hidden := filepath.Join(l.root, "source-unavailable")
	if e = os.Rename(source, hidden); e != nil {
		t.Fatal(e)
	}
	for i, want := range []map[string]fileProof{initial, modified} {
		phase := 0
		if i == 1 {
			phase = 2
		}
		target := filepath.Join(l.root, fmt.Sprintf("restore-%d", i))
		if e = os.Mkdir(target, 0o700); e != nil {
			t.Fatal(e)
		}
		started := time.Now()
		l.run(t, 0, "restore", report.Phases[phase].Summary.SnapshotID+":"+source, "--target", target, "--verify", "--overwrite", "never")
		got, e := manifest(target)
		if e != nil || !reflect.DeepEqual(want, got) {
			t.Fatal("restored content/metadata differs", e)
		}
		a, e := os.Stat(filepath.Join(target, "hardlink.txt"))
		if e != nil {
			t.Fatal(e)
		}
		b, e := os.Stat(filepath.Join(target, "small", "file-000.txt"))
		if e != nil || !os.SameFile(a, b) {
			t.Fatal("hardlink identity lost")
		}
		t.Logf("restore phase %d: %d entries, %.3fs; content/mode/mtime/xattr/link match", phase, len(got), time.Since(started).Seconds())
	}
	if e = os.Rename(hidden, source); e != nil {
		t.Fatal(e)
	}
	report.Checks = append(report.Checks, "initial and changed snapshots independently inventoried and restored without original source; SHA256/size/type/mode/mtime/xattr/hardlink/symlink match")
	wrong := l
	wrong.password = bytes.Repeat([]byte("a"), 65)
	wrong.password[64] = '\n'
	defer clear(wrong.password)
	wrong.run(t, 12, "restore", report.Phases[0].Summary.SnapshotID, "--target", filepath.Join(l.root, "wrong-key-restore"))
	if info, e := os.Stat(filepath.Join(l.root, "wrong-key-restore")); e == nil && info.IsDir() {
		entries, _ := os.ReadDir(filepath.Join(l.root, "wrong-key-restore"))
		if len(entries) > 0 {
			t.Fatal("wrong key wrote restore data")
		}
	}
	report.Checks = append(report.Checks, "wrong key exit 12; no restored data")
	missing := l
	missing.repo = filepath.Join(l.root, "missing-repository")
	missing.run(t, 10, "snapshots")
	// Native partial backups may have a snapshot, but exit 3 is never healthy.
	denied := filepath.Join(source, "unreadable.txt")
	if e = os.WriteFile(denied, []byte("synthetic unreadable fixture"), 0o000); e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(denied, 0o600)
	l.run(t, 3, "backup", "--host", "native-lab", "--tag", "qualification", "--", source)
	if e = os.Chmod(denied, 0o600); e != nil {
		t.Fatal(e)
	}
	report.Checks = append(report.Checks, "unreadable source exit 3 rejected as partial; missing repository exit 10")
	l.checkLockAbort(t)
	report.Checks = append(report.Checks, "native exclusive check rejects live append lock with exit 11; streaming backup process group killed and waited; no new snapshot; normal stale-only unlock after own process quiescence")
	l.run(t, 0, "check", "--read-data")
	report.Checks = append(report.Checks, "native full repository read/check passed")
	l.checkCorruption(t)
	report.Checks = append(report.Checks, "damaged pack in separate repository copy detected; healthy original full check still passed")
	if path := os.Getenv("URBACKUPOS_NATIVE_REPORT"); path != "" {
		if !filepath.IsAbs(path) {
			t.Fatal("absolute report path required")
		}
		b, e := json.MarshalIndent(report, "", "  ")
		if e != nil {
			t.Fatal(e)
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if e != nil {
			t.Fatal("new report required")
		}
		_, e = f.Write(append(b, '\n'))
		if e != nil {
			t.Fatal(e)
		}
		if e = f.Sync(); e != nil {
			t.Fatal(e)
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range report.Phases {
		t.Logf("%s: files=%d logical=%d added=%d packed=%d repo_growth=%d duration=%.3fs", p.Name, p.Summary.TotalFiles, p.Summary.TotalBytes, p.Summary.DataAdded, p.Summary.DataPacked, p.RepositoryGrowth, p.Summary.Duration)
	}
	t.Logf("host=%s; native qualification passed; no product readiness", host)
}
func (l nativeLab) checkLockAbort(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	l.checkLockAbortWith(t, ctx, cancel, cancel)
}

// checkLockAbortWith allows an actual agent watchdog to supply the cancellation
// context. stop triggers the isolated fault; cancel is cleanup only.
func (l nativeLab) checkLockAbortWith(t *testing.T, ctx context.Context, cancel context.CancelFunc, stop func()) {
	t.Helper()
	before := len(l.snapshots(t))
	defer cancel()
	c, e := l.command(ctx, "backup", "--host", "native-lab", "--tag", "qualification", "--stdin", "--stdin-filename", "blocked-stream")
	if e != nil {
		t.Fatal(e)
	}
	defer c.reader.Close()
	input, writer, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer input.Close()
	defer writer.Close()
	c.cmd.Stdin = input
	if e = c.cmd.Start(); e != nil {
		t.Fatal("streaming backup start")
	}
	done := make(chan error, 1)
	go func() { done <- c.cmd.Wait() }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("native process did not quiesce")
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		locks, e := os.ReadDir(filepath.Join(l.repo, "locks"))
		if e == nil && len(locks) > 0 {
			break
		}
		select {
		case <-done:
			t.Fatal("streaming backup ended before native lock")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("native lock timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	l.run(t, 11, "check", "--read-data")
	stop()
	select {
	case e = <-done:
		if e == nil {
			t.Fatal("cancelled native backup succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("native child still running")
	}
	// Signal the cleanup defer that Wait already completed.
	done <- e
	if !nativeexec.GroupQuiet(c.cmd.Process.Pid) {
		t.Fatal("native process group remains live after Wait")
	}
	l.run(t, 0, "unlock")
	if len(l.snapshots(t)) != before {
		t.Fatal("cancelled stream committed a snapshot")
	}
}
func (l nativeLab) checkCorruption(t *testing.T) {
	t.Helper()
	damaged := filepath.Join(l.root, "damaged-copy")
	if e := os.CopyFS(damaged, os.DirFS(l.repo)); e != nil {
		t.Fatal(e)
	}
	packs, e := filepath.Glob(filepath.Join(damaged, "data", "*", "*"))
	if e != nil || len(packs) == 0 {
		t.Fatal("no native packs")
	}
	f, e := os.OpenFile(packs[0], os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	b := []byte{0}
	if _, e = f.ReadAt(b, 0); e != nil {
		t.Fatal(e)
	}
	b[0] ^= 0xff
	if _, e = f.WriteAt(b, 0); e != nil {
		t.Fatal(e)
	}
	if e = f.Sync(); e != nil {
		t.Fatal(e)
	}
	f.Close()
	other := l
	other.repo = damaged
	other.run(t, 1, "check", "--read-data")
	l.run(t, 0, "check", "--read-data")
}
func TestNativeSummaryRejectsAmbiguousOrUncommittedOutput(t *testing.T) {
	for _, raw := range []string{`{"message_type":"summary","snapshot_id":"abcd"}`, `{"message_type":"summary","message_type":"status"}`, `{"message_type":"error"}`, `{`, strings.Repeat("x", 1<<20+1)} {
		if _, e := parseSummary([]byte(raw)); e == nil {
			t.Fatal("untrusted summary accepted")
		}
	}
}

func unchangedFileData(initial, repeat backupSummary) bool {
	return repeat.DataBlobs == 0 && repeat.FilesNew == 0 && repeat.FilesChanged == 0 && repeat.FilesUnmodified == repeat.TotalFiles && repeat.TotalFiles == initial.TotalFiles && repeat.TotalBytes == initial.TotalBytes
}

func TestNativeUnchangedDataDespiteAncestorMetadataChange(t *testing.T) {
	l := newLab(t)
	source := filepath.Join(l.root, "source")
	if e := os.WriteFile(filepath.Join(source, "file.txt"), bytes.Repeat([]byte("synthetic-file-content"), 4096), 0o600); e != nil {
		t.Fatal(e)
	}
	want, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	l.run(t, 0, "init", "--repository-version", "2")
	initial := l.backup(t)
	info, e := os.Stat(l.root)
	if e != nil {
		t.Fatal(e)
	}
	changed := info.ModTime().Add(2 * time.Second)
	if e = os.Chtimes(l.root, changed, changed); e != nil {
		t.Fatal(e)
	}
	repeat := l.backup(t)
	got, e := manifest(source)
	if e != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("source changed during metadata-only regression", e)
	}
	if repeat.TreeBlobs == 0 || repeat.DataAdded == 0 {
		t.Fatal("fixture did not change archived ancestor metadata")
	}
	if !unchangedFileData(initial, repeat) {
		t.Fatalf("metadata-only delta misclassified as file-data upload: %+v", repeat)
	}
}

func TestUnchangedFileDataRequiresNativeDataAndFileCounters(t *testing.T) {
	initial := backupSummary{TotalFiles: 2, TotalBytes: 700}
	repeat := backupSummary{TotalFiles: 2, TotalBytes: 700, FilesUnmodified: 2, TreeBlobs: 3, DataAdded: 420}
	if !unchangedFileData(initial, repeat) {
		t.Fatal("metadata-only change rejected")
	}
	for _, change := range []func(*backupSummary){
		func(s *backupSummary) { s.DataBlobs = 1 }, func(s *backupSummary) { s.FilesNew = 1 }, func(s *backupSummary) { s.FilesChanged = 1 },
		func(s *backupSummary) { s.FilesUnmodified = 1 }, func(s *backupSummary) { s.TotalFiles = 1 }, func(s *backupSummary) { s.TotalBytes = 701 },
	} {
		invalid := repeat
		change(&invalid)
		if unchangedFileData(initial, invalid) {
			t.Fatal("file-data/counter regression hidden by metadata allowance")
		}
	}
}
