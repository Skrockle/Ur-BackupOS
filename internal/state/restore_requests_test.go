package state

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/testsupport"
)

func restoreRequestFixture(t *testing.T) (*Store, string, RestoreRequest, restorebinding.Binding) {
	t.Helper()
	s, dir, key := vaultFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	c, err := s.ClaimNext(ctx, now, 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ref := strings.Repeat("a", 64)
	if err := s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: ref, Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(testsupport.TempDir(t), "destination")
	if os.Mkdir(root, 0700) != nil {
		t.Fatal("mkdir")
	}
	profile := filepath.Join(testsupport.TempDir(t), "profile")
	registration := restorebinding.Registration{ID: "restore-volume", PolicyID: "daily", SourceID: "nas-1", RepositoryID: "local-1", Root: root}
	protected := []string{s.Directory(), key}
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{registration}, protected); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, protected)
	if err != nil {
		t.Fatal(err)
	}
	b, err := registry.Lookup("restore-volume", "daily")
	if err != nil {
		t.Fatal(err)
	}
	return s, dir, RestoreRequest{ID: "restore-1", PolicyID: "daily", PointJobID: c.ID, PointReference: ref, DestinationID: b.ID(), Paths: []string{"docs/one", "docs", "literal[1]"}}, b
}
func TestRestoreRequestPersistsImmutablePointDestinationAndSelection(t *testing.T) {
	s, dir, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
		t.Fatal("identical retry", err)
	}
	got, err := s.RestoreRequest(ctx, LocalVaultCaller(), r.ID)
	if err != nil || got.PointReference != r.PointReference || got.DestinationDigest != b.Fingerprint() || got.Created.IsZero() || !reflect.DeepEqual(got.Paths, []string{"docs", "literal[1]"}) {
		t.Fatal("durable request changed", err)
	}
	changed := r
	changed.Paths = []string{"."}
	if s.CreateRestoreRequest(ctx, LocalVaultCaller(), changed, b) == nil {
		t.Fatal("changed replay accepted")
	}
	var count int
	if s.db.QueryRow("SELECT count(*) FROM restore_requests").Scan(&count) != nil || count != 1 {
		t.Fatal("duplicate request")
	}
	events, err := s.VaultAudit(ctx, LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	accepted := 0
	for _, event := range events {
		if event.Action == "restore.requested" && event.Accepted {
			accepted++
			if event.JobID != r.ID {
				t.Fatal("accepted request audit lost job binding")
			}
		}
	}
	if accepted != 2 {
		t.Fatal("retry audit missing", accepted)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, err := reopened.RestoreRequest(ctx, LocalVaultCaller(), r.ID)
	if err != nil || !reflect.DeepEqual(got, after) {
		t.Fatal("request did not survive restart", err)
	}
}

func TestRestoreIntentSemanticCorruptionBlocksReopen(t *testing.T) {
	for _, query := range []string{"UPDATE restore_requests SET selection=X'5b222e2e2f657363617065225d'", "UPDATE restore_requests SET point_job_id=job_id", "UPDATE restore_requests SET point_reference='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'"} {
		t.Run(query, func(t *testing.T) {
			s, dir, r, b := restoreRequestFixture(t)
			ctx := context.Background()
			if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(query); err != nil {
				t.Fatal("fixture not stored", err)
			}
			s.Close()
			if opened, err := Open(ctx, dir); err == nil {
				opened.Close()
				t.Fatal("corrupt restore intent accepted")
			}
		})
	}
}
