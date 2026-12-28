//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func TestNativeManagedRestoreProcessUsesClaimVaultAndDurableJournal(t *testing.T) {
	for _, mode := range []string{"complete-process", "missing-receipt", "unexpected-root-attribute", "incomplete-root-check", "changed-content", "extra-content", "missing-content", "incomplete-content-check", "lost-content-claim", "completion-current", "completion-timing-corrupt-live", "completion-before-commit", "completion-verification-restart", "completion-changed-content", "completion-incomplete", "completion-lost-claim", "completion-orphan-target", "completion-corrupt-receipt", "completion-changed-restart", "completion-machine-restart", "completion-server-lost", "completion-never-started", "completion-server-never-started"} {
		t.Run(mode, func(t *testing.T) { nativeManagedRestoreProcess(t, mode) })
	}
}
func nativeManagedRestoreProcess(t *testing.T, mode string) {
	lostReceipt := mode == "missing-receipt"
	f := newSourceAdapterFixtureWithTargets(t, false, true)
	ctx := context.Background()
	source := f.config.Bindings[0].SourcePath
	if err := os.WriteFile(filepath.Join(source, "synthetic-secret-as-backup-content.bin"), bytes.TrimSpace(f.lab.password), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(source, 0755); err != nil {
		t.Fatal(err)
	}
	if lostReceipt {
		file, err := os.Create(filepath.Join(source, "large-restore.bin"))
		if err != nil {
			t.Fatal(err)
		}
		err = file.Truncate(2 << 30)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	want, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	rootModified := time.Unix(1700000100, 123456789)
	if err := unix.Setxattr(source, "user.urbackupos-root", []byte("synthetic-root-metadata"), 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(source, time.Unix(1700000100, 456789123), rootModified); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Enqueue(ctx, state.Job{ID: "managed-restore-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	runner := jobs.Runner{Store: f.store, Adapter: f.adapter, Workers: 1, OperationTimeout: time.Minute, LeaseDuration: 2 * time.Second}
	running, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(running) }()
	joined := false
	defer func() {
		cancel()
		if !joined {
			select {
			case <-done:
			case <-time.After(7 * time.Second):
				t.Error("runner did not join")
			}
		}
	}()
	awaitNativeJob(t, f.store, "managed-restore-point", "succeeded")
	cancel()
	select {
	case err := <-done:
		joined = true
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("runner did not stop")
	}
	inventory, err := f.store.Inventory(ctx)
	if err != nil || len(inventory) != 1 {
		t.Fatal("point unavailable", err)
	}
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, filepath.Join(f.lab.root, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	controller, err := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	cfg := f.config
	cfg.Store = controller
	again, err := native.Open(ctx, cfg)
	if err != nil {
		t.Fatal("restore runtime required original source after controller restart", err)
	}
	defer again.Close()
	inventory, err = controller.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Recover(ctx, inventory); err != nil {
		t.Fatal("native point recovery required original source", err)
	}
	f.store, f.adapter, f.config = controller, again, cfg
	binding := f.config.RestoreDestinations[0]
	request := state.RestoreRequest{ID: "managed-restore-job", PolicyID: "lab-daily", PointJobID: inventory[0].ID, PointReference: inventory[0].Reference, DestinationID: binding.ID(), Paths: []string{"."}}
	if err := f.store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, binding); err != nil {
		t.Fatal(err)
	}
	claim, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if lostReceipt {
		nativeManagedRestoreLostReceipt(t, f, claim, binding)
		return
	}
	execution, err := f.adapter.ExecuteRestoreProcess(ctx, claim, binding)
	if execution != nil {
		defer execution.Close()
	}
	if err != nil {
		t.Fatal("actual managed restore process failed", err)
	}
	observation := execution.Process()
	if observation.ExecutionID != claim.ExecutionID || observation.Exit != 0 || !observation.Started || !observation.Quiescent || observation.Error != "" {
		t.Fatal("invalid process observation", observation)
	}
	target, err := execution.Target()
	if err != nil {
		t.Fatal(err)
	}
	got, err := manifest(target.Name())
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("managed restore content/metadata differs", err)
	}
	linked, err := target.Stat("hardlink.txt")
	if err != nil {
		t.Fatal(err)
	}
	other, err := target.Stat("small/file-000.txt")
	if err != nil || !os.SameFile(linked, other) {
		t.Fatal("managed hardlink lost", err)
	}
	if mode == "unexpected-root-attribute" || mode == "incomplete-root-check" {
		nativeRestoreRootNegative(t, f, claim, binding, execution, target, mode)
		return
	}
	rootAuditBefore, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []*native.RestoreExecution{nil, {}} {
		if _, err := f.adapter.VerifyRestoreRootMetadata(ctx, claim, binding, invalid); err == nil {
			t.Fatal("unowned execution supplied root authority")
		}
	}
	wrongClaim := claim
	wrongClaim.ExecutionID = "00000000000000000000000000000000"
	if _, err := f.adapter.VerifyRestoreRootMetadata(ctx, wrongClaim, binding, execution); err == nil {
		t.Fatal("wrong execution supplied root authority")
	}
	rootAuditAfter, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil || len(rootAuditAfter) != len(rootAuditBefore) {
		t.Fatal("rejected root inspection released secret", err)
	}
	rootObservation, err := f.adapter.VerifyRestoreRootMetadata(ctx, claim, binding, execution)
	if err != nil || rootObservation.ExecutionID != claim.ExecutionID || len(rootObservation.MetadataDigest) != 64 {
		t.Fatal("root metadata verification failed", err)
	}
	if mode == "lost-content-claim" {
		nativeRestoreContentLostClaim(t, f, claim, binding, execution)
		return
	}
	if mode == "changed-content" || mode == "extra-content" || mode == "missing-content" || mode == "incomplete-content-check" {
		nativeRestoreContentNegative(t, f, claim, binding, execution, target, mode)
		return
	}
	contentAuditBefore, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []*native.RestoreExecution{nil, {}} {
		if _, err := f.adapter.VerifyRestoreContents(ctx, claim, binding, invalid); err == nil {
			t.Fatal("unowned content authority accepted")
		}
	}
	if _, err := f.adapter.VerifyRestoreContents(ctx, wrongClaim, binding, execution); err == nil {
		t.Fatal("wrong content execution accepted")
	}
	contentAuditAfter, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil || len(contentAuditAfter) != len(contentAuditBefore) {
		t.Fatal("unowned content check released secret", err)
	}
	verification, err := f.adapter.VerifyRestoreContents(ctx, claim, binding, execution)
	if err != nil || verification.ExecutionID != claim.ExecutionID || verification.Entries != len(want) || verification.Files == 0 || verification.Bytes == 0 || len(verification.ContentDigest) != 64 {
		t.Fatal("product content/metadata verification failed", err)
	}
	verificationJournal := filepath.Join(f.config.RuntimeDirectory, "restore-target-"+claim.ExecutionID, "verification")
	if _, err := privatefs.ReadBundle(verificationJournal, "restic-restore-verification-v1", []string{"result.json"}); err != nil {
		t.Fatal("content verification proof missing", err)
	}
	contentAuditBefore, err = f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.adapter.VerifyRestoreContents(ctx, claim, binding, execution); err == nil {
		t.Fatal("completed content check repeated")
	}
	contentAuditAfter, err = f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil || len(contentAuditBefore) != len(contentAuditAfter) {
		t.Fatal("repeat content check released secret", err)
	}
	rootFile, err := target.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	var rootStat unix.Stat_t
	if err := unix.Fstat(int(rootFile.Fd()), &rootStat); err != nil {
		t.Fatal(err)
	}
	value := make([]byte, 128)
	size, xattrErr := unix.Fgetxattr(int(rootFile.Fd()), "user.urbackupos-root", value)
	rootFile.Close()
	if rootStat.Mode&07777 != 0755 || rootStat.Mtim.Sec != rootModified.Unix() || rootStat.Mtim.Nsec != int64(rootModified.Nanosecond()) || xattrErr != nil || string(value[:size]) != "synthetic-root-metadata" {
		t.Fatal("root metadata was not restored from point", xattrErr)
	}
	// Independent native CLI readback of the saved node also checks atime and
	// numeric owners; the original source has already been moved away.
	var savedRoot struct {
		Nodes []struct {
			Name       string    `json:"name"`
			Mode       uint32    `json:"mode"`
			UID        uint32    `json:"uid"`
			GID        uint32    `json:"gid"`
			AccessTime time.Time `json:"atime"`
			ModTime    time.Time `json:"mtime"`
		}
	}
	if err := json.Unmarshal(f.lab.run(t, 0, "cat", "tree", inventory[0].Reference+":"+filepath.Dir(source)), &savedRoot); err != nil {
		t.Fatal("independent native root metadata unreadable")
	}
	found := false
	for _, node := range savedRoot.Nodes {
		if node.Name == filepath.Base(source) {
			found = true
			if node.UID != rootStat.Uid || node.GID != rootStat.Gid || uint32(os.FileMode(node.Mode).Perm()) != rootStat.Mode&0777 || node.AccessTime.Unix() != rootStat.Atim.Sec || int64(node.AccessTime.Nanosecond()) != rootStat.Atim.Nsec || node.ModTime.Unix() != rootStat.Mtim.Sec || int64(node.ModTime.Nanosecond()) != rootStat.Mtim.Nsec {
				t.Fatal("root metadata differs from independent saved-node readback")
			}
		}
	}
	if !found {
		t.Fatal("independent saved root node missing")
	}
	rootJournal := filepath.Join(f.config.RuntimeDirectory, "restore-target-"+claim.ExecutionID, "root-metadata")
	if _, err := privatefs.ReadBundle(rootJournal, "restic-restore-root-metadata-v1", []string{"root.json"}); err != nil {
		t.Fatal("root proof missing", err)
	}
	rootAuditBefore, err = f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.adapter.VerifyRestoreRootMetadata(ctx, claim, binding, execution); err == nil {
		t.Fatal("root metadata stage repeated")
	}
	rootAuditAfter, err = f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil || len(rootAuditAfter) != len(rootAuditBefore) {
		t.Fatal("repeat root check released secret", err)
	}
	current, err := f.store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.State != "running" || current.Reference != "" {
		t.Fatal("process forged restore job commit", err)
	}
	journal := filepath.Join(f.config.RuntimeDirectory, "restore-target-"+claim.ExecutionID)
	start, err := privatefs.ReadBundle(filepath.Join(journal, "start"), "restic-restore-start-v1", []string{"start.json"})
	if err != nil || len(start["start.json"]) == 0 {
		t.Fatal("durable start missing", err)
	}
	process, err := privatefs.ReadBundle(filepath.Join(journal, "process"), "restic-restore-process-v1", []string{"process.json"})
	if err != nil {
		t.Fatal("durable process result missing", err)
	}
	var facts struct {
		Exit      int    `json:"exit"`
		Quiescent bool   `json:"quiescent"`
		Error     string `json:"error"`
	}
	if json.Unmarshal(process["process.json"], &facts) != nil || facts.Exit != 0 || !facts.Quiescent || facts.Error != "" {
		t.Fatal("invalid durable facts")
	}
	before, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := f.adapter.ExecuteRestoreProcess(ctx, claim, binding); err == nil {
		duplicate.Close()
		t.Fatal("started target reexecuted")
	}
	after, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil || len(after) != len(before) {
		t.Fatal("repeat released another secret", err)
	}
	rootInfo, err := target.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(mode, "completion-") {
		nativeRestoreCompletion(t, f, claim, binding, execution, mode)
		return
	}
	t.Logf("actual common Runner backup -> controller/adapter closed -> original source absent -> source-independent runtime reopened and native inventory recovered -> current restore claim/Vault/point/exclusive box -> pinned namespace process -> independent product content/metadata verification and durable journal; %d-entry test manifest/hardlink check without original; root mode %o with mtime/atime/user-xattr; exact synthetic password marker in backup content streamed safely; unowned/wrong/repeated root/content checks released no secret; job remains running without reference", len(got), rootInfo.Mode().Perm())
}

func nativeRestoreContentLostClaim(t *testing.T, f adapterFixture, claim state.Claim, binding restorebinding.Binding, execution *native.RestoreExecution) {
	t.Helper()
	ctx := context.Background()
	request, err := f.store.RestoreRequest(ctx, state.LocalVaultCaller(), claim.ID)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Stat(f.lab.bin)
	if err != nil {
		t.Fatal(err)
	}
	op, cancel := context.WithTimeout(ctx, 20*time.Second)
	done := make(chan error, 1)
	joined := false
	defer func() {
		cancel()
		if !joined {
			select {
			case <-done:
			case <-time.After(8 * time.Second):
				t.Error("content callback did not join during cleanup")
			}
		}
	}()
	go func() { _, err := f.adapter.VerifyRestoreContents(op, claim, binding, execution); done <- err }()
	pidfd, pid := -1, 0
	until := time.Now().Add(8 * time.Second)
	selector := []byte("\x00" + request.PointReference + ":" + f.config.Bindings[0].SourcePath + "\x00")
	for time.Now().Before(until) && pidfd < 0 {
		for _, candidate := range childrenOf(os.Getpid()) {
			info, err := os.Stat(fmt.Sprintf("/proc/%d/exe", candidate))
			if err != nil || !os.SameFile(info, binary) {
				continue
			}
			args, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", candidate))
			if err != nil || !bytes.Contains(args, []byte("\x00dump\x00")) || !bytes.Contains(args, selector) {
				continue
			}
			locks, err := os.ReadDir(filepath.Join(f.lab.repo, "locks"))
			if err != nil || !publishedNativeLock(locks) {
				continue
			}
			held, err := unix.PidfdOpen(candidate, 0)
			if err != nil {
				continue
			}
			actual, err := os.Stat(fmt.Sprintf("/proc/%d/exe", candidate))
			if err != nil || !os.SameFile(actual, binary) {
				unix.Close(held)
				continue
			}
			if err := unix.PidfdSendSignal(held, unix.SIGSTOP, nil, 0); err != nil {
				unix.Close(held)
				continue
			}
			pidfd, pid = held, candidate
			break
		}
		if pidfd < 0 {
			time.Sleep(time.Millisecond)
		}
	}
	if pidfd < 0 {
		t.Fatal("owned native dump not observed before completion")
	}
	defer unix.Close(pidfd)
	stopped := false
	for time.Now().Before(until) {
		status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if err == nil && bytes.Contains(status, []byte("State:\tT")) {
			stopped = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !stopped {
		t.Fatal("owned native dump stop unconfirmed")
	}
	if err := f.store.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		joined = true
		if !errors.Is(err, native.ErrUncertain) {
			t.Fatal("lost claim did not retain uncertain verification", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("common claim observation did not stop actual dump")
	}
	if err := unix.Kill(-pid, 0); err != unix.ESRCH {
		t.Fatal("native dump group not quiet after callback")
	}
	if _, err := f.store.InspectClaim(ctx, claim, time.Now().UTC()); err == nil {
		t.Fatal("old claim remained authorized after unknown transition")
	}
	inventory, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, current := range inventory {
		if current.ID == claim.ID {
			found = true
			if current.State != "reconciling" || current.Reference != "" || current.ExecutionID != claim.ExecutionID {
				t.Fatal("claim loss committed or released restore")
			}
		}
	}
	if !found {
		t.Fatal("unknown restore disappeared")
	}
	energy, err := f.store.PowerObservation(ctx, time.Now().UTC())
	if err != nil || energy.Reconciling != 1 || energy.Locks < 3 {
		t.Fatal("unknown restore lost common resource/power inhibitors", err)
	}
	journal := filepath.Join(f.config.RuntimeDirectory, "restore-target-"+claim.ExecutionID)
	if _, err := os.Stat(filepath.Join(journal, "verify-check")); err != nil {
		t.Fatal("lost claim check reservation missing", err)
	}
	if _, err := os.Lstat(filepath.Join(journal, "verification")); !os.IsNotExist(err) {
		t.Fatal("lost claim created verification success")
	}
	if err := f.adapter.Close(); !errors.Is(err, native.ErrUncertain) {
		t.Fatal("lost claim did not fence adapter", err)
	}
	// Only after the exact reader's confirmed Wait/group quiet, remove native
	// stale locks in this new fixture with the normal (never force) command.
	f.lab.run(t, 0, "unlock")
	f.lab.run(t, 0, "check", "--read-data")
	t.Log("pidfd-confirmed owned native dump with published lock stopped after common claim became reconciling; heartbeat owner canceled stream, pipes/process joined and group quiet; reservation/claim retained without verification success; repository healthy after normal stale-only fixture unlock")
}

func nativeRestoreContentNegative(t *testing.T, f adapterFixture, claim state.Claim, binding restorebinding.Binding, execution *native.RestoreExecution, target *os.Root, mode string) {
	t.Helper()
	ctx := context.Background()
	journal := filepath.Join(f.config.RuntimeDirectory, "restore-target-"+claim.ExecutionID)
	rootInfo, err := target.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	switch mode {
	case "changed-content":
		info, err := target.Stat("small/file-000.txt")
		if err != nil {
			t.Fatal(err)
		}
		file, err := target.OpenFile("small/file-000.txt", os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		var first [1]byte
		_, err = file.ReadAt(first[:], 0)
		if err == nil {
			first[0] ^= 0xff
			_, err = file.WriteAt(first[:], 0)
		}
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := target.Chtimes("small/file-000.txt", time.Now(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	case "extra-content":
		if err := target.WriteFile("unexpected", []byte("retain synthetic extra"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := target.Chtimes(".", time.Now(), rootInfo.ModTime()); err != nil {
			t.Fatal(err)
		}
	case "missing-content":
		parent, err := target.Stat("small")
		if err != nil {
			t.Fatal(err)
		}
		if err := target.Remove("small/file-001.txt"); err != nil {
			t.Fatal(err)
		}
		if err := target.Chtimes("small", time.Now(), parent.ModTime()); err != nil {
			t.Fatal(err)
		}
	case "incomplete-content-check":
		if err := os.Mkdir(filepath.Join(journal, "verify-check"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	before, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.adapter.VerifyRestoreContents(ctx, claim, binding, execution); !errors.Is(err, native.ErrUncertain) {
		t.Fatal("invalid restore content did not retain uncertain outcome", err)
	}
	after, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if mode == "incomplete-content-check" && len(before) != len(after) {
		t.Fatal("existing content prefix released secret")
	}
	if _, err := os.Lstat(filepath.Join(journal, "verification")); !os.IsNotExist(err) {
		t.Fatal("failed content check created success proof")
	}
	if _, err := os.Stat(filepath.Join(journal, "verify-check")); err != nil {
		t.Fatal("content reservation lost", err)
	}
	if _, err := f.adapter.VerifyRestoreContents(ctx, claim, binding, execution); err == nil {
		t.Fatal("failed content verification retried")
	}
	repeated, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil || len(repeated) != len(after) {
		t.Fatal("failed content retry released secret", err)
	}
	current, err := f.store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.State != "running" || current.Reference != "" {
		t.Fatal("failed content check committed or released claim", err)
	}
	if mode != "incomplete-content-check" {
		if err := f.adapter.Close(); !errors.Is(err, native.ErrUncertain) {
			t.Fatal("failed reserved content check did not fence adapter", err)
		}
	}
	t.Log("actual native restore content check refused " + mode + " with retained target/check/claim; no success proof or job commit, repeat released no secret")
}

func nativeRestoreRootNegative(t *testing.T, f adapterFixture, claim state.Claim, binding restorebinding.Binding, execution *native.RestoreExecution, target *os.Root, mode string) {
	t.Helper()
	ctx := context.Background()
	journal := filepath.Join(f.config.RuntimeDirectory, "restore-target-"+claim.ExecutionID)
	if mode == "unexpected-root-attribute" {
		file, err := target.Open(".")
		if err != nil {
			t.Fatal(err)
		}
		err = unix.Fsetxattr(int(file.Fd()), "user.unexpected-root", []byte("must-retain"), 0)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
	} else if err := os.Mkdir(filepath.Join(journal, "root-check"), 0700); err != nil {
		t.Fatal(err)
	}
	before, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.adapter.VerifyRestoreRootMetadata(ctx, claim, binding, execution); err == nil {
		t.Fatal("invalid root check accepted")
	} else if mode == "unexpected-root-attribute" && !errors.Is(err, native.ErrUncertain) {
		t.Fatal("reserved root failure did not retain uncertainty in returned outcome", err)
	}
	after, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if mode == "incomplete-root-check" && len(before) != len(after) {
		t.Fatal("incomplete root check released another secret")
	}
	if _, err := os.Lstat(filepath.Join(journal, "root-metadata")); !os.IsNotExist(err) {
		t.Fatal("failed root check created proof")
	}
	if _, err := os.Lstat(filepath.Join(journal, "root-check")); err != nil {
		t.Fatal("root reservation lost", err)
	}
	rootInfo, err := target.Stat(".")
	if err != nil || rootInfo.Mode().Perm() != 0700 {
		t.Fatal("refused root changed permissions", err)
	}
	if _, err := f.adapter.VerifyRestoreRootMetadata(ctx, claim, binding, execution); err == nil {
		t.Fatal("failed root check retried")
	}
	repeated, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil || len(repeated) != len(after) {
		t.Fatal("failed root retry released secret", err)
	}
	current, err := f.store.InspectClaim(ctx, claim, time.Now().UTC())
	if err != nil || current.State != "running" || current.Reference != "" {
		t.Fatal("failed root verification committed or released job", err)
	}
	if mode == "unexpected-root-attribute" {
		file, err := target.Open(".")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		buf := make([]byte, 64)
		size, err := unix.Fgetxattr(int(file.Fd()), "user.unexpected-root", buf)
		if err != nil || string(buf[:size]) != "must-retain" {
			t.Fatal("unexpected root attribute removed", err)
		}
		if err := f.adapter.Close(); !errors.Is(err, native.ErrUncertain) {
			t.Fatal("failed reserved root check did not fence adapter", err)
		}
	}
	t.Log("actual native restore retained box/claim and root-check prefix; refused " + mode + " without root proof or job commit; repeat released no secret")
}

func nativeManagedRestoreLostReceipt(t *testing.T, f adapterFixture, claim state.Claim, binding restorebinding.Binding) {
	t.Helper()
	type returned struct {
		execution *native.RestoreExecution
		err       error
	}
	done := make(chan returned, 1)
	operation, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	joined := false
	defer func() {
		cancel()
		if !joined {
			select {
			case result := <-done:
				if result.execution != nil {
					result.execution.Close()
				}
			case <-time.After(8 * time.Second):
				t.Error("restore callback cleanup did not join")
			}
		}
	}()
	go func() {
		execution, err := f.adapter.ExecuteRestoreProcess(operation, claim, binding)
		done <- returned{execution, err}
	}()
	helper, err := os.Stat(f.config.SourceProcess.Binary)
	if err != nil {
		t.Fatal(err)
	}
	var supervisor int
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && supervisor == 0 {
		for _, pid := range childrenOf(os.Getpid()) {
			info, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
			if err == nil && os.SameFile(info, helper) {
				supervisor = pid
				break
			}
		}
		if supervisor == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if supervisor == 0 {
		t.Fatal("managed restore supervisor not observed")
	}
	// A missing start record must mean that no process was ever started.
	if _, err := os.Stat(filepath.Join(f.config.RuntimeDirectory, "restore-target-"+claim.ExecutionID, "start", ".complete")); err != nil {
		t.Fatal("process runs before its start is recorded", err)
	}
	engine, err := nativeexec.OpenBinary(f.lab.bin, resticDigest)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	worker := stopNativeWorker(t, launcherFixture{l: f.lab, engine: engine}, supervisor)
	pidfd, err := unix.PidfdOpen(supervisor, 0)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.Stat(fmt.Sprintf("/proc/%d/exe", supervisor))
	if err != nil || !os.SameFile(actual, helper) {
		unix.Close(pidfd)
		t.Fatal("supervisor identity changed")
	}
	err = unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0)
	unix.Close(pidfd)
	if err != nil {
		t.Fatal(err)
	}
	var result returned
	select {
	case result = <-done:
		joined = true
	case <-time.After(8 * time.Second):
		t.Fatal("managed restore callback did not join")
	}
	if result.execution == nil || !errors.Is(result.err, native.ErrUncertain) {
		t.Fatal("missing supervisor receipt did not fence owner", result.err)
	}
	defer result.execution.Close()
	observation := result.execution.Process()
	if observation.Quiescent || observation.Error != "uncertain" {
		t.Fatal("missing receipt invented process quiescence", observation)
	}
	if _, err := result.execution.Target(); err == nil {
		t.Fatal("unconfirmed process granted target inspection")
	}
	before, err := f.store.VaultAudit(context.Background(), state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.adapter.VerifyRestoreRootMetadata(context.Background(), claim, binding, result.execution); err == nil {
		t.Fatal("unconfirmed process granted root metadata mutation")
	}
	if _, err := f.adapter.VerifyRestoreContents(context.Background(), claim, binding, result.execution); err == nil {
		t.Fatal("unconfirmed process granted content inspection")
	}
	after, err := f.store.VaultAudit(context.Background(), state.LocalVaultCaller())
	if err != nil || len(before) != len(after) {
		t.Fatal("unconfirmed process released root secret", err)
	}
	current, err := f.store.InspectClaim(context.Background(), claim, time.Now().UTC())
	if err != nil || current.State != "running" || current.Reference != "" {
		t.Fatal("missing receipt released claim or committed", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", worker)); os.IsNotExist(err) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := os.Stat(fmt.Sprintf("/proc/%d", worker)); !os.IsNotExist(err) {
		t.Fatal("exact native restore worker survived parent death")
	}
	t.Log("actual exact pinned supervisor loss: protected unknown process record, no claimed quiescence/inspection/commit, claim retained; exact owned engine terminated via parent-death signal")
}
