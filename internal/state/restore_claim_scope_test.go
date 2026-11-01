package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/load"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/testsupport"
)

func TestRestoreCapabilitiesLeaveUnsupportedIntentsUnclaimed(t *testing.T) {
	s, _, request, b := restoreRequestFixture(t)
	defer s.Close()
	ctx := context.Background()
	request.ID = "a-selective"
	request.Paths = []string{"docs"}
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), request, b); err != nil {
		t.Fatal(err)
	}
	if err := s.Enqueue(ctx, Job{ID: "b-legacy", PolicyID: request.PolicyID, Kind: "restore"}); err != nil {
		t.Fatal(err)
	}
	base := testsupport.TempDir(t)
	root := filepath.Join(base, "foreign-root")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "foreign-profile")
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: b.ID(), PolicyID: b.PolicyID(), SourceID: b.SourceID(), RepositoryID: b.RepositoryID(), Root: root}}, []string{s.Directory()}); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, []string{s.Directory()})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := registry.Lookup(b.ID(), b.PolicyID())
	if err != nil {
		t.Fatal(err)
	}
	request.ID = "c-foreign"
	request.Paths = []string{"."}
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), request, foreign); err != nil {
		t.Fatal(err)
	}
	request.ID = "z-supported"
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), request, b); err != nil {
		t.Fatal(err)
	}
	scope := ClaimScope{PolicyIDs: []string{b.PolicyID()}, Kinds: []string{"restore"}, Restores: []RestoreClaimCapability{{PolicyID: b.PolicyID(), DestinationID: b.ID(), DestinationDigest: b.Fingerprint(), Selection: RestoreWholeRoot}}}
	now := time.Now().UTC()
	claim, err := s.ClaimNextObservedScoped(ctx, now, 1, time.Minute, load.Sample{}, scope)
	if err != nil || claim.ID != "z-supported" {
		t.Fatal("scope claimed unsupported intent", claim.ID, err)
	}
	if err := s.Resolve(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: "restore-result", Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimNextObservedScoped(ctx, now, 1, time.Minute, load.Sample{}, scope); !errors.Is(err, ErrNoJob) {
		t.Fatal("unsupported queue consumed", err)
	}
	inventory, err := s.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range inventory {
		if job.ID == "a-selective" || job.ID == "b-legacy" || job.ID == "c-foreign" {
			if job.State != "queued" || job.Attempt != 0 || job.ExecutionID != "" || job.Token != "" || job.Reference != "" {
				t.Fatal("unsupported intent changed", job.ID)
			}
		}
	}
	power, err := s.PowerObservation(ctx, now)
	if err != nil || power.Locks != 0 {
		t.Fatal("unsupported work retained a new lock", err)
	}
	legacy := ClaimScope{PolicyIDs: scope.PolicyIDs, Kinds: []string{"restore"}}
	claim, err = s.ClaimNextObservedScoped(ctx, now, 1, time.Minute, load.Sample{}, legacy)
	if err != nil || claim.ID != "a-selective" {
		t.Fatal("legacy trusted scope semantics changed", err)
	}
}

func TestLiteralRestoreCapabilityClaimsCanonicalSelectionOnlyAtPinnedDestination(t *testing.T) {
	s, _, request, b := restoreRequestFixture(t)
	ctx := context.Background()
	request.ID = "selected"
	request.Paths = []string{"docs/file"}
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), request, b); err != nil {
		t.Fatal(err)
	}
	scope := ClaimScope{PolicyIDs: []string{b.PolicyID()}, Kinds: []string{"restore"}, Restores: []RestoreClaimCapability{{PolicyID: b.PolicyID(), DestinationID: b.ID(), DestinationDigest: b.Fingerprint(), Selection: RestoreLiteralV2}}}
	wrong := scope.Clone()
	wrong.Restores[0].DestinationDigest = strings.Repeat("f", 64)
	if _, err := s.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, wrong); !errors.Is(err, ErrNoJob) {
		t.Fatal("literal capability crossed destination pin", err)
	}
	c, err := s.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, scope)
	if err != nil || c.ID != request.ID || c.Attempt != 1 {
		t.Fatal("literal capability did not claim selection", err)
	}
}
func TestRestoreCapabilitiesValidateAndCloneFiniteAuthority(t *testing.T) {
	good := ClaimScope{PolicyIDs: []string{"daily"}, Kinds: []string{"backup", "restore"}, Restores: []RestoreClaimCapability{{PolicyID: "daily", DestinationID: "destination", DestinationDigest: strings.Repeat("a", 64), Selection: RestoreWholeRoot}}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"no-restore-kind", "foreign-policy", "missing-policy", "empty-digest", "unknown-selection", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			changed := good.Clone()
			switch mode {
			case "no-restore-kind":
				changed.Kinds = []string{"backup"}
			case "foreign-policy":
				changed.Restores[0].PolicyID = "foreign"
			case "missing-policy":
				changed.PolicyIDs = append(changed.PolicyIDs, "weekly")
			case "empty-digest":
				changed.Restores[0].DestinationDigest = ""
			case "unknown-selection":
				changed.Restores[0].Selection = "shell"
			case "duplicate":
				changed.Restores = append(changed.Restores, changed.Restores[0])
			}
			if changed.Validate() == nil {
				t.Fatal("ambiguous restore scope accepted")
			}
		})
	}
	copy := good.Clone()
	copy.PolicyIDs[0] = "other"
	copy.Kinds[0] = "prune"
	copy.Restores[0].DestinationDigest = strings.Repeat("b", 64)
	if good.PolicyIDs[0] != "daily" || good.Kinds[0] != "backup" || good.Restores[0].DestinationDigest != strings.Repeat("a", 64) {
		t.Fatal("caller changed retained capabilities")
	}
}

func TestRestrictedRestoreScopeDoesNotHideCorruptStoredIntent(t *testing.T) {
	s, _, request, b := restoreRequestFixture(t)
	defer s.Close()
	ctx := context.Background()
	request.Paths = []string{"."}
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), request, b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE restore_requests SET selection=? WHERE job_id=?", []byte(`[]`), request.ID); err != nil {
		t.Fatal(err)
	}
	scope := ClaimScope{PolicyIDs: []string{b.PolicyID()}, Kinds: []string{"restore"}, Restores: []RestoreClaimCapability{{PolicyID: b.PolicyID(), DestinationID: b.ID(), DestinationDigest: b.Fingerprint(), Selection: RestoreWholeRoot}}}
	if _, err := s.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, scope); err == nil || errors.Is(err, ErrNoJob) {
		t.Fatal("corrupt durable request treated as ordinary unsupported work", err)
	}
	var status, token string
	var attempt, locks int
	if err := s.db.QueryRow("SELECT state,attempt,claim_token FROM job_runs WHERE job_id=?", request.ID).Scan(&status, &attempt, &token); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks); err != nil {
		t.Fatal(err)
	}
	if status != "queued" || attempt != 0 || token != "" || locks != 0 {
		t.Fatal("failed admission mutated protected job state")
	}
}
