//go:build linux && amd64

package nativelab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

func TestNativeSourceIndependentReopenRejectsUnavailableBackupBeforeSecret(t *testing.T) {
	for _, mode := range []string{"missing", "replacement", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			f := newSourceAdapterFixture(t, false)
			ctx := context.Background()
			source := f.config.Bindings[0].SourcePath
			original := filepath.Join(f.lab.root, "original-source-retained")
			if err := f.adapter.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(source, original); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "replacement":
				if err := os.Mkdir(source, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(source, "never-back-up-replacement"), []byte("synthetic replacement"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(f.store.Directory(), source); err != nil {
					t.Fatal(err)
				}
			}
			owner, err := native.Open(ctx, f.config)
			if err != nil {
				t.Fatal("metadata reopening required live original source", err)
			}
			defer owner.Close()
			inventory, err := f.store.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := owner.Recover(ctx, inventory); err != nil {
				t.Fatal("existing empty repository inventory required source", err)
			}
			if err := f.store.Enqueue(ctx, state.Job{ID: "source-after-reopen", PolicyID: "lab-daily"}); err != nil {
				t.Fatal(err)
			}
			claim, err := f.store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			before, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
			if err != nil {
				t.Fatal(err)
			}
			if err := owner.Execute(ctx, claim); !errors.Is(err, native.ErrUnavailable) {
				t.Fatal("unavailable/replaced source backup not refused", err)
			}
			after, err := f.store.VaultAudit(ctx, state.LocalVaultCaller())
			if err != nil || len(before) != len(after) {
				t.Fatal("unavailable source execution released secret", err)
			}
			entries, err := os.ReadDir(filepath.Join(f.config.RuntimeDirectory, "operations"))
			if err != nil || len(entries) != 0 {
				t.Fatal("unavailable source execution created launch journal", err)
			}
			if points := f.lab.snapshots(t); len(points) != 0 {
				t.Fatal("replacement source produced snapshot")
			}
			switch mode {
			case "replacement":
				if err := os.Remove(filepath.Join(source, "never-back-up-replacement")); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(source); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Remove(source); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Rename(original, source); err != nil {
				t.Fatal(err)
			}
			if err := owner.Execute(ctx, claim); err != nil {
				t.Fatal("exact original source did not regain qualified backup capability", err)
			}
			outcome, err := owner.Inspect(ctx, claim)
			if err != nil || outcome.Status != state.Committed || !outcome.Quiescent {
				t.Fatal("returned original source did not complete normally", err)
			}
			if err := f.store.Resolve(ctx, claim, time.Now().UTC(), outcome); err != nil {
				t.Fatal(err)
			}
			current, err := f.store.Inventory(ctx)
			if err != nil || len(current) != 1 || current[0].State != "succeeded" || len(current[0].Reference) != 64 {
				t.Fatal("returned original source completion missing", err)
			}
			t.Log("runtime reopened with " + mode + " source, direct backup refused before secret/start journal/snapshot; same original directory returned, existing claim completed through common Vault/pinned source owner/native receipt")
		})
	}
}
