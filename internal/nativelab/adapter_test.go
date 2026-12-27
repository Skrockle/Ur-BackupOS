//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/jobs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

func awaitNativeJob(t *testing.T, s *state.Store, id, want string) {
	t.Helper()
	until := time.Now().Add(60 * time.Second)
	for time.Now().Before(until) {
		inventory, e := s.Inventory(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		for _, c := range inventory {
			if c.ID == id && c.State == want {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	inv, _ := s.Inventory(context.Background())
	for _, c := range inv {
		t.Log("job", c.ID, c.State, c.Attempt)
	}
	t.Fatal("native job did not reach", want)
}

type adapterFixture struct {
	lab     nativeLab
	store   *state.Store
	config  native.Config
	adapter *native.Adapter
}

func newAdapterFixture(t *testing.T, full bool) adapterFixture {
	t.Helper()
	l := newLab(t)
	ctx := context.Background()
	source := filepath.Join(l.root, "source")
	if full {
		generateDataset(t, source)
	} else {
		if e := os.WriteFile(filepath.Join(source, "file.txt"), bytes.Repeat([]byte("native-fixture\n"), 4096), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	l.run(t, 0, "init", "--repository-version", "2")
	var config struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(l.run(t, 0, "cat", "config"), &config) != nil || len(config.ID) != 64 {
		t.Fatal("native UUID unavailable")
	}
	raw, e := os.ReadFile(filepath.Join(l.repo, "config"))
	if e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256(raw)
	controller := filepath.Join(l.root, "controller")
	store, e := state.Initialize(ctx, controller)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	for _, e := range []error{store.CreateSource(ctx, state.Source{ID: "lab-source", Kind: "linux"}), store.CreateTarget(ctx, state.Target{ID: "lab-repo", Kind: "local"}), store.CreatePolicy(ctx, state.Policy{ID: "lab-daily", SourceID: "lab-source", TargetID: "lab-repo"})} {
		if e != nil {
			t.Fatal(e)
		}
	}
	key := filepath.Join(l.root, "vault-key")
	if e = secrets.InitializeIdentity(key); e != nil {
		t.Fatal(e)
	}
	if e = store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(key, "recipient.txt")); e != nil {
		t.Fatal(e)
	}
	password := state.VaultSecret{ID: "repository-password", SourceID: "lab-source", RepositoryID: "lab-repo", Purpose: "restic-password"}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), password, 0, bytes.TrimSpace(l.password)); e != nil {
		t.Fatal(e)
	}
	binding := native.Binding{PolicyID: "lab-daily", SourceID: "lab-source", RepositoryID: "lab-repo", NativeRepositoryID: config.ID, NativeConfigSHA256: hex.EncodeToString(digest[:]), SourcePath: source, RepositoryPath: l.repo, Password: state.VaultReference{ID: password.ID, Version: 1}}
	cfg := native.Config{Store: store, Binary: l.bin, RuntimeDirectory: filepath.Join(l.root, "native-runtime"), VaultIdentity: filepath.Join(key, "identity.txt"), Bindings: []native.Binding{binding}}
	adapter, e := native.Initialize(ctx, cfg)
	if e != nil {
		t.Fatal("adapter initialization", e)
	}
	t.Cleanup(func() { adapter.Close() })
	return adapterFixture{l, store, cfg, adapter}
}
func TestNativeAdapterUsesVaultClaimsAndDurableReceipt(t *testing.T) {
	f := newAdapterFixture(t, true)
	l, store, cfg, adapter := f.lab, f.store, f.config, f.adapter
	ctx := context.Background()
	source := filepath.Join(l.root, "source")
	controller := filepath.Join(l.root, "controller")
	var e error
	if e = store.Enqueue(ctx, state.Job{ID: "first-native", PolicyID: "lab-daily"}); e != nil {
		t.Fatal(e)
	}
	runner := jobs.Runner{Store: store, Adapter: adapter, Workers: 1, OperationTimeout: time.Hour, LeaseDuration: 2 * time.Second}
	running, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(running) }()
	awaitNativeJob(t, store, "first-native", "succeeded")
	inventory, e := store.Inventory(ctx)
	if e != nil || len(inventory) != 1 || len(inventory[0].Reference) != 64 || inventory[0].Attempt != 1 {
		t.Fatal("no durable native reference", e)
	}
	reference := inventory[0].Reference
	want, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	hidden := filepath.Join(l.root, "original-source-unavailable")
	if e = os.Rename(source, hidden); e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(l.root, "native-adapter-restore")
	if e = os.Mkdir(target, 0o700); e != nil {
		t.Fatal(e)
	}
	l.run(t, 0, "restore", reference+":"+source, "--target", target, "--verify", "--overwrite", "never")
	got, e := manifest(target)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatal("adapter backup restore differs")
	}
	if e = os.Rename(hidden, source); e != nil {
		t.Fatal(e)
	}
	cancel()
	if e = <-done; e != context.Canceled {
		t.Fatal("runner stop", e)
	}
	if e = adapter.Close(); e != nil {
		t.Fatal(e)
	}
	// A native point and protected receipt survive both executor and controller restart.
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	store, e = state.Open(ctx, controller)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	cfg.Store = store
	adapter, e = native.Open(ctx, cfg)
	if e != nil {
		t.Fatal("adapter reopen", e)
	}
	defer adapter.Close()
	inventory, e = store.Inventory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = adapter.Recover(ctx, inventory); e != nil {
		t.Fatal("native recovery", e)
	}
	if inventory[0].Reference != reference || inventory[0].State != "succeeded" {
		t.Fatal("restart lost committed result")
	}
	events, e := store.VaultAudit(ctx, state.LocalVaultCaller())
	if e != nil {
		t.Fatal(e)
	}
	released := 0
	for _, event := range events {
		if event.Action == "secret.released" && event.Accepted {
			released++
		}
	}
	if released < 3 {
		t.Fatal("native operations bypassed vault audit")
	}
	t.Logf("native job completed once, reference=%s, secret releases=%d, restore entries=%d; durable restart accepted", reference, released, len(got))
}

func (f adapterFixture) backup(t *testing.T, job string, finalize bool) (state.Claim, string) {
	t.Helper()
	ctx := context.Background()
	if e := f.store.Enqueue(ctx, state.Job{ID: job, PolicyID: "lab-daily"}); e != nil {
		t.Fatal(e)
	}
	inventory, e := f.store.Inventory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.adapter.Recover(ctx, inventory); e != nil {
		t.Fatal("recovery", e)
	}
	c, e := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	before, e := f.adapter.Inspect(ctx, c)
	if e != nil || before.Status != state.Absent || !before.Quiescent {
		t.Fatal("initial inspection", e)
	}
	if e = f.adapter.Execute(ctx, c); e != nil {
		t.Fatal("native execute", e)
	}
	after, e := f.adapter.Inspect(ctx, c)
	if e != nil || after.Status != state.Committed || !after.Quiescent || len(after.Reference) != 64 {
		t.Fatal("no confirmed result", e)
	}
	if finalize {
		if e = f.store.Resolve(ctx, c, time.Now().UTC(), after); e != nil {
			t.Fatal(e)
		}
	}
	return c, after.Reference
}
func TestNativeAdapterRejectsPartialSnapshotsAsSuccessfulJobs(t *testing.T) {
	f := newAdapterFixture(t, false)
	ctx := context.Background()
	denied := filepath.Join(f.lab.root, "source", "unreadable.txt")
	if e := os.WriteFile(denied, []byte("synthetic unreadable"), 0o000); e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(denied, 0o600)
	if e := f.store.Enqueue(ctx, state.Job{ID: "partial-native", PolicyID: "lab-daily"}); e != nil {
		t.Fatal(e)
	}
	runner := jobs.Runner{Store: f.store, Adapter: f.adapter, Workers: 1, OperationTimeout: time.Hour, LeaseDuration: 2 * time.Second}
	running, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runner.Run(running) }()
	awaitNativeJob(t, f.store, "partial-native", "failed")
	cancel()
	if e := <-done; e != context.Canceled {
		t.Fatal(e)
	}
	inventory, e := f.store.Inventory(ctx)
	if e != nil || len(inventory) != 1 || inventory[0].Reference != "" || inventory[0].Attempt != 3 {
		t.Fatal("partial point became healthy", e)
	}
	var points []json.RawMessage
	if json.Unmarshal(f.lab.run(t, 0, "snapshots"), &points) != nil || len(points) != 3 {
		t.Fatal("expected three retained rejected partial snapshots")
	}
	if e = f.adapter.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := native.Open(ctx, f.config)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	if e = reopened.Recover(ctx, inventory); e != nil {
		t.Fatal("known failed artifacts treated as foreign success", e)
	}
	t.Log("three native exit-3 snapshots retained, job failed after bounded retries, zero successful reference; rejected artifacts survive restart")
}
func TestNativeAdapterRecoversCommitBeforeControllerCompletion(t *testing.T) {
	f := newAdapterFixture(t, false)
	ctx := context.Background()
	_, reference := f.backup(t, "late-controller-commit", false)
	if e := f.adapter.Close(); e != nil {
		t.Fatal(e)
	}
	if e := f.store.Close(); e != nil {
		t.Fatal(e)
	}
	controller, e := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
	if e != nil {
		t.Fatal(e)
	}
	defer controller.Close()
	cfg := f.config
	cfg.Store = controller
	adapter, e := native.Open(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer adapter.Close()
	runner := jobs.Runner{Store: controller, Adapter: adapter, Workers: 1, OperationTimeout: time.Hour, LeaseDuration: 2 * time.Second}
	running, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runner.Run(running) }()
	awaitNativeJob(t, controller, "late-controller-commit", "succeeded")
	cancel()
	if e = <-done; e != context.Canceled {
		t.Fatal(e)
	}
	inventory, e := controller.Inventory(ctx)
	if e != nil || inventory[0].Reference != reference || inventory[0].Attempt != 1 {
		t.Fatal("reconciliation changed committed execution", e)
	}
	var points []json.RawMessage
	if json.Unmarshal(f.lab.run(t, 0, "snapshots"), &points) != nil || len(points) != 1 {
		t.Fatal("committed execution duplicated")
	}
	t.Log("native receipt existed before controller completion; restart reconciled exactly one point without re-execution")
}
func TestNativeAdapterBlocksOldControllerAndForeignPoints(t *testing.T) {
	for _, scenario := range []string{"old-controller", "foreign-point", "missing-receipt"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAdapterFixture(t, false)
			ctx := context.Background()
			old := filepath.Join(f.lab.root, "before-job")
			if scenario == "old-controller" {
				if e := f.store.Backup(ctx, old); e != nil {
					t.Fatal(e)
				}
			}
			claim, _ := f.backup(t, "known-native", true)
			if e := f.adapter.Close(); e != nil {
				t.Fatal(e)
			}
			cfg := f.config
			store := f.store
			if scenario == "old-controller" {
				if e := store.Close(); e != nil {
					t.Fatal(e)
				}
				var e error
				store, e = state.Open(ctx, old)
				if e != nil {
					t.Fatal(e)
				}
				defer store.Close()
				cfg.Store = store
			} else if scenario == "foreign-point" {
				f.lab.run(t, 0, "backup", "--host", "unmanaged-source", "--tag", "unmanaged", "--", filepath.Join(f.lab.root, "source"))
			} else {
				path := filepath.Join(cfg.RuntimeDirectory, "operations", claim.ExecutionID, "result")
				if e := os.Rename(path, path+"-unavailable"); e != nil {
					t.Fatal(e)
				}
				defer os.Rename(path+"-unavailable", path)
			}
			adapter, e := native.Open(ctx, cfg)
			if e != nil {
				t.Fatal("open should retain evidence for recovery check", e)
			}
			defer adapter.Close()
			inventory, e := store.Inventory(ctx)
			if e != nil {
				t.Fatal(e)
			}
			eventsBefore, e := store.VaultAudit(ctx, state.LocalVaultCaller())
			if e != nil {
				t.Fatal(e)
			}
			if e = adapter.Recover(ctx, inventory); e == nil {
				t.Fatal("unsafe native startup accepted")
			}
			eventsAfter, e := store.VaultAudit(ctx, state.LocalVaultCaller())
			if e != nil || len(eventsBefore) != len(eventsAfter) {
				t.Fatal("startup inventory released a secret", e)
			}
			t.Log("startup blocked without secret release:", scenario)
		})
	}
}
func TestNativeAdapterRejectsWrongUUIDAndUntrustedBinary(t *testing.T) {
	for _, scenario := range []string{"uuid", "binary", "source-state-overlap", "source-key-overlap"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAdapterFixture(t, false)
			ctx := context.Background()
			if e := f.adapter.Close(); e != nil {
				t.Fatal(e)
			}
			cfg := f.config
			cfg.RuntimeDirectory = filepath.Join(f.lab.root, "new-runtime")
			switch scenario {
			case "uuid":
				cfg.Bindings = append([]native.Binding(nil), cfg.Bindings...)
				cfg.Bindings[0].NativeRepositoryID = strings.Repeat("0", 64)
			case "binary":
				cfg.Binary = filepath.Join(f.lab.root, "untrusted-engine")
				if e := os.WriteFile(cfg.Binary, []byte("not a trusted engine"), 0o700); e != nil {
					t.Fatal(e)
				}
			case "source-state-overlap":
				cfg.Bindings = append([]native.Binding(nil), cfg.Bindings...)
				cfg.Bindings[0].SourcePath = f.store.Directory()
			case "source-key-overlap":
				cfg.Bindings = append([]native.Binding(nil), cfg.Bindings...)
				cfg.Bindings[0].SourcePath = filepath.Dir(cfg.VaultIdentity)
			}
			adapter, e := native.Initialize(ctx, cfg)
			if scenario != "uuid" {
				if e == nil {
					adapter.Close()
					t.Fatal("unsafe binding initialized")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			defer adapter.Close()
			if e = f.store.Enqueue(ctx, state.Job{ID: "wrong-uuid", PolicyID: "lab-daily"}); e != nil {
				t.Fatal(e)
			}
			inventory, _ := f.store.Inventory(ctx)
			if e = adapter.Recover(ctx, inventory); e != nil {
				t.Fatal(e)
			}
			claim, e := f.store.ClaimNext(ctx, time.Now(), 1, time.Minute)
			if e != nil {
				t.Fatal(e)
			}
			outcome, e := adapter.Inspect(ctx, claim)
			if e == nil || outcome.Status != state.Unknown || outcome.Quiescent {
				t.Fatal("wrong native UUID authorized", e)
			}
			if len(f.lab.run(t, 0, "snapshots")) == 0 {
				t.Fatal("native inventory unavailable")
			}
		})
	}
}

