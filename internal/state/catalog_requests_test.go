package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/load"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/testsupport"
)

func TestCatalogIntentReplayScopeAndSharedResourceLocks(t *testing.T) {
	s, dir, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if s.Enqueue(ctx, Job{ID: "unbound-catalog", PolicyID: r.PolicyID, Kind: CatalogJob}) == nil {
		t.Fatal("generic queue minted catalog")
	}
	for range 2 {
		if err := s.CreateCatalogRequest(ctx, LocalVaultCaller(), "b-supported", r.PointJobID, b); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.CatalogRequest(ctx, LocalVaultCaller(), "b-supported")
	if err != nil || before.PointReference != r.PointReference || before.DestinationDigest != b.Fingerprint() || before.Created.IsZero() {
		t.Fatal("bound intent unavailable", err)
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
		t.Fatal("catalog created restore target")
	}
	root := filepath.Join(testsupport.TempDir(t), "foreign")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(testsupport.TempDir(t), "profile")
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
	if err := s.CreateCatalogRequest(ctx, LocalVaultCaller(), "a-foreign", r.PointJobID, foreign); err != nil {
		t.Fatal(err)
	}
	if s.CreateCatalogRequest(ctx, LocalVaultCaller(), "b-supported", r.PointJobID, foreign) == nil {
		t.Fatal("changed binding replay accepted")
	}
	if err := s.Enqueue(ctx, Job{ID: "z-backup", PolicyID: r.PolicyID}); err != nil {
		t.Fatal(err)
	}
	scope := ClaimScope{PolicyIDs: []string{r.PolicyID}, Kinds: []string{CatalogJob}, Catalogs: []CatalogClaimCapability{{PolicyID: r.PolicyID, DestinationID: b.ID(), DestinationDigest: b.Fingerprint()}}}
	now := time.Now().UTC()
	claim, err := s.ClaimNextObservedScoped(ctx, now, 8, time.Minute, load.Sample{}, scope)
	if err != nil || claim.ID != "b-supported" || claim.Kind != CatalogJob {
		t.Fatal("capability bypassed", claim, err)
	}
	var locks int
	if s.db.QueryRow("SELECT count(*) FROM job_locks WHERE job_id=?", claim.ID).Scan(&locks) != nil || locks != 2 {
		t.Fatal("catalog did not share source/repository locks")
	}
	if _, err := s.ClaimNextObservedScoped(ctx, now, 8, time.Minute, load.Sample{}, ClaimScope{PolicyIDs: scope.PolicyIDs, Kinds: []string{"backup"}}); !errors.Is(err, ErrNoJob) {
		t.Fatal("backup overlapped catalog", err)
	}
	if err := s.Resolve(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Quiescent: true, Reference: "not-a-result-digest"}); err == nil {
		t.Fatal("catalog success accepted arbitrary reference")
	}
	if _, err := s.InspectClaim(ctx, claim, now); err != nil {
		t.Fatal("bad result unlocked catalog", err)
	}
	if err := s.Resolve(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: RejectedBeforeStart, Quiescent: true, NotStarted: true, RejectionDigest: strings.Repeat("d", 64)}); err == nil {
		t.Fatal("restore rejection reused for catalog")
	}
	if err := s.Resolve(ctx, claim, now, Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Quiescent: true, Reference: strings.Repeat("c", 64)}); err != nil {
		t.Fatal(err)
	}
	next, err := s.ClaimNextObservedScoped(ctx, now, 8, time.Minute, load.Sample{}, ClaimScope{PolicyIDs: scope.PolicyIDs, Kinds: []string{"backup"}})
	if err != nil || next.ID != "z-backup" {
		t.Fatal("catalog unlock not atomic", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, err := reopened.CatalogRequest(ctx, LocalVaultCaller(), before.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("intent changed on restart", err)
	}
	inventory, err := reopened.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range inventory {
		if job.ID == "a-foreign" && (job.Attempt != 0 || job.State != "queued") {
			t.Fatal("foreign scope acquired attempt")
		}
	}
}

func TestCatalogAuthorizationRevocationRecoveryAndAuditBinding(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	for _, caller := range []VaultCaller{restoreCaller(access.Auditor, b.SourceID(), b.RepositoryID()), restoreCaller(access.Agent, b.SourceID(), b.RepositoryID()), restoreCaller(access.BackupOperator, "foreign", b.RepositoryID()), restoreCaller(access.BackupOperator, b.SourceID(), "foreign"), {job: &Claim{Job: Job{ID: "job-1", PolicyID: r.PolicyID}}}} {
		if s.CreateCatalogRequest(ctx, caller, "denied", r.PointJobID, b) == nil {
			t.Fatal("unauthorized catalog created")
		}
	}
	p := access.Principal{ID: "catalog-operator", Role: access.BackupOperator, SourceIDs: []string{b.SourceID()}, RepositoryIDs: []string{b.RepositoryID()}}
	now := time.Now().UTC()
	credential := testCredential(t, 511, now)
	token, err := s.InviteIdentity(ctx, p, credential, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnrollIdentity(ctx, token, credential, now); err != nil {
		t.Fatal(err)
	}
	caller := VaultCaller{Principal: p, Fingerprint: credential.Fingerprint()}
	if err := s.CreateCatalogRequest(ctx, caller, "catalog-accepted", r.PointJobID, b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CatalogRequest(ctx, caller, "catalog-accepted"); err != nil {
		t.Fatal(err)
	}
	events, err := s.VaultAudit(ctx, restoreCaller(access.Auditor, b.SourceID(), b.RepositoryID()))
	if err != nil {
		t.Fatal(err)
	}
	accepted := 0
	for _, event := range events {
		if event.Action == "catalog.requested" {
			if !event.Accepted || event.Subject != "catalog-accepted" || event.JobID != event.Subject {
				t.Fatal("catalog audit scope/binding changed", event)
			}
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatal("scoped audit omitted accepted catalog")
	}
	if err := s.RevokeIdentity(ctx, p.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if s.CreateCatalogRequest(ctx, caller, "catalog-accepted", r.PointJobID, b) == nil {
		t.Fatal("revoked replay")
	}
	if _, err := s.CatalogRequest(ctx, caller, "catalog-accepted"); err == nil {
		t.Fatal("revoked read")
	}
	var before, after int
	s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&before)
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=1"); err != nil {
		t.Fatal(err)
	}
	if s.CreateCatalogRequest(ctx, LocalVaultCaller(), "recovery-catalog", r.PointJobID, b) == nil {
		t.Fatal("recovery created catalog")
	}
	if _, err := s.CatalogRequest(ctx, LocalVaultCaller(), "catalog-accepted"); err == nil {
		t.Fatal("recovery read granted content authority")
	}
	s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&after)
	if before != after {
		t.Fatal("recovery mutated audit")
	}
}

func TestCatalogScopeRequiresExactDefensiveCapabilities(t *testing.T) {
	valid := ClaimScope{PolicyIDs: []string{"daily"}, Kinds: []string{CatalogJob}, Catalogs: []CatalogClaimCapability{{PolicyID: "daily", DestinationID: "target", DestinationDigest: strings.Repeat("a", 64)}}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	cloned := valid.Clone()
	valid.Catalogs[0].DestinationDigest = strings.Repeat("b", 64)
	if cloned.Catalogs[0].DestinationDigest != strings.Repeat("a", 64) {
		t.Fatal("catalog scope aliases source")
	}
	for _, change := range []func(*ClaimScope){func(s *ClaimScope) { s.Catalogs = nil }, func(s *ClaimScope) { s.Kinds = []string{"backup"} }, func(s *ClaimScope) { s.Catalogs[0].PolicyID = "foreign" }, func(s *ClaimScope) { s.Catalogs[0].DestinationDigest = "bad" }, func(s *ClaimScope) { s.Catalogs = append(s.Catalogs, s.Catalogs[0]) }, func(s *ClaimScope) { s.PolicyIDs = append(s.PolicyIDs, "uncovered") }} {
		copy := cloned.Clone()
		change(&copy)
		if copy.Validate() == nil {
			t.Fatal("invalid catalog capability accepted")
		}
	}
}

func TestCatalogSemanticCorruptionBlocksReopen(t *testing.T) {
	for _, query := range []string{
		"DELETE FROM catalog_requests",
		"UPDATE job_runs SET kind='backup' WHERE job_id='catalog-check'",
		"UPDATE catalog_requests SET point_job_id=job_id",
		"UPDATE catalog_requests SET point_reference='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'",
		"UPDATE job_runs SET state='succeeded',backend_ref='invalid' WHERE job_id='catalog-check'",
	} {
		t.Run(query, func(t *testing.T) {
			s, dir, r, b := restoreRequestFixture(t)
			ctx := context.Background()
			if err := s.CreateCatalogRequest(ctx, LocalVaultCaller(), "catalog-check", r.PointJobID, b); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(query); err != nil {
				t.Fatal("invalid corruption fixture", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if opened, err := Open(ctx, dir); err == nil {
				opened.Close()
				t.Fatal("corrupt catalog accepted")
			}
		})
	}
}
func TestCatalogRequestAuditQuotaRollsBackJobAndIntent(t *testing.T) {
	lowLedgers(t)
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var last int
	if tx.QueryRow("SELECT coalesce(max(seq),0) FROM vault_events").Scan(&last) != nil {
		t.Fatal("audit fixture")
	}
	for sequence := last + 1; sequence <= int(maxVaultEvents); sequence++ {
		if _, err := tx.Exec("INSERT INTO vault_events VALUES(?,1900000000,'local-admin','','','browser.login',1)", sequence); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if s.CreateCatalogRequest(ctx, LocalVaultCaller(), r.ID, r.PointJobID, b) == nil {
		t.Fatal("restore confirmed without audit")
	}
	for _, table := range []string{"jobs", "catalog_requests"} {
		var count int
		column := "job_id"
		if table == "jobs" {
			column = "id"
		}
		if s.db.QueryRow(fmt.Sprintf("SELECT count(*) FROM %s WHERE %s=?", table, column), r.ID).Scan(&count) != nil || count != 0 {
			t.Fatal("audit failure retained partial mutation", table)
		}
	}
}
func TestCatalogAuditUsesJobScopeDespiteCollidingSecretID(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if s.CreateSource(ctx, Source{ID: "foreign-source", Kind: "linux"}) != nil || s.CreateTarget(ctx, Target{ID: "foreign-repo", Kind: "local"}) != nil {
		t.Fatal("fixture")
	}
	secret := VaultSecret{ID: r.ID, SourceID: "foreign-source", RepositoryID: "foreign-repo", Purpose: "restic-password"}
	if err := s.PutVaultSecret(ctx, LocalVaultCaller(), secret, 0, []byte("synthetic-collision")); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateCatalogRequest(ctx, LocalVaultCaller(), r.ID, r.PointJobID, b); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []struct {
		source, repo string
		want         bool
	}{{"nas-1", "local-1", true}, {"foreign-source", "foreign-repo", false}} {
		events, err := s.VaultAudit(ctx, restoreCaller(access.Auditor, scope.source, scope.repo))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, event := range events {
			if event.Action == "catalog.requested" {
				found = true
			}
		}
		if found != scope.want {
			t.Fatal("restore audit inherited secret scope")
		}
	}
}
