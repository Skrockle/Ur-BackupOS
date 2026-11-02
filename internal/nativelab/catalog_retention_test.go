//go:build linux && amd64

package nativelab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ur-backupos/internal/jobs"
	"ur-backupos/internal/load"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

func nativeRetirementFixture(t *testing.T) (adapterFixture, *native.Adapter, state.Claim) {
	t.Helper()
	f := sourceAdapterFixtureCatalogOptions(t, false, true, false, false, true)
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "retention-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	stop := runQualifiedNativeRunner(t, f.store, f.adapter)
	awaitNativeJob(t, f.store, "retention-point", "succeeded")
	stop()
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.config.Bindings[0].SourcePath, filepath.Join(f.lab.root, "retention-original-unavailable")); err != nil {
		t.Fatal(err)
	}
	owner, err := native.Open(ctx, f.config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.Close() })
	if err := f.store.CreateCatalogRequest(ctx, state.LocalVaultCaller(), "retention-catalog", "retention-point", f.config.RestoreDestinations[0]); err != nil {
		t.Fatal(err)
	}
	stop = runQualifiedNativeRunner(t, f.store, owner)
	awaitNativeJob(t, f.store, "retention-catalog", "succeeded")
	stop()
	inv, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range inv {
		if c.ID == "retention-catalog" {
			return f, owner, c
		}
	}
	t.Fatal("committed native catalog unavailable")
	return f, nil, state.Claim{}
}
func nativeCatalogExpiry(t *testing.T, journal string) time.Time {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(journal, "result", "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Created int64 `json:"created"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.Created <= 0 {
		t.Fatal("native result creation unavailable", err)
	}
	return time.Unix(result.Created, 0).UTC().Add(24 * time.Hour)
}
func TestNativeCatalogRetentionReclaimsCacheAndSurvivesClockRollback(t *testing.T) {
	f, owner, completed := nativeRetirementFixture(t)
	ctx := context.Background()
	defer func() { owner.Close() }()
	journal := filepath.Join(f.config.RuntimeDirectory, "catalogs", completed.ExecutionID)
	expiry := nativeCatalogExpiry(t, journal)
	inv, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var point string
	for _, c := range inv {
		if c.ID == "retention-point" {
			point = c.Reference
		}
	}
	pointFile := filepath.Join(f.lab.repo, "snapshots", point)
	pointBefore := fileDigest(t, pointFile)
	requestBefore := fileDigest(t, filepath.Join(journal, "request", "request.json"))
	resultBefore := fileDigest(t, filepath.Join(journal, "result", "result.json"))
	payload, err := os.ReadFile(filepath.Join(journal, "payload", "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.SweepExpiredCatalogs(ctx, expiry.Add(-time.Nanosecond)); err != nil {
		t.Fatal("fresh cache sweep", err)
	}
	if _, err := os.Stat(filepath.Join(journal, "payload", "catalog.json")); err != nil {
		t.Fatal("cache removed before policy boundary")
	}
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for range 3 {
				page, err := owner.CatalogDirectory(ctx, state.LocalVaultCaller(), completed.ID, ".", 0)
				if err != nil && !errors.Is(err, native.ErrUnavailable) {
					t.Error("reader observed intermediate deletion", err)
					return
				}
				if err == nil && len(page.Entries) == 0 {
					t.Error("reader received partial empty catalog")
					return
				}
			}
		}()
	}
	// Trusted clock injection models policy expiry; no host time is changed.
	if err := owner.SweepExpiredCatalogs(ctx, expiry); err != nil {
		t.Fatal("native expiry sweep", err)
	}
	readers.Wait()
	if _, err := os.Lstat(filepath.Join(journal, "payload")); !os.IsNotExist(err) {
		t.Fatal("expired private cache still present", err)
	}
	if _, err := owner.CatalogDirectory(ctx, state.LocalVaultCaller(), completed.ID, ".", 0); !errors.Is(err, native.ErrUnavailable) {
		t.Fatal("retired catalog revived at earlier actual wall time", err)
	}
	if pointBefore != fileDigest(t, pointFile) || requestBefore != fileDigest(t, filepath.Join(journal, "request", "request.json")) || resultBefore != fileDigest(t, filepath.Join(journal, "result", "result.json")) {
		t.Fatal("cache retirement changed backup or immutable evidence")
	}
	if err := owner.SweepExpiredCatalogs(ctx, time.Now().UTC()); err != nil {
		t.Fatal("repeat sweep after clock rollback", err)
	}
	for _, survivor := range []string{"complete-payload", "marker-only", "empty-root"} {
		if err := owner.Close(); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(journal, "payload")
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if survivor == "complete-payload" {
			if err := os.WriteFile(filepath.Join(path, "catalog.json"), payload, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if survivor != "empty-root" {
			if err := os.WriteFile(filepath.Join(path, ".complete"), []byte("restic-catalog-payload-v1\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		owner, err = native.Open(ctx, f.config)
		if err != nil {
			t.Fatal(err)
		}
		current, err := f.store.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := owner.Recover(ctx, current); err != nil {
			t.Fatal("native partial-delete recovery", survivor, err)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("native recovery left retired survivor", survivor, err)
		}
		if _, err := owner.CatalogDirectory(ctx, state.LocalVaultCaller(), completed.ID, ".", 0); !errors.Is(err, native.ErrUnavailable) {
			t.Fatal("recovery revived retired metadata", survivor, err)
		}
	}
	if err := f.store.CreateCatalogRequest(ctx, state.LocalVaultCaller(), "retention-refreshed", "retention-point", f.config.RestoreDestinations[0]); err != nil {
		t.Fatal(err)
	}
	scope := owner.ClaimScope()
	scope.Kinds = []string{state.CatalogJob}
	claim, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, scope)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Execute(ctx, claim); err != nil {
		t.Fatal("new native read after reclamation", err)
	}
	outcome, err := owner.Inspect(ctx, claim)
	if err != nil || outcome.Status != state.Committed || !outcome.Quiescent {
		t.Fatal("refreshed native catalog outcome", err)
	}
	if err := f.store.Resolve(ctx, claim, time.Now().UTC(), outcome); err != nil {
		t.Fatal(err)
	}
	page, err := owner.CatalogDirectory(ctx, state.LocalVaultCaller(), claim.ID, ".", 0)
	if err != nil || len(page.Entries) == 0 {
		t.Fatal("new native catalog after reclamation unavailable", err)
	}
	if pointBefore != fileDigest(t, pointFile) {
		t.Fatal("refresh changed source backup")
	}
	t.Log("actual native catalog: policy boundary, four concurrent readers, physical cache removal, unchanged backup/request/result, clock rollback, three partial-delete startup states, fresh native reload without original passed")
}
func TestNativeCatalogRetentionRefusesForeignMembers(t *testing.T) {
	f, owner, c := nativeRetirementFixture(t)
	ctx := context.Background()
	journal := filepath.Join(f.config.RuntimeDirectory, "catalogs", c.ExecutionID)
	payloadFile := filepath.Join(journal, "payload", "catalog.json")
	before := fileDigest(t, payloadFile)
	foreign := filepath.Join(journal, "payload", "foreign")
	if err := os.WriteFile(foreign, []byte("synthetic must remain"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := owner.SweepExpiredCatalogs(ctx, nativeCatalogExpiry(t, journal)); !errors.Is(err, jobs.ErrAdapterFenced) {
		t.Fatal("foreign cache member did not fence maintenance", err)
	}
	if before != fileDigest(t, payloadFile) {
		t.Fatal("failed sweep changed original payload")
	}
	if raw, err := os.ReadFile(foreign); err != nil || string(raw) != "synthetic must remain" {
		t.Fatal("foreign data erased")
	}
	if err := owner.Close(); !errors.Is(err, native.ErrUncertain) {
		t.Fatal("uncertain sweep closed as success", err)
	}
	t.Log("actual native cache foreign-member refusal kept payload and foreign data; no generic recursive removal")
}

func TestNativeCatalogRetentionDiscardsOnlyFinalRecordedAbsence(t *testing.T) {
	f, owner, _ := nativeRetirementFixture(t)
	ctx := context.Background()
	defer func() { owner.Close() }()
	if err := f.store.CreateCatalogRequest(ctx, state.LocalVaultCaller(), "retention-failed", "retention-point", f.config.RestoreDestinations[0]); err != nil {
		t.Fatal(err)
	}
	scope := owner.ClaimScope()
	scope.Kinds = []string{state.CatalogJob}
	var journals []string
	var expiry time.Time
	for attempt := 1; attempt <= 3; attempt++ {
		var claim state.Claim
		until := time.Now().Add(8 * time.Second)
		for time.Now().Before(until) {
			c, err := f.store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, scope)
			if err == nil {
				claim = c
				break
			}
			if !errors.Is(err, state.ErrNoJob) {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if claim.ID != "retention-failed" || claim.Attempt != attempt {
			t.Fatal("retry claim unavailable", attempt)
		}
		if err := owner.Execute(ctx, claim); err != nil {
			t.Fatal(err)
		}
		if err := owner.Close(); err != nil {
			t.Fatal(err)
		}
		journal := filepath.Join(f.config.RuntimeDirectory, "catalogs", claim.ExecutionID)
		if err := os.Rename(filepath.Join(journal, "result"), filepath.Join(f.lab.root, fmt.Sprintf("retention-unpublished-%d", attempt))); err != nil {
			t.Fatal(err)
		}
		var err error
		owner, err = native.Open(ctx, f.config)
		if err != nil {
			t.Fatal(err)
		}
		inv, err := f.store.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := owner.Recover(ctx, inv); err != nil {
			t.Fatal(err)
		}
		outcome, err := owner.Inspect(ctx, claim)
		if err != nil || outcome.Status != state.Absent || !outcome.Quiescent || outcome.NotStarted {
			t.Fatal("interrupted published payload was not recorded absent", err)
		}
		if err := f.store.Resolve(ctx, claim, time.Now().UTC(), outcome); err != nil {
			t.Fatal(err)
		}
		journals = append(journals, journal)
		candidate := nativeCatalogExpiry(t, journal)
		if candidate.After(expiry) {
			expiry = candidate
		}
		if attempt == 1 {
			if err := owner.SweepExpiredCatalogs(ctx, expiry); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(journal, "payload", "catalog.json")); err != nil {
				t.Fatal("nonterminal retry data was erased")
			}
		}
	}
	inv, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range inv {
		if c.ID == "retention-failed" && (c.State != "failed" || c.Attempt != 3 || c.Reference != "") {
			t.Fatal("failure fixture did not reach terminal absence")
		}
	}
	if err := owner.SweepExpiredCatalogs(ctx, expiry); err != nil {
		t.Fatal("terminal recorded-absence cleanup", err)
	}
	for _, journal := range journals {
		if _, err := os.Lstat(filepath.Join(journal, "payload")); !os.IsNotExist(err) {
			t.Fatal("terminal attempt payload survived", err)
		}
		for _, name := range []string{"request", "result", "retired"} {
			if _, err := os.Stat(filepath.Join(journal, name)); err != nil {
				t.Fatal("terminal attempt evidence lost", name, err)
			}
		}
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	owner, err = native.Open(ctx, f.config)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Recover(ctx, inv); err != nil {
		t.Fatal("retired failed-attempt history did not recover", err)
	}
	t.Log("three actual native reads interrupted before Store success, durable absence/retries, nonterminal data retained, terminal failed attempts reclaimed with all request/result/retirement evidence and restart intact")
}
