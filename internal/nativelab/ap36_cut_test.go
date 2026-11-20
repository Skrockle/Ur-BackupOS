//go:build linux && amd64

package nativelab

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

type ap36CutRecord struct {
	Boot, Phase, Root, Repo, Ref string
	Config                       native.Config
}

func ap36CutBoot(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil || len(strings.TrimSpace(string(b))) != 36 {
		t.Fatal("guest boot identity missing")
	}
	return strings.TrimSpace(string(b))
}

func ap36CutPrivate(t *testing.T, path string) []byte {
	t.Helper()
	b, err := privatefs.ReadPrivate(path, 64<<10)
	if err != nil {
		t.Fatal("private cut artifact unavailable")
	}
	return b
}

func ap36HoldBoundary(t *testing.T, f adapterFixture, phase, repo, ref, dir string) {
	t.Helper()
	if os.Getenv("URBACKUPOS_AP36_CUT_PHASE") != phase || filepath.Dir(f.lab.root) != dir {
		t.Fatal("cut phase or parent not selected")
	}
	cfg := f.config
	cfg.Store = nil
	record := ap36CutRecord{Boot: ap36CutBoot(t), Phase: phase, Root: f.lab.root, Repo: repo, Ref: ref, Config: cfg}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal("cut record encoding")
	}
	pass, err := secrets.Seal(f.lab.password, strings.TrimSpace(string(ap36CutPrivate(t, filepath.Join(filepath.Dir(cfg.VaultIdentity), "recipient.txt")))))
	if err != nil {
		t.Fatal("cut password sealing")
	}
	if err = privatefs.CreateBundle(filepath.Join(dir, "cut-checkpoint"), "ap36-cut-v1", map[string][]byte{"record.json": data, "password.age": pass}); err != nil {
		t.Fatal("cut checkpoint durability not confirmed", err)
	}
	t.Logf("AP36_CUT_READY phase=%s boot=%s snapshot=%s", phase, record.Boot, ref)
	// Never progress the job while waiting for the external operator. Timeout is
	// a failed attempt, not a successful test or permission to continue.
	<-time.After(15 * time.Minute)
	t.Fatal("operator did not interrupt the armed guest within the window")
}

func TestAP36NativeS3ResumeAfterCut(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_AP36_CUT_RESUME")
	if dir == "" {
		t.Skip("explicit cut resume not selected")
	}
	env := newS3AdapterlaufEnv(t)
	bundle, err := privatefs.ReadBundle(filepath.Join(dir, "cut-checkpoint"), "ap36-cut-v1", []string{"record.json", "password.age"})
	if err != nil {
		t.Fatal("cut checkpoint unavailable", err)
	}
	var r ap36CutRecord
	if json.Unmarshal(bundle["record.json"], &r) != nil || r.Config.Store != nil || filepath.Dir(r.Root) != dir || !strings.HasPrefix(filepath.Base(r.Root), "restic-") || len(r.Ref) != 64 || len(r.Config.Bindings) != 1 || (r.Phase != "before-job-commit" && r.Phase != "after-job-commit") {
		t.Fatal("cut record rejected")
	}
	if ap36CutBoot(t) == r.Boot {
		t.Fatal("refusing resume within the same guest boot")
	}
	b := r.Config.Bindings[0]
	if env.endpoint != "https://127.0.0.1:9112" || env.endpoint != b.Endpoint || env.bucket != b.Bucket || !strings.HasPrefix(env.bucket, "ap36-jobboundary-") || env.caPath != b.CACertPath || r.Config.Binary != os.Getenv("URBACKUPOS_NATIVE_RESTIC_BIN") || r.Config.RuntimeDirectory != filepath.Join(r.Root, "native-runtime") || r.Config.VaultIdentity != filepath.Join(r.Root, "vault-key", "identity.txt") || b.SourcePath != filepath.Join(r.Root, "source") || r.Repo != "s3:"+strings.TrimPrefix(env.endpoint, "https://")+"/"+env.bucket+"/"+b.Prefix {
		t.Fatal("cut record does not bind selected lab fixture")
	}
	secret, err := secrets.Unseal(bundle["password.age"], strings.TrimSpace(string(ap36CutPrivate(t, r.Config.VaultIdentity))))
	if err != nil {
		t.Fatal("cut password unavailable")
	}
	defer clear(secret)
	store, err := state.Open(context.Background(), filepath.Join(r.Root, "controller"))
	if err != nil {
		t.Fatal("pre-reconcile controller unavailable", err)
	}
	rows, err := store.Inventory(context.Background())
	closeErr := store.Close()
	if err != nil || closeErr != nil || len(rows) != 1 || rows[0].Attempt != 1 {
		t.Fatal("pre-reconcile job inventory unavailable")
	}
	if r.Phase == "before-job-commit" {
		if rows[0].State != "reconciling" || rows[0].Reference != "" {
			t.Fatal("cut before job commit yielded false success")
		}
	} else if rows[0].State != "succeeded" || rows[0].Reference != r.Ref {
		t.Fatal("cut after job commit lost its reference")
	}
	t.Logf("AP36_BOOT_CHANGED phase=%s before=%s after=%s snapshot=%s", r.Phase, r.Boot, ap36CutBoot(t), r.Ref)
	verifyAP36Reopen(t, adapterFixture{lab: nativeLab{root: r.Root, bin: r.Config.Binary, password: secret}, config: r.Config}, env, r.Repo, r.Ref)
}