// Two native repositories share one controller, Vault, worker limit and startup
// barrier. Both completions must come from native receipts, then real restores.
func TestNativeRouterTwoAdaptersShareRunnerAndRestore(t *testing.T) {
	f := newAdapterFixture(t, false)
	l := newLab(t)
	ctx := context.Background()
	source := filepath.Join(l.root, "source")
	if err := os.WriteFile(filepath.Join(source, "second.txt"), bytes.Repeat([]byte("second synthetic source\n"), 1024), 0o600); err != nil {
		t.Fatal(err)
	}
	l.run(t, 0, "init", "--repository-version", "2")
	var repository struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(l.run(t, 0, "cat", "config"), &repository); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(l.repo, "config"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	for _, err := range []error{
		f.store.CreateSource(ctx, state.Source{ID: "second-source", Kind: "linux"}),
		f.store.CreateTarget(ctx, state.Target{ID: "second-repo", Kind: "local"}),
		f.store.CreatePolicy(ctx, state.Policy{ID: "second-policy", SourceID: "second-source", TargetID: "second-repo"}),
		f.store.CreatePolicy(ctx, state.Policy{ID: "unsupported-policy", SourceID: "second-source", TargetID: "second-repo"}),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "second-password", SourceID: "second-source", RepositoryID: "second-repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(l.password)),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	secondConfig := native.Config{Store: f.store, Binary: l.bin, RuntimeDirectory: filepath.Join(l.root, "router-runtime"), VaultIdentity: f.config.VaultIdentity, Bindings: []native.Binding{{PolicyID: "second-policy", SourceID: "second-source", RepositoryID: "second-repo", NativeRepositoryID: repository.ID, NativeConfigSHA256: hex.EncodeToString(digest[:]), SourcePath: source, RepositoryPath: l.repo, Password: state.VaultReference{ID: "second-password", Version: 1}}}}
	second, err := native.Initialize(ctx, secondConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { second.Close() })
	router, err := jobs.NewRouter(f.adapter, second)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range []state.Job{{ID: "first-routed", PolicyID: "lab-daily"}, {ID: "second-routed", PolicyID: "second-policy"}, {ID: "unsupported-routed", PolicyID: "unsupported-policy"}} {
		if err = f.store.Enqueue(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	runner := jobs.Runner{Store: f.store, Adapter: router, Workers: 2, OperationTimeout: time.Minute, LeaseDuration: 2 * time.Second}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(runCtx) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != context.Canceled {
				t.Error("runner shutdown", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("runner did not stop")
		}
	}
	t.Cleanup(stop)
	awaitNativeJob(t, f.store, "first-routed", "succeeded")
	awaitNativeJob(t, f.store, "second-routed", "succeeded")
	inventory, err := f.store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range inventory {
		if c.ID == "unsupported-routed" {
			if c.Attempt != 0 || c.State != "queued" {
				t.Fatal("unsupported job claimed")
			}
			continue
		}
		selected := f.lab
		if c.ID == "second-routed" {
			selected = l
		}
		original := filepath.Join(selected.root, "source")
		want, err := manifest(original)
		if err != nil {
			t.Fatal(err)
		}
		hidden := filepath.Join(selected.root, "original-unavailable")
		if err = os.Rename(original, hidden); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(selected.root, "routed-restore")
		if err = os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		selected.run(t, 0, "restore", c.Reference+":"+original, "--target", target, "--verify", "--overwrite", "never")
		got, err := manifest(target)
		if err != nil || !reflect.DeepEqual(want, got) {
			t.Fatal("routed restore mismatch", err)
		}
		if err = os.Rename(hidden, original); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: native receipt, isolated restore and %d manifest entries verified", c.ID, len(got))
	}
	stop()
	if err = f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err = second.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := state.Open(ctx, filepath.Join(f.lab.root, "controller"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	firstConfig := f.config
	firstConfig.Store = reopened
	secondConfig.Store = reopened
	firstAgain, err := native.Open(ctx, firstConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer firstAgain.Close()
	secondAgain, err := native.Open(ctx, secondConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer secondAgain.Close()
	again, err := jobs.NewRouter(firstAgain, secondAgain)
	if err != nil {
		t.Fatal(err)
	}
	afterRestart, err := reopened.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = again.Recover(ctx, afterRestart); err != nil {
		t.Fatal("routed native recovery", err)
	}
	if !reflect.DeepEqual(inventory, afterRestart) {
		t.Fatal("restart changed completed or unsupported jobs")
	}
	t.Log("both native inventories accepted after controller and adapter restart; completed references and untouched queue preserved")

}

func TestNativeAdmissionMigrationPreservesCommittedRestore(t *testing.T) {
	for _, version := range []int{9, 12} {
		t.Run(fmt.Sprintf("schema-%d", version), func(t *testing.T) { nativeAdmissionMigrationRestore(t, version) })
	}
}
func nativeAdmissionMigrationRestore(t *testing.T, version int) {
	f := newAdapterFixture(t, false)
	ctx := context.Background()
	_, reference := f.backup(t, "before-admission-upgrade", true)
	source := f.config.Bindings[0].SourcePath
	want, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Close(); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(f.lab.root, "controller")
	nativeHistoricalJobSchema(t, directory, version)
	if err = state.Migrate(ctx, directory, filepath.Join(f.lab.root, "before-schema-ten")); err != nil {
		t.Fatal(err)
	}
	controller, err := state.Open(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	inventory, err := controller.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].Reference != reference || inventory[0].State != "succeeded" || inventory[0].StartBeforeKnown != (version == 12) {
		t.Fatal("migration changed point or invented historical admission", err)
	}
	cfg := f.config
	cfg.Store = controller
	adapter, err := native.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	if err = adapter.Recover(ctx, inventory); err != nil {
		t.Fatal("migrated native inventory rejected", err)
	}
	if err = os.Rename(source, filepath.Join(f.lab.root, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.lab.root, "migrated-restore")
	f.lab.run(t, 0, "restore", reference+":"+source, "--target", target, "--verify", "--overwrite", "never")
	got, err := manifest(target)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("native restore changed after admission migration", err)
	}
	t.Logf("actual native point, explicit schema-%d to %d migration with before-copy, preserved historical start binding, protected inventory and isolated manifest restore passed", version, state.SchemaVersion)
}

// nativeHistoricalJobSchema changes only this closed, test-created controller.
// Preserve actual native point metadata; never bypass product schema checking.
func nativeHistoricalJobSchema(t *testing.T, directory string, version int) {
	t.Helper()
	old, err := sql.Open("sqlite", filepath.Join(directory, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	old.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA foreign_keys=ON", "PRAGMA temp_store=MEMORY"} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"SELECT count(*) FROM catalog_requests", "SELECT count(*) FROM job_runs WHERE kind='catalog'", "SELECT count(*) FROM restore_requests", "SELECT count(*) FROM restore_rejections", "SELECT count(*) FROM vault_events WHERE action IN ('catalog.requested','restore.requested')"} {
		var count int
		if old.QueryRow(q).Scan(&count) != nil || count != 0 {
			t.Fatal("cannot discard real catalog/restore metadata")
		}
	}
	names := []string{"job_runs", "job_locks", "pool_jobs", "execution_admissions", "restore_requests", "restore_rejections"}
	definitions := map[string]string{}
	for _, name := range append(append([]string{}, names...), "vault_events") {
		var ddl string
		if err := old.QueryRow("SELECT sql FROM sqlite_schema WHERE name=?", name).Scan(&ddl); err != nil {
			t.Fatal(err)
		}
		definitions[name] = ddl
	}
	if !strings.Contains(definitions["job_runs"], ",'catalog'") || !strings.Contains(definitions["vault_events"], "'catalog.requested',") {
		t.Fatal("current catalog schema missing")
	}
	definitions["job_runs"] = strings.Replace(definitions["job_runs"], ",'catalog'", "", 1)
	definitions["vault_events"] = strings.Replace(definitions["vault_events"], "'catalog.requested',", "", 1)
	// Schema 14 added identity.denied to the change-ledger catalog; the
	// reconstructed historical schemas 9 and 12 predate it.
	definitions["vault_events"] = strings.Replace(definitions["vault_events"], ",'identity.denied'", "", 1)
	definitions["vault_events"] = strings.Replace(definitions["vault_events"], ",'retention.pinned','retention.unpinned'", "", 1)
	// Schema 16 added retention.requested and the prune request table; the
	// reconstructed historical schemas 9 and 12 predate both.
	definitions["vault_events"] = strings.Replace(definitions["vault_events"], ",'retention.requested'", "", 1)
	// Schema 22 added the events for changes to the system itself.
	definitions["vault_events"] = strings.Replace(definitions["vault_events"], ",'system.requested','system.completed'", "", 1)
	if version == 9 {
		definitions["vault_events"] = strings.Replace(definitions["vault_events"], "'restore.requested',", "", 1)
	}
	tx, err := old.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, name := range append(append([]string{}, names...), "vault_events") {
		if _, err := tx.Exec("CREATE TEMP TABLE native_before_" + name + " AS SELECT * FROM " + name); err != nil {
			t.Fatal(err)
		}
	}
	// Schema 18 added the qualified per-policy file selection; the
	// reconstructed historical schemas 9 and 12 predate it.
	for _, extra := range []string{"identity_denial_groups", "db_backups", "catalog_requests", "retention_pins", "prune_requests", "policy_selection", "job_times", "job_failures", "restore_abandons", "console_accounts", "backup_stats"} {
		if _, err := tx.Exec("DROP TABLE " + extra); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names[1:] {
		if _, err := tx.Exec("DROP TABLE " + name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec("DROP TABLE job_runs"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("DROP TABLE vault_events"); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(append([]string{}, names...), "vault_events") {
		if version == 9 && (name == "execution_admissions" || name == "restore_requests" || name == "restore_rejections") {
			continue
		}
		if _, err := tx.Exec(definitions[name]); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("INSERT INTO " + name + " SELECT * FROM temp.native_before_" + name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", version)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
