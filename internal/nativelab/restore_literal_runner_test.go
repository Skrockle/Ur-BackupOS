//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"ur-backupos/internal/load"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func TestNativeRunnerLiteralRestoresAndHistoricalCompletion(t *testing.T) {
	for _, mode := range []string{"queue", "reconcile-completion"} {
		t.Run(mode, func(t *testing.T) { nativeRunnerLiteralRestore(t, mode) })
	}
}
func nativeRunnerLiteralRestore(t *testing.T, mode string) {
	f := sourceAdapterFixtureOptions(t, false, true, true, true)
	ctx := context.Background()
	source := f.config.Bindings[0].SourcePath
	for _, dir := range []string{"pick[1]*?", "pick11xx", "empty-directory"} {
		if err := os.Mkdir(filepath.Join(source, dir), 0750); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"pick[1]*?/data": "selected nested bytes", "pick11xx/data": "unselected similar name", "!literal[1]*?.txt": "selected literal bytes", "!literal11xx.txt": "unselected similar literal"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(content), 0640); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Setxattr(source, "user.urbackupos-root", []byte("synthetic-literal-root"), 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(source, 0755); err != nil {
		t.Fatal(err)
	}
	original, err := manifest(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.Enqueue(ctx, state.Job{ID: "literal-point", PolicyID: "lab-daily"}); err != nil {
		t.Fatal(err)
	}
	stop := runQualifiedNativeRunner(t, f.store, f.adapter)
	awaitNativeJob(t, f.store, "literal-point", "succeeded")
	stop()
	inventory, err := f.store.Inventory(ctx)
	if err != nil || len(inventory) != 1 {
		t.Fatal("native point unavailable", err)
	}
	point := inventory[0]
	if err := f.adapter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, filepath.Join(f.lab.root, "literal-original-unavailable")); err != nil {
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
	destination := cfg.RestoreDestinations[0]
	selections := map[string][]string{"b-selected": {"!literal[1]*?.txt", "-Übersicht 空.txt", "hardlink.txt", "pick[1]*?", "symlink.txt"}}
	if mode == "queue" {
		selections["c-empty-directory"] = []string{"empty-directory"}
		selections["d-symlink-only"] = []string{"symlink.txt"}
	}
	create := func(id string, paths []string, d restorebinding.Binding) {
		r := state.RestoreRequest{ID: id, PolicyID: "lab-daily", PointJobID: point.ID, PointReference: point.Reference, DestinationID: d.ID(), Paths: paths}
		if err := store.CreateRestoreRequest(ctx, state.LocalVaultCaller(), r, d); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "queue" {
		create("a-missing", []string{"missing[1]*?"}, destination)
		if err := store.Enqueue(ctx, state.Job{ID: "y-legacy", PolicyID: "lab-daily", Kind: "restore"}); err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(f.lab.root, "literal-foreign-parent")
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal(err)
		}
		profile := filepath.Join(f.lab.root, "literal-foreign-profile")
		if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: destination.ID(), PolicyID: destination.PolicyID(), SourceID: destination.SourceID(), RepositoryID: destination.RepositoryID(), Root: parent}}, []string{store.Directory()}); err != nil {
			t.Fatal(err)
		}
		registry, err := restorebinding.Open(profile, []string{store.Directory()})
		if err != nil {
			t.Fatal(err)
		}
		foreign, err := registry.Lookup(destination.ID(), destination.PolicyID())
		if err != nil {
			t.Fatal(err)
		}
		create("z-foreign", []string{"small/file-000.txt"}, foreign)
	}
	var ids []string
	for id := range selections {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		create(id, selections[id], destination)
	}
	var processBefore []byte
	var pendingExecution string
	if mode == "reconcile-completion" {
		inventory, err := store.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := owner.Recover(ctx, inventory); err != nil {
			t.Fatal(err)
		}
		c, err := store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, owner.ClaimScope())
		if err != nil || c.ID != "b-selected" {
			t.Fatal("literal manual precommit claim", err)
		}
		if err := owner.Execute(ctx, c); err != nil {
			t.Fatal("literal durable completion before Storecommit", err)
		}
		current, err := store.InspectClaim(ctx, c, time.Now().UTC())
		if err != nil || current.Reference != "" || current.State != "running" {
			t.Fatal("adapter committed Store itself", err)
		}
		pendingExecution = c.ExecutionID
		files, err := privatefs.ReadBundle(filepath.Join(cfg.RuntimeDirectory, "restore-target-"+c.ExecutionID, "process"), "restic-restore-process-v1", []string{"process.json"})
		if err != nil {
			t.Fatal(err)
		}
		processBefore = files["process.json"]
		if err := owner.Close(); err != nil {
			t.Fatal(err)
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
	stop = runQualifiedNativeRunner(t, store, owner)
	for _, id := range ids {
		awaitNativeJob(t, store, id, "succeeded")
	}
	if mode == "queue" {
		awaitNativeJob(t, store, "a-missing", "failed")
	}
	stop()
	inventory, err = store.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := destination.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	parentName := parent.Name()
	parent.Close()
	for _, job := range inventory {
		if paths, selected := selections[job.ID]; selected {
			if job.State != "succeeded" || job.Attempt != 1 || len(job.Reference) != 64 {
				t.Fatal("literal job did not commit exactly once", job)
			}
			want := map[string]fileProof{}
			for name, proof := range original {
				include := false
				for _, choice := range paths {
					if name == choice || strings.HasPrefix(name, choice+"/") {
						include = true
					}
					for ancestor := path.Dir(choice); ancestor != "."; ancestor = path.Dir(ancestor) {
						if name == ancestor {
							include = true
						}
					}
				}
				if include {
					want[name] = proof
				}
			}
			target := filepath.Join(parentName, "restore-"+job.ExecutionID)
			got, err := manifest(target)
			if err != nil || !reflect.DeepEqual(want, got) {
				t.Fatal("literal target differs from independent selected manifest", job.ID, err)
			}
			if job.ID == "b-selected" {
				var st unix.Stat_t
				if err := unix.Lstat(filepath.Join(target, "hardlink.txt"), &st); err != nil || st.Nlink != 1 {
					t.Fatal("unselected hardlink alias restored")
				}
			}
			if mode == "reconcile-completion" {
				if job.ExecutionID != pendingExecution {
					t.Fatal("historical selective restore reexecuted")
				}
				files, err := privatefs.ReadBundle(filepath.Join(cfg.RuntimeDirectory, "restore-target-"+job.ExecutionID, "process"), "restic-restore-process-v1", []string{"process.json"})
				if err != nil || !bytes.Equal(processBefore, files["process.json"]) {
					t.Fatal("historical process evidence rewritten", err)
				}
			}
		}
		if job.ID == "a-missing" {
			if job.State != "failed" || job.Attempt != 1 || job.Reference != "" {
				t.Fatal("missing selection did not fail permanently", job)
			}
			if _, err := os.Lstat(filepath.Join(parentName, "restore-"+job.ExecutionID)); !os.IsNotExist(err) {
				t.Fatal("missing selection created target box")
			}
			if _, err := os.Lstat(filepath.Join(cfg.RuntimeDirectory, "restore-target-"+job.ExecutionID)); !os.IsNotExist(err) {
				t.Fatal("missing selection created target journal")
			}
			if digest, err := store.RestoreRejectionDigest(ctx, job); err != nil || len(digest) != 64 {
				t.Fatal("missing selection has no bound ledger", err)
			}
		}
		if job.ID == "y-legacy" || job.ID == "z-foreign" {
			if job.State != "queued" || job.Attempt != 0 || job.ExecutionID != "" || job.Token != "" {
				t.Fatal("unsupported request consumed attempt", job)
			}
		}
	}
	power, err := store.PowerObservation(ctx, time.Now().UTC())
	if err != nil || power.Locks != 0 || power.Active != 0 || power.Reconciling != 0 {
		t.Fatal("literal completion retained locks", err)
	}
	if mode == "queue" {
		entries, err := os.ReadDir(filepath.Join(f.lab.root, "literal-foreign-parent"))
		if err != nil || len(entries) != 0 {
			t.Fatal("unsupported destination mutated", err)
		}
		if err := owner.Close(); err != nil {
			t.Fatal(err)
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
		inventory, err := store.Inventory(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := owner.Recover(ctx, inventory); err != nil {
			t.Fatal("mixed terminal rejection/selected targets did not recover", err)
		}
	}
	t.Log("actual common Runner backup -> original absent -> scoped literal-v2 queue -> native missing selection rejection or format-2 process/full metadata+contents/durable completion/atomic commit; independent selected inventory and partial hardlinks correct, historical execution retained, no extra target/locks:", mode)
}
