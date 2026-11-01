//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func TestNativeRestoreSelectionPreflightDurabilityAndRecovery(t *testing.T) {
	for _, mode := range []string{"present", "reject", "before-commit", "changed-record", "missing-journal", "orphan-box", "partial-prefix", "wrong-claim", "lost-live-claim"} {
		t.Run(mode, func(t *testing.T) { nativeRestoreSelectionPreflight(t, mode) })
	}
}
func nativeRestoreSelectionPreflight(t *testing.T, mode string) {
	f := sourceAdapterFixtureOptions(t, false, true, false, true)
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "preflight-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	stop := runQualifiedNativeRunner(t, f.store, f.adapter)
	awaitNativeJob(t, f.store, "preflight-point", "succeeded")
	stop()
	jobs, err := f.store.Inventory(ctx)
	if err != nil || len(jobs) != 1 {
		t.Fatal("backup point unavailable", err)
	}
	point := jobs[0]
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.config.Bindings[0].SourcePath, filepath.Join(f.lab.root, "preflight-original-unavailable")); err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := f.config
	cfg.Store = store
	owner, err := native.Open(ctx, cfg)
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close(); store.Close() })
	recoverOwner := func() error {
		inventory, err := store.Inventory(ctx)
		if err != nil {
			return err
		}
		return owner.Recover(ctx, inventory)
	}
	if err := recoverOwner(); err != nil {
		t.Fatal("initial source-independent recovery", err)
	}
	reopen := func() {
		closeErr := owner.Close()
		expectedUncertain := mode == "orphan-box" || mode == "partial-prefix"
		if closeErr != nil && (!expectedUncertain || !errors.Is(closeErr, native.ErrUncertain)) {
			t.Fatal(closeErr)
		}
		if expectedUncertain && closeErr == nil {
			t.Fatal("fenced owner did not report uncertainty")
		}
		select {
		case <-owner.Done():
		default:
			t.Fatal("owner callbacks/descriptors not joined before Store close")
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		store, err = state.Open(ctx, filepath.Join(f.lab.root, "controller"))
		if err != nil {
			t.Fatal(err)
		}
		cfg.Store = store
		owner, err = native.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
	}
	destination := cfg.RestoreDestinations[0]
	request := state.RestoreRequest{ID: "preflight-restore", PolicyID: "lab-daily", PointJobID: point.ID, PointReference: point.Reference, DestinationID: destination.ID(), Paths: []string{"missing-literal[1]*?"}}
	if mode == "present" {
		request.Paths = []string{"small/file-000.txt"}
	}
	if err := store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), request, destination); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil || claim.ID != request.ID {
		t.Fatal("restore claim unavailable", err)
	}
	journal := filepath.Join(cfg.RuntimeDirectory, "restore-rejection-"+claim.ExecutionID)
	parent, err := destination.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	parentName := parent.Name()
	parent.Close()
	noTarget := func() {
		if _, err := os.Lstat(filepath.Join(cfg.RuntimeDirectory, "restore-target-"+claim.ExecutionID)); !os.IsNotExist(err) {
			t.Fatal("preflight created target journal")
		}
		entries, err := os.ReadDir(parentName)
		if err != nil || len(entries) != 0 {
			t.Fatal("preflight created target box", err)
		}
	}
	before, err := store.VaultAudit(ctx, state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	if mode == "orphan-box" || mode == "partial-prefix" {
		path := journal
		if mode == "orphan-box" {
			path = filepath.Join(parentName, "restore-"+claim.ExecutionID)
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := owner.PreflightRestoreSelection(ctx, claim, destination); err == nil {
			t.Fatal("ambiguous preflight accepted")
		}
		after, err := store.VaultAudit(ctx, state.LocalVaultCaller())
		if err != nil || len(after) != len(before) {
			t.Fatal("ambiguous prefix released secret", err)
		}
		reopen()
		if err := recoverOwner(); err == nil {
			t.Fatal("orphan/partial recovery accepted")
		}
		if _, err := os.Lstat(path); err != nil {
			t.Fatal("uncertain resource removed", err)
		}
		t.Log("actual orphan/partial preflight refused before secret, resources retained and restart fenced:", mode)
		return
	}
	if mode == "wrong-claim" {
		wrong := claim
		wrong.Token = strings.Repeat("0", 32)
		if _, err := owner.PreflightRestoreSelection(ctx, wrong, destination); err == nil {
			t.Fatal("wrong claim preflight accepted")
		}
		after, err := store.VaultAudit(ctx, state.LocalVaultCaller())
		if err != nil || len(after) != len(before) {
			t.Fatal("wrong claim released secret", err)
		}
	}
	if mode == "lost-live-claim" {
		nativePreflightLostClaim(t, store, owner, claim, destination, f.lab)
		noTarget()
		if _, err := os.Lstat(journal); !os.IsNotExist(err) {
			t.Fatal("lost preflight claim published rejection")
		}
		return
	}
	observation, err := owner.PreflightRestoreSelection(ctx, claim, destination)
	if err != nil || len(observation.CatalogDigest) != 64 {
		t.Fatal("native preflight failed", err)
	}
	noTarget()
	if mode == "present" {
		if observation.Rejected || len(observation.SelectionDigest) != 64 {
			t.Fatal("existing literal selection not qualified")
		}
		if _, err := os.Lstat(journal); !os.IsNotExist(err) {
			t.Fatal("positive preflight created rejection")
		}
		current, err := store.InspectClaim(ctx, claim, time.Now().UTC())
		if err != nil || current.Reference != "" || current.State != "running" {
			t.Fatal("preflight committed job", err)
		}
		t.Log("actual authenticated literal selection qualified without original, target/start/commit or rejection journal")
		return
	}
	if !observation.Rejected || observation.SelectionDigest != "" {
		t.Fatal("missing selection not rejected")
	}
	files, err := privatefs.ReadBundle(journal, "restic-restore-rejection-v1", []string{"rejection.json"})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(files["rejection.json"])
	expectedDigest := hex.EncodeToString(sum[:])
	if mode == "before-commit" {
		reopen()
		if err := recoverOwner(); err != nil {
			t.Fatal("pending rejection recovery failed", err)
		}
		claim, err = store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
		if err != nil || !claim.Reconciling {
			t.Fatal("pending rejection did not get fresh reconciliation claim", err)
		}
	}
	outcome, err := owner.Inspect(ctx, claim)
	if err != nil || outcome.Status != state.RejectedBeforeStart || !outcome.Quiescent || !outcome.NotStarted || outcome.Reference != "" || outcome.RejectionDigest != expectedDigest {
		t.Fatal("durable native rejection not inspectable", err)
	}
	if err := store.Resolve(ctx, claim, time.Now().UTC(), outcome); err != nil {
		t.Fatal(err)
	}
	digest, err := store.RestoreRejectionDigest(ctx, claim)
	if err != nil || digest != expectedDigest {
		t.Fatal("terminal rejection ledger mismatch", err)
	}
	noTarget()
	power, err := store.PowerObservation(ctx, time.Now().UTC())
	if err != nil || power.Locks != 0 || power.Active != 0 || power.Reconciling != 0 {
		t.Fatal("terminal rejection retained locks", err)
	}
	if mode == "changed-record" {
		var record map[string]json.RawMessage
		if json.Unmarshal(files["rejection.json"], &record) != nil {
			t.Fatal("record decode")
		}
		record["catalog_digest"], _ = json.Marshal(strings.Repeat("f", 64))
		changed, _ := json.Marshal(record)
		path := filepath.Join(journal, "rejection.json")
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, changed, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "missing-journal" {
		if err := os.Rename(journal, filepath.Join(f.lab.root, "retained-rejection-outside-runtime")); err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	err = recoverOwner()
	if mode == "changed-record" || mode == "missing-journal" {
		if err == nil {
			t.Fatal("terminal ledger/journal contradiction accepted")
		}
		t.Log("actual terminal journal/ledger contradiction fenced after restart, no adoption or cleanup:", mode)
		return
	}
	if err != nil {
		t.Fatal("terminal rejection recovery failed", err)
	}
	noTarget()
	ledger, err := store.RestoreRejectionInventory(ctx)
	if err != nil || len(ledger) != 1 || ledger[0].Digest != expectedDigest {
		t.Fatal("terminal rejection lost across restart", err)
	}
	t.Log("actual shared Runner backup -> original absent -> authenticated missing selection -> immutable native refusal without box/start -> fresh Inspect/current Resolve -> failed attempt 1, exact ledger, no locks -> source-independent restart accepted:", mode)
}

func nativePreflightLostClaim(t *testing.T, store *state.Store, owner *native.Adapter, claim state.Claim, destination restorebinding.Binding, lab nativeLab) {
	t.Helper()
	ctx := context.Background()
	pointBefore := fileDigest(t, filepath.Join(lab.repo, "snapshots", mustPreflightPoint(t, store, claim.ID)))
	binary, err := os.Stat(lab.bin)
	if err != nil {
		t.Fatal(err)
	}
	operation, cancel := context.WithTimeout(ctx, 20*time.Second)
	done := make(chan error, 1)
	joined := false
	defer func() {
		cancel()
		if !joined {
			select {
			case <-done:
			case <-time.After(7 * time.Second):
				t.Error("preflight callback did not join")
			}
		}
	}()
	go func() {
		observation, err := owner.PreflightRestoreSelection(operation, claim, destination)
		if observation.Rejected && err == nil {
			err = errors.New("unexpected completed rejection before claim loss")
		}
		done <- err
	}()
	pidfd, pid := -1, 0
	until := time.Now().Add(8 * time.Second)
	for time.Now().Before(until) && pidfd < 0 {
		for _, candidate := range childrenOf(os.Getpid()) {
			info, err := os.Stat(fmt.Sprintf("/proc/%d/exe", candidate))
			if err != nil || !os.SameFile(info, binary) {
				continue
			}
			args, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", candidate))
			if err != nil || !bytes.Contains(args, []byte("\x00cat\x00")) || !bytes.Contains(args, []byte("\x00"+lab.repo+"\x00")) {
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
		t.Fatal("actual owned metadata reader not observed")
	}
	defer unix.Close(pidfd)
	stopped := false
	until = time.Now().Add(time.Second)
	for time.Now().Before(until) {
		status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if err == nil && bytes.Contains(status, []byte("State:\tT")) {
			stopped = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !stopped {
		t.Fatal("native metadata stop unconfirmed")
	}
	if err := store.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		joined = true
		if !errors.Is(err, native.ErrUncertain) {
			t.Fatal("claim loss did not fence preflight", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("claim observation failed to cancel actual native metadata process")
	}
	if err := unix.Kill(-pid, 0); err != unix.ESRCH {
		t.Fatal("metadata process group still alive")
	}
	ledger, err := store.RestoreRejectionInventory(ctx)
	if err != nil || len(ledger) != 0 {
		t.Fatal("lost claim created terminal rejection ledger", err)
	}
	power, err := store.PowerObservation(ctx, time.Now().UTC())
	if err != nil || power.Reconciling != 1 || power.Locks < 3 {
		t.Fatal("lost preflight claim released protection", err)
	}
	pointAfter := fileDigest(t, filepath.Join(lab.repo, "snapshots", mustPreflightPoint(t, store, claim.ID)))
	if pointBefore != pointAfter {
		t.Fatal("preflight changed original native point")
	}
	t.Log("actual pidfd-confirmed stopped metadata reader canceled/joined by shared claim observer; unknown retained locks, no target/rejection/ledger, original point retained")
}
func mustPreflightPoint(t *testing.T, store *state.Store, id string) string {
	t.Helper()
	r, err := store.RestoreRequest(context.Background(), state.LocalVaultCaller(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r.PointReference
}
