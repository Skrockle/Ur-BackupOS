//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/sourceexec"
)

func fileDigest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func TestNativeOwnedRestoreLauncherRestoresWithoutOriginal(t *testing.T) {
	f := newSourceLauncher(t)
	generateDataset(t, f.plan.Profile.Root)
	want, err := manifest(f.plan.Profile.Root)
	if err != nil {
		t.Fatal(err)
	}
	point, err := parseSummary(f.l.run(t, 0, "backup", "--", f.plan.Profile.Root))
	if err != nil {
		t.Fatal(err)
	}
	before, err := manifest(f.l.repo)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.l.root, "owned-restore-target")
	if os.Mkdir(target, 0700) != nil {
		t.Fatal("mkdir")
	}
	targetFD, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer targetFD.Close()
	targetInfo, err := targetFD.Stat()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := privatefs.DirectoryIdentity(targetInfo)
	if err != nil {
		t.Fatal(err)
	}
	plan := sourceexec.RestorePlan{Format: 1, Instance: strings.Repeat("a", 32), Offer: agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "restore-job", ExecutionID: strings.Repeat("b", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "restore", LeaseUntil: time.Now().UTC().Add(time.Minute)}, DestinationID: "target", DestinationDigest: strings.Repeat("c", 64), TargetIdentity: identity, IntentDigest: strings.Repeat("d", 64), NativeConfigSHA256: fileDigest(t, filepath.Join(f.l.repo, "config")), SnapshotID: point.SnapshotID, SnapshotDigest: fileDigest(t, filepath.Join(f.l.repo, "snapshots", point.SnapshotID)), SourceRoot: f.plan.Profile.Root, Paths: []string{"."}, MaximumMillis: 60000}
	if err := os.Rename(f.plan.Profile.Root, filepath.Join(f.l.root, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	c, control, done := f.command(t, func(cmd *exec.Cmd) {
		cmd.Args[1] = "restore-owned"
		cmd.ExtraFiles[3] = targetFD
		cmd.ExtraFiles = append(cmd.ExtraFiles, w)
	})
	w.Close()
	feedCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	feedDone := make(chan error, 1)
	go func() {
		feedDone <- sourceexec.FeedRestore(feedCtx, control, plan, func() (agentwire.Offer, error) { return plan.Offer, nil })
	}()
	// f.command's cleanup owns the original done channel. Preserve its terminal
	// value after observing it here, just as the other launcher tests do.
	var result error
	select {
	case result = <-done:
		done <- result
	case <-time.After(30 * time.Second):
		t.Fatal("restore launcher Wait timeout")
	}
	cancel()
	<-feedDone
	marker := bytes.TrimSpace(f.l.password)
	if bytes.Contains(c.out.Bytes(), marker) || bytes.Contains(c.stderr.Bytes(), marker) {
		t.Fatal("secret in launcher output")
	}
	if result != nil {
		for _, stage := range []string{"restore-worker-parent", "restore-worker-frame", "restore-worker-plan", "restore-worker-view", "restore-worker-boundary", "restore-worker-start-window", "restore-supervisor-plan", "restore-attributes"} {
			if strings.Contains(string(c.stderr.Bytes()), "source-launcher: "+stage+"\n") {
				t.Log("fixed startup diagnostic:", stage)
			}
		}
		t.Fatal("actual owned restore launcher failed", result)
	}
	receiptData, err := io.ReadAll(io.LimitReader(r, sourceexec.MaxReceiptBytes+1))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := sourceexec.DecodeReceipt(receiptData, plan.Offer.ExecutionID, 0)
	if err != nil || !receipt.Started || !receipt.Quiescent {
		t.Fatal("restore process receipt missing", err)
	}
	got, err := manifest(target)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("native restore content/metadata mismatch", err)
	}
	linked, err := os.Stat(filepath.Join(target, "hardlink.txt"))
	if err != nil {
		t.Fatal(err)
	}
	originalLink, err := os.Stat(filepath.Join(target, "small", "file-000.txt"))
	if err != nil || !os.SameFile(linked, originalLink) {
		t.Fatal("native restore lost hardlink identity", err)
	}
	after, err := manifest(f.l.repo)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("restore changed repository", err)
	}
	f.l.run(t, 0, "check", "--read-data")
	t.Logf("actual pinned product supervisor/restore worker/private user-mount-network view/common watchdog/owned receipt restored %d identical manifest entries without original source; repository bytes retained; no controller restore commit inferred", len(got))
}

