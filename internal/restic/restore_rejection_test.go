package restic

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

func TestRestoreRejectionRecordRequiresEveryBoundField(t *testing.T) {
	r := restoreRejectionRecord{1, strings.Repeat("a", 32), "restore", "policy", strings.Repeat("b", 32), 1, strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64), strings.Repeat("f", 64), strings.Repeat("1", 64), "selection-not-restorable"}
	raw, _ := json.Marshal(r)
	if got, err := decodeRestoreRejection(raw); err != nil || got != r {
		t.Fatal("valid rejection record rejected", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for key := range fields {
		t.Run(key, func(t *testing.T) {
			copy := map[string]json.RawMessage{}
			for name, value := range fields {
				copy[name] = value
			}
			delete(copy, key)
			missing, _ := json.Marshal(copy)
			if _, err := decodeRestoreRejection(missing); err == nil {
				t.Fatal("missing field accepted")
			}
			copy[key] = json.RawMessage("null")
			null, _ := json.Marshal(copy)
			if _, err := decodeRestoreRejection(null); err == nil {
				t.Fatal("null field accepted")
			}
		})
	}
	for _, change := range []func(*restoreRejectionRecord){func(r *restoreRejectionRecord) { r.Format = 2 }, func(r *restoreRejectionRecord) { r.Attempt = 0 }, func(r *restoreRejectionRecord) { r.Attempt = 4 }, func(r *restoreRejectionRecord) { r.Reason = "native-exit-zero" }, func(r *restoreRejectionRecord) { r.CatalogDigest = "invalid" }, func(r *restoreRejectionRecord) { r.JobID = "../outside" }} {
		bad := r
		change(&bad)
		data, _ := json.Marshal(bad)
		if _, err := decodeRestoreRejection(data); err == nil {
			t.Fatal("invalid bound record accepted")
		}
	}
	if _, err := decodeRestoreRejection(append(raw[:len(raw)-1], []byte(`,"format":1}`)...)); err == nil {
		t.Fatal("duplicate field accepted")
	}
}

func TestRestoreSelectionPreflightRequiresPrivateProfile(t *testing.T) {
	if _, err := (&Adapter{}).PreflightRestoreSelection(context.Background(), state.Claim{}, restorebinding.Binding{}); err == nil {
		t.Fatal("unconfigured adapter accepted selection preflight")
	}
}

func TestRestoreRejectionRecoveryScopesGlobalLedgerAndRefusesMissingOwnedJournal(t *testing.T) {
	cfg, _, _ := destinationFixture(t)
	if err := os.Mkdir(cfg.RuntimeDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, err := range []error{cfg.Store.CreateSource(ctx, state.Source{ID: "foreign-source", Kind: "linux"}), cfg.Store.CreateTarget(ctx, state.Target{ID: "foreign-repo", Kind: "local"}), cfg.Store.CreatePolicy(ctx, state.Policy{ID: "foreign-policy", SourceID: "foreign-source", TargetID: "foreign-repo"}), cfg.Store.Enqueue(ctx, state.Job{ID: "foreign-refusal", PolicyID: "foreign-policy", Kind: "restore"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	c, err := cfg.Store.ClaimNext(ctx, now, 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Store.Resolve(ctx, c, now, state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	a := &Adapter{config: cfg, bindings: map[string]Binding{"own-policy": {PolicyID: "own-policy"}}}
	if proofs, err := a.recoverRestoreRejections(ctx, map[string]state.Claim{}, nil); err != nil || len(proofs) != 0 {
		t.Fatal("foreign ledger adopted or blocked unrelated owner", err)
	}
	a.bindings["foreign-policy"] = Binding{PolicyID: "foreign-policy"}
	if _, err := a.recoverRestoreRejections(ctx, map[string]state.Claim{c.ID: c}, nil); err == nil {
		t.Fatal("owned terminal ledger without journal accepted")
	}
}
