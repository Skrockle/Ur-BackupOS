package state

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/restorebinding"
)

func TestRestorePreviewCanonicalMetadataAndExplicitCreation(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	var before int
	if err := s.db.QueryRow("SELECT count(*) FROM jobs").Scan(&before); err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewRestoreSelection(ctx, LocalVaultCaller(), r.PointJobID, r.Paths, b)
	if err != nil {
		t.Fatal(err)
	}
	if preview.PointJobID != r.PointJobID || preview.PolicyID != r.PolicyID || preview.SourceID != b.SourceID() || preview.RepositoryID != b.RepositoryID() || preview.DestinationID != b.ID() || !reflect.DeepEqual(preview.Paths, []string{"docs", "literal[1]"}) {
		t.Fatal("preview changed selection", preview)
	}
	raw, err := json.Marshal(preview)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"digest", "reference", "root", r.PointReference, b.Fingerprint()} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("preview exposed internal binding")
		}
	}
	var after, intents, locks int
	if err := s.db.QueryRow("SELECT count(*) FROM jobs").Scan(&after); err != nil {
		t.Fatal(err)
	}
	s.db.QueryRow("SELECT count(*) FROM restore_requests").Scan(&intents)
	s.db.QueryRow("SELECT count(*) FROM job_locks").Scan(&locks)
	if before != after || intents != 0 || locks != 0 {
		t.Fatal("preview admitted work")
	}
	parent, err := b.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := parent.Open(".")
	if err != nil {
		parent.Close()
		t.Fatal(err)
	}
	names, err := entries.Readdirnames(-1)
	entries.Close()
	parent.Close()
	if err != nil || len(names) != 0 {
		t.Fatal("preview created target")
	}
	for range 2 {
		if err := s.CreateRestoreSelection(ctx, LocalVaultCaller(), r.ID, r.PointJobID, r.Paths, b); err != nil {
			t.Fatal("selection creation/retry", err)
		}
	}
	got, err := s.RestoreRequest(ctx, LocalVaultCaller(), r.ID)
	if err != nil || got.PointReference != r.PointReference || got.DestinationDigest != b.Fingerprint() || !reflect.DeepEqual(got.Paths, preview.Paths) {
		t.Fatal("derived intent changed", err)
	}
}

func TestRestorePreviewRejectsForeignAndUnhealthySelections(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	for _, caller := range []VaultCaller{restoreCaller(access.Auditor, "nas-1", "local-1"), restoreCaller(access.Agent, "nas-1", "local-1"), restoreCaller(access.BackupOperator, "foreign", "local-1"), restoreCaller(access.BackupOperator, "nas-1", "foreign")} {
		if p, err := s.PreviewRestoreSelection(ctx, caller, r.PointJobID, r.Paths, b); err == nil || p.PointJobID != "" {
			t.Fatal("unauthorized preview leaked", caller.Principal.Role)
		}
	}
	if _, err := s.PreviewRestoreSelection(ctx, LocalVaultCaller(), r.PointJobID, []string{"../escape"}, b); err == nil {
		t.Fatal("traversal preview")
	}
	if _, err := s.PreviewRestoreSelection(ctx, LocalVaultCaller(), "unknown", r.Paths, b); err == nil {
		t.Fatal("unknown point")
	}
	if err := s.Enqueue(ctx, Job{ID: "queued-point", PolicyID: r.PolicyID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewRestoreSelection(ctx, LocalVaultCaller(), "queued-point", r.Paths, b); err == nil {
		t.Fatal("uncommitted point")
	}
	parent, err := b.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	root := parent.Name()
	parent.Close()
	if err := os.Rename(root, root+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewRestoreSelection(ctx, LocalVaultCaller(), r.PointJobID, r.Paths, b); err == nil {
		t.Fatal("root replacement preview")
	}
}

func TestRestorePreviewNeverGrantsLaterCreation(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	p := access.Principal{ID: "preview-operator", Role: access.BackupOperator, SourceIDs: []string{b.SourceID()}, RepositoryIDs: []string{b.RepositoryID()}}
	now := time.Now().UTC()
	credential := testCredential(t, 412, now)
	token, err := s.InviteIdentity(ctx, p, credential, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnrollIdentity(ctx, token, credential, now); err != nil {
		t.Fatal(err)
	}
	caller := VaultCaller{Principal: p, Fingerprint: credential.Fingerprint()}
	if _, err := s.PreviewRestoreSelection(ctx, caller, r.PointJobID, r.Paths, b); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeIdentity(ctx, p.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewRestoreSelection(ctx, caller, r.PointJobID, r.Paths, b); err == nil {
		t.Fatal("revoked preview")
	}
	if err := s.CreateRestoreSelection(ctx, caller, r.ID, r.PointJobID, r.Paths, b); err == nil {
		t.Fatal("old preview granted restore")
	}
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=1"); err != nil {
		t.Fatal(err)
	}
	var before, after int
	s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&before)
	if _, err := s.PreviewRestoreSelection(ctx, LocalVaultCaller(), r.PointJobID, r.Paths, b); err == nil {
		t.Fatal("recovery preview accepted")
	}
	s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&after)
	if before != after {
		t.Fatal("recovery preview mutated audit")
	}
}

func TestRestoreSelectionRechecksPointAfterPreview(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if _, err := s.PreviewRestoreSelection(ctx, LocalVaultCaller(), r.PointJobID, r.Paths, b); err != nil {
		t.Fatal(err)
	}
	// Simulate stale/corrupt backing metadata after the displayed preview.
	if _, err := s.db.Exec("UPDATE job_runs SET state='failed',backend_ref='' WHERE job_id=?", r.PointJobID); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRestoreSelection(ctx, LocalVaultCaller(), r.ID, r.PointJobID, r.Paths, b); err == nil {
		t.Fatal("old preview admitted unhealthy point")
	}
	if _, err := s.PreviewRestoreSelection(ctx, LocalVaultCaller(), r.PointJobID, r.Paths, restorebinding.Binding{}); err == nil {
		t.Fatal("unminted binding accepted")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM restore_requests").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed selection left intent", err)
	}
}