func restoreFixturePlan(t *testing.T, f launcherFixture, point, target string) (sourceexec.RestorePlan, *os.File) {
	t.Helper()
	fd, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fd.Close() })
	info, err := fd.Stat()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := privatefs.DirectoryIdentity(info)
	if err != nil {
		t.Fatal(err)
	}
	return sourceexec.RestorePlan{Format: 1, Instance: strings.Repeat("a", 32), Offer: agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "restore-job", ExecutionID: strings.Repeat("b", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "restore", LeaseUntil: time.Now().UTC().Add(time.Minute)}, DestinationID: "target", DestinationDigest: strings.Repeat("c", 64), TargetIdentity: identity, IntentDigest: strings.Repeat("d", 64), NativeConfigSHA256: fileDigest(t, filepath.Join(f.l.repo, "config")), SnapshotID: point, SnapshotDigest: fileDigest(t, filepath.Join(f.l.repo, "snapshots", point)), SourceRoot: f.plan.Profile.Root, Paths: []string{"."}, MaximumMillis: 60000}, fd
}
func TestNativeRestoreLauncherRejectsWrongBindingsAndExistingTarget(t *testing.T) {
	for _, mode := range []string{"target-identity", "config-digest", "snapshot-digest", "existing-target", "expired-window", "wrong-password", "receipt-alias", "host-worker"} {
		t.Run(mode, func(t *testing.T) {
			f := newSourceLauncher(t)
			point, err := parseSummary(f.l.run(t, 0, "backup", "--", f.plan.Profile.Root))
			if err != nil {
				t.Fatal(err)
			}
			before, err := manifest(f.l.repo)
			if err != nil {
				t.Fatal(err)
			}
			sourceBefore, err := manifest(f.plan.Profile.Root)
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(f.l.root, "negative-restore-target")
			if os.Mkdir(target, 0700) != nil {
				t.Fatal("mkdir")
			}
			plan, targetFD := restoreFixturePlan(t, f, point.SnapshotID, target)
			expected := 126
			started := false
			switch mode {
			case "target-identity":
				plan.TargetIdentity = strings.Repeat("0", 64)
			case "config-digest":
				plan.NativeConfigSHA256 = strings.Repeat("0", 64)
			case "snapshot-digest":
				plan.SnapshotDigest = strings.Repeat("0", 64)
			case "expired-window":
				plan.Offer.StartBefore = time.Now().Add(-time.Second)
			case "existing-target":
				if os.WriteFile(filepath.Join(target, "retained-marker"), []byte("synthetic-preserve"), 0600) != nil {
					t.Fatal("marker")
				}
				started = true
			case "wrong-password":
				expected = 12
				started = true
			}
			receiptRead, receiptWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer receiptRead.Close()
			defer receiptWrite.Close()
			var wrong *os.File
			if mode == "wrong-password" {
				var writer *os.File
				wrong, writer, err = os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer wrong.Close()
				writer.Write([]byte("synthetic-wrong-password\n"))
				writer.Close()
			}
			c, control, done := f.command(t, func(cmd *exec.Cmd) {
				cmd.Args[1] = "restore-owned"
				if mode == "host-worker" {
					cmd.Args[1] = "--restore-worker"
				}
				cmd.ExtraFiles[3] = targetFD
				cmd.ExtraFiles = append(cmd.ExtraFiles, receiptWrite)
				if wrong != nil {
					cmd.ExtraFiles[2] = wrong
				}
				if mode == "receipt-alias" {
					cmd.Stdout = receiptWrite
				}
			})
			receiptWrite.Close()
			raw, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "host-worker" {
				raw, _ = json.Marshal(map[string]any{"plan": json.RawMessage(raw), "start_tick": 0, "parent_pid": os.Getpid()})
			}
			control.Write(append(raw, '\n'))
			if mode == "host-worker" {
				control.Close()
			}
			launcherWait(t, done, expected)
			control.Close()
			if bytes.Contains(c.out.Bytes(), bytes.TrimSpace(f.l.password)) || bytes.Contains(c.stderr.Bytes(), bytes.TrimSpace(f.l.password)) {
				t.Fatal("secret in negative output")
			}
			data, err := io.ReadAll(io.LimitReader(receiptRead, sourceexec.MaxReceiptBytes+1))
			if err != nil {
				t.Fatal(err)
			}
			receipt, decodeErr := sourceexec.DecodeReceipt(data, plan.Offer.ExecutionID, expected)
			if mode == "receipt-alias" || mode == "host-worker" {
				if decodeErr == nil {
					t.Fatal("stdout alias produced trusted receipt")
				}
			} else if decodeErr != nil || receipt.Started != started || !receipt.Quiescent {
				t.Fatal("negative receipt did not reflect actual stage", mode, decodeErr, receipt)
			}
			entries, err := os.ReadDir(target)
			if err != nil {
				t.Fatal(err)
			}
			want := 0
			if mode == "existing-target" {
				want = 1
				marker, err := os.ReadFile(filepath.Join(target, "retained-marker"))
				if err != nil || string(marker) != "synthetic-preserve" {
					t.Fatal("existing target changed")
				}
			}
			if len(entries) != want {
				t.Fatal("rejected restore wrote target", mode)
			}
			after, err := manifest(f.l.repo)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("rejected restore changed repository", mode, err)
			}
			sourceAfter, err := manifest(f.plan.Profile.Root)
			if err != nil || !reflect.DeepEqual(sourceBefore, sourceAfter) {
				t.Fatal("rejected restore changed original", mode, err)
			}
			f.l.run(t, 0, "check", "--read-data")
		})
	}
}

