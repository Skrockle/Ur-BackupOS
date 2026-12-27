package state

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/testsupport"
)

func restoreCaller(role access.Role, source, repo string) VaultCaller {
	p := access.Principal{ID: "scoped-caller", Role: role}
	if source != "" {
		p.SourceIDs = []string{source}
	}
	if repo != "" {
		p.RepositoryIDs = []string{repo}
	}
	return VaultCaller{Principal: p, Fingerprint: strings.Repeat("b", 64), Bootstrap: true}
}

func TestRestoreDestinationLockSerializesOtherwiseDisjointPolicies(t *testing.T) {
	s, _, first, b := restoreRequestFixture(t)
	ctx := context.Background()
	for _, err := range []error{s.CreateSource(ctx, Source{ID: "other-source", Kind: "linux"}), s.CreateTarget(ctx, Target{ID: "other-repo", Kind: "local"}), s.CreatePolicy(ctx, Policy{ID: "other-policy", SourceID: "other-source", TargetID: "other-repo"}), s.Enqueue(ctx, Job{ID: "other-point", PolicyID: "other-policy"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	point, err := s.ClaimNext(ctx, now, 2, time.Minute)
	if err != nil || point.ID != "other-point" {
		t.Fatal("point claim", err)
	}
	ref := strings.Repeat("b", 64)
	if err := s.Resolve(ctx, point, now, Outcome{JobID: point.ID, ExecutionID: point.ExecutionID, Status: Committed, Reference: ref, Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	parent, err := b.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	profile := filepath.Join(testsupport.TempDir(t), "shared-destination")
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: b.ID(), PolicyID: "other-policy", SourceID: "other-source", RepositoryID: "other-repo", Root: parent.Name()}}, []string{s.Directory()}); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, []string{s.Directory()})
	if err != nil {
		t.Fatal(err)
	}
	other, err := registry.Lookup(b.ID(), "other-policy")
	if err != nil {
		t.Fatal(err)
	}
	second := RestoreRequest{ID: "restore-2", PolicyID: "other-policy", PointJobID: point.ID, PointReference: ref, DestinationID: b.ID(), Paths: []string{"."}}
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), first, b); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), second, other); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimNext(ctx, time.Now().UTC(), 2, time.Minute)
	if err != nil || claimed.ID == "" || claimed.Kind != "restore" {
		t.Fatal("restore not claimed", err)
	}
	blocked, err := s.ClaimNext(ctx, time.Now().UTC(), 2, time.Minute)
	if !errors.Is(err, ErrNoJob) || blocked.ID != "" {
		t.Fatal("shared destination admitted concurrent restore", err)
	}
	var count int
	if s.db.QueryRow("SELECT count(*) FROM job_locks WHERE resource=?", "restore:"+b.ID()).Scan(&count) != nil || count != 1 {
		t.Fatal("destination lock absent")
	}
}
func TestRestoreRequestAuthorizationReplayAndCurrentRevocation(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	for _, caller := range []VaultCaller{restoreCaller(access.BackupOperator, "other", "local-1"), restoreCaller(access.BackupOperator, "nas-1", "other"), restoreCaller(access.Auditor, "nas-1", "local-1"), restoreCaller(access.Agent, "nas-1", "local-1"), restoreCaller(access.Scraper, "", "")} {
		if s.CreateRestoreRequest(ctx, caller, r, b) == nil {
			t.Fatal("unauthorized restore created", caller.Principal.Role)
		}
	}
	p := access.Principal{ID: "operator", Role: access.BackupOperator, SourceIDs: []string{"nas-1"}, RepositoryIDs: []string{"local-1"}}
	now := time.Now().UTC()
	credential := testCredential(t, 121, now)
	token, err := s.InviteIdentity(ctx, p, credential, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnrollIdentity(ctx, token, credential, now); err != nil {
		t.Fatal(err)
	}
	caller := VaultCaller{Principal: p, Fingerprint: credential.Fingerprint()}
	if err := s.CreateRestoreRequest(ctx, caller, r, b); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeIdentity(ctx, p.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if s.CreateRestoreRequest(ctx, caller, r, b) == nil {
		t.Fatal("revoked cached caller replay accepted")
	}
	if _, err := s.RestoreRequest(ctx, caller, r.ID); err == nil {
		t.Fatal("revoked cached caller read accepted")
	}
	if _, err := s.RestoreRequest(ctx, restoreCaller(access.Auditor, "nas-1", "local-1"), r.ID); err != nil {
		t.Fatal("scoped auditor cannot read request", err)
	}
	if _, err := s.RestoreRequest(ctx, restoreCaller(access.Auditor, "other", "local-1"), r.ID); err == nil {
		t.Fatal("foreign auditor read selection")
	}
}
func TestRestoreRequestRejectsUnhealthyPointAndForgedBinding(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if err := s.Enqueue(ctx, Job{ID: "queued-point", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	for _, modify := range []func(*RestoreRequest){func(v *RestoreRequest) { v.PointJobID = "queued-point" }, func(v *RestoreRequest) { v.PointReference = strings.Repeat("b", 64) }, func(v *RestoreRequest) { v.DestinationDigest = strings.Repeat("c", 64) }, func(v *RestoreRequest) { v.PointJobID = v.ID }, func(v *RestoreRequest) { v.Paths = []string{"../outside"} }, func(v *RestoreRequest) { v.Created = time.Now() }} {
		v := r
		modify(&v)
		if s.CreateRestoreRequest(ctx, LocalVaultCaller(), v, b) == nil {
			t.Fatal("unbound request accepted")
		}
	}
	if s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, restorebinding.Binding{}) == nil {
		t.Fatal("zero binding accepted")
	}
	var count int
	if s.db.QueryRow("SELECT count(*) FROM jobs WHERE id=?", r.ID).Scan(&count) != nil || count != 0 {
		t.Fatal("rejected request left job")
	}
	if s.db.QueryRow("SELECT count(*) FROM restore_requests").Scan(&count) != nil || count != 0 {
		t.Fatal("rejected request left intent")
	}
}
func TestRestoreRequestConcurrentIdempotenceAndRecoveryAuditFence(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	fail := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); fail <- s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b) }()
	}
	wg.Wait()
	close(fail)
	for err := range fail {
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if s.db.QueryRow("SELECT count(*) FROM restore_requests").Scan(&count) != nil || count != 1 {
		t.Fatal("parallel duplicate intents")
	}
	var before, after int
	s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&before)
	if _, err := s.db.Exec("UPDATE vault_config SET recovery_pending=1"); err != nil {
		t.Fatal(err)
	}
	r.ID = "recovery-request"
	if s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b) == nil {
		t.Fatal("recovery granted mutation")
	}
	s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&after)
	if before != after {
		t.Fatal("read-only recovery wrote audit")
	}
}
func TestRestoreRequestAuditQuotaRollsBackJobAndIntent(t *testing.T) {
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
	if s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b) == nil {
		t.Fatal("restore confirmed without audit")
	}
	for _, table := range []string{"jobs", "restore_requests"} {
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
func TestRestoreAuditUsesJobScopeDespiteCollidingSecretID(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	if s.CreateSource(ctx, Source{ID: "foreign-source", Kind: "linux"}) != nil || s.CreateTarget(ctx, Target{ID: "foreign-repo", Kind: "local"}) != nil {
		t.Fatal("fixture")
	}
	secret := VaultSecret{ID: r.ID, SourceID: "foreign-source", RepositoryID: "foreign-repo", Purpose: "restic-password"}
	if err := s.PutVaultSecret(ctx, LocalVaultCaller(), secret, 0, []byte("synthetic-collision")); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRestoreRequest(ctx, LocalVaultCaller(), r, b); err != nil {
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
			if event.Action == "restore.requested" {
				found = true
			}
		}
		if found != scope.want {
			t.Fatal("restore audit inherited secret scope")
		}
	}
}

func TestRestoreDeniedJobCallerCannotPoisonAuditBinding(t *testing.T) {
	s, _, r, b := restoreRequestFixture(t)
	ctx := context.Background()
	worker := VaultCaller{job: &Claim{Job: Job{ID: "job-1", PolicyID: "daily"}}}
	if s.CreateRestoreRequest(ctx, worker, r, b) == nil {
		t.Fatal("job consumer obtained user restore authority")
	}
	events, err := s.VaultAudit(ctx, LocalVaultCaller())
	if err != nil {
		t.Fatal("denied job caller poisoned audit", err)
	}
	for _, event := range events {
		if event.Action == "restore.requested" && (event.Accepted || event.JobID != "") {
			t.Fatal("denial acquired job binding")
		}
	}
}
