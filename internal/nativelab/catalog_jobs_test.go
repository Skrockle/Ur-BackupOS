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
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/load"

	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

func TestNativeCatalogRunnerWithoutOriginalAndRestart(t *testing.T) {
	f := sourceAdapterFixtureCatalogOptions(t, false, true, false, false, true)
	ctx := context.Background()
	expected, err := manifest(f.config.Bindings[0].SourcePath)
	if err != nil {
		t.Fatal(err)
	}

	if err := f.store.Enqueue(ctx, state.Job{ID: "catalog-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	stop := runQualifiedNativeRunner(t, f.store, f.adapter)
	awaitNativeJob(t, f.store, "catalog-point", "succeeded")
	stop()
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.config.Bindings[0].SourcePath, filepath.Join(f.lab.root, "catalog-original-unavailable")); err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(ctx, f.store.Directory())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := f.config
	cfg.Store = store
	owner, err := native.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { owner.Close() }()
	if err := store.CreateCatalogRequest(ctx, state.LocalVaultCaller(), "catalog-read", "catalog-point", cfg.RestoreDestinations[0]); err != nil {
		t.Fatal(err)
	}
	stop = runQualifiedNativeRunner(t, store, owner)
	awaitNativeJob(t, store, "catalog-read", "succeeded")
	stop()
	allBefore := readAllNativeCatalogPages(t, owner, "catalog-read")
	if len(allBefore) != len(expected) {
		t.Fatal("native catalog entry count differs from independent source manifest", len(allBefore), len(expected))
	}
	for name, want := range expected {
		entry, ok := allBefore[name]
		if !ok {
			t.Fatal("native catalog lost source manifest member", name)
		}
		mode := os.FileMode(want.Mode)
		kind := "file"
		if mode.IsDir() {
			kind = "dir"
		} else if mode&os.ModeSymlink != 0 {
			kind = "symlink"
		}
		if entry.Type != kind || entry.Name != filepath.Base(name) || kind == "file" && (entry.Size != uint64(want.Size) || entry.Modified.UnixNano() != want.Modified) {
			t.Fatal("native display metadata differs from independent source manifest", name)
		}
	}
	before, err := owner.CatalogDirectory(ctx, state.LocalVaultCaller(), "catalog-read", ".", 0)
	if err != nil || len(before.Entries) == 0 {
		t.Fatal("native catalog root unavailable", err)
	}
	parent, err := cfg.RestoreDestinations[0].OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := parent.Open(".")
	if err != nil {
		parent.Close()
		t.Fatal(err)
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	parent.Close()
	if err != nil || len(names) != 0 {
		t.Fatal("catalog created restore box")
	}
	inventory, err := store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range inventory {
		if c.ID == "catalog-read" && (c.Kind != state.CatalogJob || c.Attempt != 1 || len(c.Reference) != 64) {
			t.Fatal("catalog committed wrong identity")
		}
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	owner, err = native.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Recover(ctx, inventory); err != nil {
		t.Fatal("catalog recovery", err)
	}
	after, err := owner.CatalogDirectory(ctx, state.LocalVaultCaller(), "catalog-read", ".", 0)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("catalog restart changed page", err)
	}
	if allAfter := readAllNativeCatalogPages(t, owner, "catalog-read"); !reflect.DeepEqual(allBefore, allAfter) {
		t.Fatal("catalog restart changed complete tree")
	}

	if _, err := owner.CatalogDirectory(ctx, state.LocalVaultCaller(), "catalog-read", "../escape", 0); err == nil {
		t.Fatal("catalog traversal")
	}
	if _, err := owner.CatalogDirectory(ctx, state.VaultCaller{Principal: access.Principal{ID: "untrusted", Role: access.Administrator}}, "catalog-read", ".", 0); err == nil {
		t.Fatal("unauthenticated catalog read")
	}
	var execution, pointID string
	for _, c := range inventory {
		if c.ID == "catalog-read" {
			execution = c.ExecutionID
		}
		if c.ID == "catalog-point" {
			pointID = c.Reference
		}
	}
	journal := filepath.Join(cfg.RuntimeDirectory, "catalogs", execution)
	for _, mode := range []string{"missing-result", "tampered-payload", "tampered-result", "orphan-prefix", "missing-native-point"} {
		if err := owner.Close(); err != nil {
			t.Fatal(err)
		}
		var repair func()
		switch mode {
		case "missing-result", "missing-native-point":
			original := filepath.Join(journal, "result")
			if mode == "missing-native-point" {
				original = filepath.Join(cfg.Bindings[0].RepositoryPath, "snapshots", pointID)
			}
			saved := filepath.Join(f.lab.root, "saved-"+mode)
			if err := os.Rename(original, saved); err != nil {
				t.Fatal(err)
			}
			repair = func() {
				if err := os.Rename(saved, original); err != nil {
					t.Fatal(err)
				}
			}
		case "tampered-payload", "tampered-result":
			file := filepath.Join(journal, "payload", "catalog.json")
			if mode == "tampered-result" {
				file = filepath.Join(journal, "result", "result.json")
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			altered := []byte(`{"format":1,"entries":[]}`)
			if mode == "tampered-result" {
				altered = bytes.Replace(raw, []byte(`"quiescent":true`), []byte(`"quiescent":false`), 1)
			}
			if bytes.Equal(raw, altered) {
				t.Fatal("fault fixture unchanged")
			}
			if err := os.WriteFile(file, altered, 0600); err != nil {
				t.Fatal(err)
			}
			repair = func() {
				if err := os.WriteFile(file, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
		case "orphan-prefix":
			path := filepath.Join(cfg.RuntimeDirectory, "catalogs", strings.Repeat("c", 32))
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			repair = func() {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
		}
		damaged, err := native.Open(ctx, cfg)
		if err != nil {
			repair()
			t.Fatal("damaged owner open", mode, err)
		}
		recoveryErr := damaged.Recover(ctx, inventory)
		if _, err := damaged.CatalogDirectory(ctx, state.LocalVaultCaller(), "catalog-read", ".", 0); err == nil {
			t.Error("failed barrier exposed catalog", mode)
		}
		damaged.Close()
		repair()
		if recoveryErr == nil {
			t.Fatal("damaged native catalog history accepted", mode)
		}
		owner, err = native.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := owner.Recover(ctx, inventory); err != nil {
			t.Fatal("repaired fixture did not recover", mode, err)
		}
	}
	t.Logf("independent pre-backup source manifest: all %d entries, types, file sizes and file mtimes match paginated catalog before and after restart", len(expected))
	t.Log("actual CatalogJobs runner/vault/native read without original source, shared resource claims, one committed attempt, no target, persisted page and complete history recovery passed")
}

func TestNativeCatalogReconciliationKeepsLocksUntilBoundOutcome(t *testing.T) {
	for _, mode := range []string{"unresolved-completion", "request-only", "payload-without-result", "forged-coherent-completion", "forged-point-time", "changed-in-memory-completion"} {
		t.Run(mode, func(t *testing.T) {
			f := sourceAdapterFixtureCatalogOptions(t, false, true, false, false, true)
			ctx := context.Background()
			if err := f.store.Enqueue(ctx, state.Job{ID: "catalog-point", PolicyID: "lab-daily"}); err != nil {
				t.Fatal(err)
			}
			stop := runQualifiedNativeRunner(t, f.store, f.adapter)
			awaitNativeJob(t, f.store, "catalog-point", "succeeded")
			stop()
			if err := f.adapter.Close(); err != nil {
				t.Fatal(err)
			}
			owner, err := native.Open(ctx, f.config)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { owner.Close() }()
			inventory, err := f.store.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := owner.Recover(ctx, inventory); err != nil {
				t.Fatal(err)
			}
			if err := f.store.CreateCatalogRequest(ctx, state.LocalVaultCaller(), "catalog-read", "catalog-point", f.config.RestoreDestinations[0]); err != nil {
				t.Fatal(err)
			}
			scope := owner.ClaimScope()
			scope.Kinds = []string{state.CatalogJob}
			claim, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, scope)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.store.Enqueue(ctx, state.Job{ID: "z-backup", PolicyID: "lab-daily"}); err != nil {
				t.Fatal(err)
			}
			backupScope := state.ClaimScope{PolicyIDs: scope.PolicyIDs, Kinds: []string{"backup"}}
			if _, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, backupScope); !errors.Is(err, state.ErrNoJob) {
				t.Fatal("backup overlapped catalog claim", err)
			}
			if err := owner.Execute(ctx, claim); err != nil {
				t.Fatal("actual catalog execute", err)
			}
			if mode == "changed-in-memory-completion" {
				file := filepath.Join(f.config.RuntimeDirectory, "catalogs", claim.ExecutionID, "result", "result.json")
				raw, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				var record map[string]json.RawMessage
				if err := json.Unmarshal(raw, &record); err != nil {
					t.Fatal(err)
				}
				record["status"], _ = json.Marshal("absent")
				for _, field := range []string{"snapshot_id", "snapshot_digest", "payload_digest"} {
					record[field], _ = json.Marshal("")
				}
				record["snapshot_time"], _ = json.Marshal(time.Time{})
				record["payload_bytes"], _ = json.Marshal(0)
				raw, err = json.Marshal(record)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, raw, 0600); err != nil {
					t.Fatal(err)
				}
				outcome, err := owner.Inspect(ctx, claim)
				if !errors.Is(err, jobs.ErrAdapterFenced) || outcome.Quiescent || outcome.Status == state.Committed {
					t.Fatal("known authenticated publication was forgotten as absence", err)
				}
				if _, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, backupScope); !errors.Is(err, state.ErrNoJob) {
					t.Fatal("changed in-memory publication lost locks", err)
				}
				t.Log("unchanged owner rejected negative observation contradicting its authenticated native publication")
				return
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
			journal := filepath.Join(f.config.RuntimeDirectory, "catalogs", claim.ExecutionID)
			if mode == "request-only" || mode == "payload-without-result" {
				if err := os.Rename(filepath.Join(journal, "result"), filepath.Join(f.lab.root, "unpublished-result")); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "request-only" {
				if err := os.Rename(filepath.Join(journal, "payload"), filepath.Join(f.lab.root, "unpublished-payload")); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "forged-coherent-completion" || mode == "forged-point-time" {
				resultPath := filepath.Join(journal, "result", "result.json")
				raw, err := os.ReadFile(resultPath)
				if err != nil {
					t.Fatal(err)
				}
				var record map[string]json.RawMessage
				if err := json.Unmarshal(raw, &record); err != nil {
					t.Fatal(err)
				}
				if mode == "forged-coherent-completion" {
					payload := []byte(`{"format":1,"entries":[]}`)
					sum := sha256.Sum256(payload)
					record["payload_digest"], _ = json.Marshal(hex.EncodeToString(sum[:]))
					record["payload_bytes"], _ = json.Marshal(len(payload))
					if err := os.WriteFile(filepath.Join(journal, "payload", "catalog.json"), payload, 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					record["snapshot_time"], _ = json.Marshal(time.Now().UTC().Add(time.Hour))
				}
				changed, err := json.Marshal(record)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(resultPath, changed, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err := state.Open(ctx, f.store.Directory())
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			cfg := f.config
			cfg.Store = store
			owner, err = native.Open(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			inventory, err = store.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := owner.Recover(ctx, inventory); err != nil {
				t.Fatal("partial catalog recovery", err)
			}
			if _, err := store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, backupScope); !errors.Is(err, state.ErrNoJob) {
				t.Fatal("restart lost catalog protection", err)
			}
			reconciled, err := store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, scope)
			if err != nil || !reconciled.Reconciling || reconciled.ExecutionID != claim.ExecutionID || reconciled.Attempt != claim.Attempt {
				t.Fatal("wrong reconciliation claim", err)
			}
			outcome, err := owner.Inspect(ctx, reconciled)
			if mode == "forged-coherent-completion" || mode == "forged-point-time" {
				if !errors.Is(err, jobs.ErrAdapterFenced) || outcome.Status == state.Committed || outcome.Quiescent {
					t.Fatal("self-consistent forged unresolved journal became authentic result", mode, err)
				}
				if _, err := store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, backupScope); !errors.Is(err, state.ErrNoJob) {
					t.Fatal("forged result released protection", err)
				}
				if _, err := owner.CatalogDirectory(ctx, state.LocalVaultCaller(), claim.ID, ".", 0); err == nil {
					t.Fatal("forged result exposed page")
				}
				t.Log("fresh native catalog reauthentication rejected self-consistent unresolved forgery:", mode)
				return
			}
			if err != nil || !outcome.Quiescent {
				t.Fatal("catalog inspection", err)
			}
			want := state.Absent
			if mode == "unresolved-completion" {
				want = state.Committed
			}
			if outcome.Status != want || mode != "unresolved-completion" && outcome.Reference != "" {
				t.Fatal("partial catalog became success")
			}
			if err := store.Resolve(ctx, reconciled, time.Now().UTC(), outcome); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, backupScope); err != nil {
				t.Fatal("bound outcome did not release resources", err)
			}
			inventory, err = store.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range inventory {
				if c.ID == claim.ID {
					expected := "queued"
					if mode == "unresolved-completion" {
						expected = "succeeded"
					}
					if c.State != expected || c.Attempt != 1 {
						t.Fatal("catalog outcome did not preserve attempt", c.State, c.Attempt)
					}
				}
			}
			t.Log("actual native catalog stage -> held locks across controller restart -> fresh current Inspect/Resolve:", mode)
		})
	}
}

func pauseOwnedCatalogReader(t *testing.T, lab nativeLab) (int, int) {
	t.Helper()
	binary, err := os.Stat(lab.bin)
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(8 * time.Second)
	for time.Now().Before(until) {
		for _, pid := range childrenOf(os.Getpid()) {
			info, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
			if err != nil || !os.SameFile(info, binary) {
				continue
			}
			args, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
			if err != nil || !bytes.Contains(args, []byte("\x00cat\x00")) || !bytes.Contains(args, []byte("\x00"+lab.repo+"\x00")) {
				continue
			}
			fd, err := unix.PidfdOpen(pid, 0)
			if err != nil {
				continue
			}
			actual, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
			if err != nil || !os.SameFile(actual, binary) {
				unix.Close(fd)
				continue
			}
			if err := unix.PidfdSendSignal(fd, unix.SIGSTOP, nil, 0); err != nil {
				unix.Close(fd)
				continue
			}
			stopped := false
			untilStopped := time.Now().Add(time.Second)
			for time.Now().Before(untilStopped) {
				status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
				if err == nil && bytes.Contains(status, []byte("State:\tT")) {
					stopped = true
					break
				}
				time.Sleep(time.Millisecond)
			}
			if !stopped {
				unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
				unix.Close(fd)
				t.Fatal("owned catalog reader stop unconfirmed")
			}
			return fd, pid
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("actual owned catalog reader not observed")
	return -1, 0
}
func TestNativeCatalogClaimLossKillsReaderAndRetainsProtection(t *testing.T) {
	f := sourceAdapterFixtureCatalogOptions(t, false, true, false, false, true)
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "catalog-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	stop := runQualifiedNativeRunner(t, f.store, f.adapter)
	awaitNativeJob(t, f.store, "catalog-point", "succeeded")
	stop()
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	owner, err := native.Open(ctx, f.config)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	inventory, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Recover(ctx, inventory); err != nil {
		t.Fatal(err)
	}
	pointFile := filepath.Join(f.lab.repo, "snapshots", inventory[0].Reference)
	before := fileDigest(t, pointFile)
	if err := f.store.CreateCatalogRequest(ctx, state.LocalVaultCaller(), "catalog-read", "catalog-point", f.config.RestoreDestinations[0]); err != nil {
		t.Fatal(err)
	}
	scope := owner.ClaimScope()
	scope.Kinds = []string{state.CatalogJob}
	claim, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, scope)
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
				t.Error("catalog callback did not join")
			}
		}
	}()
	go func() { done <- owner.Execute(operation, claim) }()
	fd, pid := pauseOwnedCatalogReader(t, f.lab)
	defer unix.Close(fd)
	if err := f.store.Resolve(ctx, claim, time.Now().UTC(), state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Unknown}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		joined = true
		if !errors.Is(err, jobs.ErrAdapterFenced) {
			t.Fatal("catalog claim loss did not fence", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("catalog observer failed to kill stopped native reader")
	}
	if err := unix.Kill(-pid, 0); err != unix.ESRCH {
		t.Fatal("owned native catalog group survived")
	}
	if before != fileDigest(t, pointFile) {
		t.Fatal("catalog claim loss changed backup point")
	}
	if _, err := os.Lstat(filepath.Join(f.config.RuntimeDirectory, "catalogs", claim.ExecutionID, "result")); !os.IsNotExist(err) {
		t.Fatal("lost claim published catalog result", err)
	}
	if err := f.store.Enqueue(ctx, state.Job{ID: "z-backup", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	backupScope := state.ClaimScope{PolicyIDs: scope.PolicyIDs, Kinds: []string{"backup"}}
	if _, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 2, time.Minute, load.Sample{}, backupScope); !errors.Is(err, state.ErrNoJob) {
		t.Fatal("claim loss released repository protection", err)
	}
	if err := owner.Close(); !errors.Is(err, native.ErrUncertain) {
		t.Fatal("uncertain catalog owner closed as success", err)
	}
	select {
	case <-owner.Done():
	default:
		t.Fatal("catalog owner retained callbacks")
	}
	t.Log("actual pinned cat reader stopped by pidfd; lost durable claim canceled and joined group, kept point unchanged and Store locks held, no result or success")
}

func readAllNativeCatalogPages(t *testing.T, owner *native.Adapter, id string) map[string]native.RestoreDirectoryEntry {
	t.Helper()
	result := map[string]native.RestoreDirectoryEntry{}
	directories := []string{"."}
	for i := 0; i < len(directories); i++ {
		directory := directories[i]
		offset := 0
		for {
			page, err := owner.CatalogDirectory(context.Background(), state.LocalVaultCaller(), id, directory, offset)
			if err != nil || page.Directory != directory || page.Offset != offset || len(page.Entries) > 25 {
				t.Fatal("native catalog page", directory, offset, err)
			}
			for _, entry := range page.Entries {
				if _, duplicate := result[entry.Path]; duplicate {
					t.Fatal("native catalog duplicate member", entry.Path)
				}
				result[entry.Path] = entry
				if entry.Type == "dir" {
					directories = append(directories, entry.Path)
				}
				if len(result) > 10000 {
					t.Fatal("synthetic catalog traversal exceeded fixture bound")
				}
			}
			if page.NextOffset == -1 {
				break
			}
			if page.NextOffset <= offset {
				t.Fatal("native catalog page did not advance")
			}
			offset = page.NextOffset
		}
	}
	return result
}