func TestNativeRestoreLauncherStopsOwnedEngineAndKeepsPartialTarget(t *testing.T) {
	for _, mode := range []string{"eof-after-start-window", "lease"} {
		t.Run(mode, func(t *testing.T) {
			f := newSourceLauncher(t)
			large, err := os.Create(filepath.Join(f.plan.Profile.Root, "large-restore.bin"))
			if err != nil {
				t.Fatal(err)
			}
			if err := large.Truncate(2 << 30); err != nil {
				large.Close()
				t.Fatal(err)
			}
			large.Close()
			point, err := parseSummary(f.l.run(t, 0, "backup", "--", f.plan.Profile.Root))
			if err != nil {
				t.Fatal(err)
			}
			before, err := manifest(f.l.repo)
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(f.l.root, "interrupted-target")
			if os.Mkdir(target, 0700) != nil {
				t.Fatal("mkdir")
			}
			plan, targetFD := restoreFixturePlan(t, f, point.SnapshotID, target)
			if mode == "lease" {
				plan.Offer.LeaseUntil = time.Now().UTC().Add(3 * time.Second)
			} else {
				plan.Offer.StartBefore = time.Now().UTC().Add(2 * time.Second)
			}
			receiptRead, receiptWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer receiptRead.Close()
			defer receiptWrite.Close()
			receiptIdentity, err := receiptWrite.Stat()
			if err != nil {
				t.Fatal(err)
			}
			c, control, done := f.command(t, func(cmd *exec.Cmd) {
				cmd.Args[1] = "restore-owned"
				cmd.ExtraFiles[3] = targetFD
				cmd.ExtraFiles = append(cmd.ExtraFiles, receiptWrite)
			})
			receiptWrite.Close()
			raw, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			control.Write(append(raw, '\n'))
			worker := stopNativeWorker(t, f, c.cmd.Process.Pid)
			heldGuard, err := f.guard.Stat()
			if err != nil {
				t.Fatal(err)
			}
			nativeGuard, err := os.Stat(fmt.Sprintf("/proc/%d/fd/10", worker))
			if err != nil || !os.SameFile(heldGuard, nativeGuard) {
				t.Fatal("restore engine lost cooperative scratch guard", err)
			}
			for _, kind := range []string{"user", "mnt", "net"} {
				parent, err := os.Stat("/proc/self/ns/" + kind)
				if err != nil {
					t.Fatal(err)
				}
				child, err := os.Stat(fmt.Sprintf("/proc/%d/ns/%s", worker, kind))
				if err != nil || os.SameFile(parent, child) {
					t.Fatal("restore namespace not private", kind, err)
				}
			}
			parentPIDNS, err := os.Stat("/proc/self/ns/pid")
			if err != nil {
				t.Fatal(err)
			}
			childPIDNS, err := os.Stat(fmt.Sprintf("/proc/%d/ns/pid", worker))
			if err != nil || !os.SameFile(parentPIDNS, childPIDNS) {
				t.Fatal("restore engine lost actual native lock PID", err)
			}
			descriptors, err := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", worker))
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range descriptors {
				if info, err := os.Stat(path); err == nil && os.SameFile(info, receiptIdentity) {
					t.Fatal("engine inherited private receipt writer")
				}
			}
			if mode == "eof-after-start-window" {
				if delay := time.Until(plan.Offer.StartBefore) + 100*time.Millisecond; delay > 0 {
					time.Sleep(delay)
				}
				select {
				case result := <-done:
					done <- result
					t.Fatal("running restore cancelled at start-window end")
				default:
				}
				control.Close()
			}
			launcherWait(t, done, 125)
			control.Close()
			data, err := io.ReadAll(io.LimitReader(receiptRead, sourceexec.MaxReceiptBytes+1))
			if err != nil {
				t.Fatal(err)
			}
			receipt, err := sourceexec.DecodeReceipt(data, plan.Offer.ExecutionID, 125)
			if err != nil || !receipt.Started || !receipt.Quiescent {
				t.Fatal("interrupted engine did not confirm wait/quiescence", err)
			}
			if _, err := os.Stat(fmt.Sprintf("/proc/%d", worker)); !os.IsNotExist(err) {
				t.Fatal("native engine survived owned stop")
			}
			if _, err := os.Stat(target); err != nil {
				t.Fatal("interrupted target removed", err)
			}
			// Exact actual owned engine/group termination is confirmed above. Only normal
			// stale-only native unlock is allowed, never --remove-all or a force flag.
			f.l.run(t, 0, "unlock")
			after, err := manifest(f.l.repo)
			if err != nil || !reflect.DeepEqual(before, after) {
				for name, proof := range after {
					if old, exists := before[name]; !exists || old != proof {
						if !strings.Contains(name, string(bytes.TrimSpace(f.l.password))) {
							t.Log("changed synthetic repository entry:", name)
						}
					}
				}
				t.Fatal("interrupted restore changed repository", err)
			}
			f.l.run(t, 0, "check", "--read-data")
			if bytes.Contains(c.out.Bytes(), bytes.TrimSpace(f.l.password)) || bytes.Contains(c.stderr.Bytes(), bytes.TrimSpace(f.l.password)) {
				t.Fatal("secret in interrupted output")
			}
			t.Log("actual pidfd-confirmed stopped pinned restore engine: private user/mount/network namespaces, all capabilities removed, receipt writer absent; watchdog confirmed Wait/group quiet, target retained and repository healthy", mode)
		})
	}
}

func TestNativeStopProbeRequiresPublishedLockCipherfile(t *testing.T) {
	dir := t.TempDir()
	name := strings.Repeat("a", 64)
	if err := os.WriteFile(filepath.Join(dir, name+"-tmp-1234"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if publishedNativeLock(entries) {
		t.Fatal("temporary native lock upload mistaken for published lock")
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("synthetic-published"), 0600); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil || !publishedNativeLock(entries) {
		t.Fatal("published native lock not observed", err)
	}
}
