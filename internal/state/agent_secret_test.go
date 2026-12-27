package state

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentgrant"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/secrets"
)

type agentSecretFixture struct {
	store                                 *Store
	directory, key, agentKey, fingerprint string
	claim                                 Claim
	binding                               agentbinding.Binding
}

func TestVaultAgentActorBoundAndRechecked(t *testing.T) {
	for _, scenario := range []string{"valid", "wrong agent", "wrong role", "bootstrap job", "local job", "revoked during operation"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAgentSecretFixture(t)
			caller := VaultCaller{job: &f.claim, Fingerprint: f.fingerprint, Principal: access.Principal{ID: f.binding.AgentID(), Role: access.Agent}}
			switch scenario {
			case "wrong agent":
				caller.Principal.ID = "another-agent"
			case "wrong role":
				caller.Principal.Role = access.Administrator
			case "bootstrap job":
				caller.Bootstrap = true
			case "local job":
				caller.local = true
			}
			called := false
			err := f.store.vaultOperation(context.Background(), caller, "secret.released", f.binding.SecretID(), func(ctx context.Context, tx *sql.Tx, _ access.Principal) error {
				called = true
				if scenario == "revoked during operation" {
					_, err := tx.ExecContext(ctx, "UPDATE identity_credentials SET revoked_at=? WHERE fingerprint=?", time.Now().Unix(), f.fingerprint)
					return err
				}
				return nil
			})
			wantSuccess := scenario == "valid"
			wantCallback := wantSuccess || scenario == "revoked during operation"
			if (err == nil) != wantSuccess || called != wantCallback {
				t.Fatalf("success=%v callback=%v err=%v", wantSuccess, called, err)
			}
			var accepted, revoked int
			if err := f.store.db.QueryRow("SELECT accepted FROM vault_events WHERE action='secret.released' ORDER BY seq DESC LIMIT 1").Scan(&accepted); err != nil || (accepted == 1) != wantSuccess {
				t.Fatalf("audit accepted=%d err=%v", accepted, err)
			}
			if err := f.store.db.QueryRow("SELECT revoked_at FROM identity_credentials WHERE fingerprint=?", f.fingerprint).Scan(&revoked); err != nil || revoked != 0 {
				t.Fatalf("credential mutation escaped rollback: %d, %v", revoked, err)
			}
		})
	}
}

func newAgentSecretFixture(t *testing.T, finite ...bool) agentSecretFixture {
	t.Helper()
	ctx := context.Background()
	s, directory, key := vaultFixture(t)
	t.Cleanup(func() { s.Close() })
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic-agent-repository-password")))
	now := time.Now().UTC()
	credential := testCredential(t, 200, now)
	token, e := s.InviteIdentity(ctx, agentPrincipal(), credential, now)
	must(e)
	_, e = s.EnrollIdentity(ctx, token, credential, now)
	must(e)
	var claim Claim
	if len(finite) > 0 && finite[0] {
		p := testPool()
		p.Hour = now.Hour()
		p.Minute = now.Minute()
		p.WindowMinutes = 1
		must(s.createJobPoolAt(ctx, LocalVaultCaller(), p, now.Add(-time.Second)))
		claim, e = s.ClaimNextObserved(ctx, now, 1, 10*time.Minute, poolSample(now))
		must(e)
	} else {
		claim = mustClaim(t, s, now)
	}
	must(s.BindAgentDispatch(ctx, claim, agentPrincipal().ID, now))
	keys := filepath.Join(t.TempDir(), "agent-keys")
	must(secrets.InitializeIdentity(keys))
	registration := agentbinding.Registration{AgentID: agentPrincipal().ID, PolicyID: "daily", SourceID: "nas-1", RepositoryID: "local-1", SecretID: secretSpec().ID, SecretVersion: 1, RecipientFile: filepath.Join(keys, "recipient.txt"), NativeRepositoryID: strings.Repeat("1", 64), NativeConfigSHA256: strings.Repeat("2", 64)}
	bundle := filepath.Join(t.TempDir(), "binding")
	must(agentbinding.Initialize(bundle, []agentbinding.Registration{registration}))
	registry, e := agentbinding.Open(bundle)
	must(e)
	binding, e := registry.Lookup(registration.AgentID, registration.PolicyID)
	must(e)
	agentKey, e := secrets.ReadIdentity(filepath.Join(keys, "identity.txt"))
	must(e)
	return agentSecretFixture{s, directory, key, agentKey, credential.Fingerprint(), claim, binding}
}
func (f agentSecretFixture) offer() agentwire.Offer {
	return agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: f.claim.ID, ExecutionID: f.claim.ExecutionID, PolicyID: f.claim.PolicyID, SourceID: f.binding.SourceID(), RepositoryID: f.binding.RepositoryID(), Operation: "backup", LeaseUntil: f.claim.LeaseUntil, StartBefore: f.claim.StartBefore}
}

func TestAgentSecretRejectsTerminalDispatchAndRecoveryWithoutMutation(t *testing.T) {
	for _, failure := range []string{"terminal", "recovery"} {
		t.Run(failure, func(t *testing.T) {
			f := newAgentSecretFixture(t)
			ctx := context.Background()
			if failure == "terminal" {
				data, _ := json.Marshal(agentwire.Status{ProtocolVersion: 1, JobID: f.claim.ID, ExecutionID: f.claim.ExecutionID, Sequence: 1, Phase: "awaiting_reconciliation"})
				if e := f.store.RecordAgentStatus(ctx, f.fingerprint, data, time.Now().UTC()); e != nil {
					t.Fatal(e)
				}
			}
			var before, after int
			if e := f.store.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&before); e != nil {
				t.Fatal(e)
			}
			if failure == "recovery" {
				if _, e := f.store.db.Exec("UPDATE vault_config SET recovery_pending=1"); e != nil {
					t.Fatal(e)
				}
			}
			if data, e := f.store.SealAgentJobSecret(ctx, f.claim, f.fingerprint, f.binding, f.key); e == nil || len(data) != 0 {
				t.Fatal("blocked dispatch released encrypted secret", failure)
			}
			if e := f.store.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&after); e != nil {
				t.Fatal(e)
			}
			if failure == "recovery" && after != before {
				t.Fatal("read-only recovery mutated audit")
			}
		})
	}
}

func TestAgentSecretRotationRetainsRecipientAndRejectsOldCertificate(t *testing.T) {
	f := newAgentSecretFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	second := testCredential(t, 201, now)
	token, e := f.store.BeginRotation(ctx, f.fingerprint, second, now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.store.EnrollIdentity(ctx, token, second, now); e != nil {
		t.Fatal(e)
	}
	if data, e := f.store.SealAgentJobSecret(ctx, f.claim, f.fingerprint, f.binding, f.key); e == nil || len(data) != 0 {
		t.Fatal("rotated certificate released secret")
	}
	data, e := f.store.SealAgentJobSecret(ctx, f.claim, second.Fingerprint(), f.binding, f.key)
	if e != nil {
		t.Fatal(e)
	}
	plain, e := agentgrant.Open(data, f.agentKey, f.offer(), f.binding.AgentID(), f.binding.NativeRepositoryID(), f.binding.NativeConfigSHA256(), time.Now().UTC())
	if e != nil || len(plain) == 0 {
		t.Fatal("rotation changed registered recipient", e)
	}
	clear(plain)
}

func TestAgentSecretGrantBindsContextAndCommitsAuditBeforeDelivery(t *testing.T) {
	f := newAgentSecretFixture(t)
	ctx := context.Background()
	sealed, e := f.store.SealAgentJobSecret(ctx, f.claim, f.fingerprint, f.binding, f.key)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(sealed, []byte("synthetic-agent-repository-password")) || bytes.Contains(sealed, []byte(f.claim.Token)) {
		t.Fatal("secret/internal token outside recipient encryption")
	}
	plain, e := agentgrant.Open(sealed, f.agentKey, f.offer(), f.binding.AgentID(), f.binding.NativeRepositoryID(), f.binding.NativeConfigSHA256(), time.Now().UTC())
	if e != nil || string(plain) != "synthetic-agent-repository-password" {
		t.Fatal("bound agent could not open grant", e)
	}
	clear(plain)
	var actor, job string
	var accepted int
	if e := f.store.db.QueryRow("SELECT actor,job_id,accepted FROM vault_events WHERE action='secret.released' ORDER BY seq DESC LIMIT 1").Scan(&actor, &job, &accepted); e != nil || actor != f.binding.AgentID() || job != f.claim.ID || accepted != 1 {
		t.Fatal("grant missing bound audit", e)
	}
	wrong := f.offer()
	wrong.ExecutionID = strings.Repeat("b", 32)
	if value, e := agentgrant.Open(sealed, f.agentKey, wrong, f.binding.AgentID(), f.binding.NativeRepositoryID(), f.binding.NativeConfigSHA256(), time.Now().UTC()); e == nil || len(value) != 0 {
		t.Fatal("grant replayed into another execution")
	}
}

func TestAgentSecretDeniesLostAuthorityAndUnauditedDelivery(t *testing.T) {
	lowLedgers(t)
	for _, failure := range []string{"token", "lease", "dispatch", "epoch", "locks", "revoked", "scope", "corrupt-observation", "admission", "audit-full", "version", "restart"} {
		t.Run(failure, func(t *testing.T) {
			f := newAgentSecretFixture(t)
			ctx := context.Background()
			claim := f.claim
			var e error
			switch failure {
			case "token":
				claim.Token = strings.Repeat("b", 32)
			case "lease":
				_, e = f.store.db.Exec("UPDATE job_runs SET lease_until=? WHERE job_id=?", time.Now().Add(-time.Second).UnixNano(), claim.ID)
			case "dispatch":
				_, e = f.store.db.Exec("DELETE FROM agent_dispatches")
			case "epoch":
				_, e = f.store.db.Exec("UPDATE agent_dispatches SET owner_epoch=?", strings.Repeat("b", 32))
			case "locks":
				_, e = f.store.db.Exec("DELETE FROM job_locks")
			case "revoked":
				e = f.store.RevokeIdentity(ctx, f.binding.AgentID(), time.Now().UTC())
			case "scope":
				_, e = f.store.db.Exec("DELETE FROM identity_repositories WHERE identity_id=?", f.binding.AgentID())
			case "admission":
				_, e = f.store.db.Exec("DELETE FROM execution_admissions")
			case "corrupt-observation":
				_, e = f.store.db.Exec("UPDATE agent_dispatches SET last_sequence=1,observation_hash=?,observation_json='{}'", strings.Repeat("a", 64))
			case "audit-full":
				_, e = f.store.db.Exec(`WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v<8192-(SELECT count(*) FROM vault_events)) INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) SELECT 1000000000,'local-admin','','','metadata.read',1 FROM n`)
			case "version":
				_, e = f.store.db.Exec("DELETE FROM vault_versions WHERE secret_id=?", f.binding.SecretID())
			case "restart":
				e = f.store.Close()
				if e == nil {
					f.store, e = Open(ctx, f.directory)
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			if data, e := f.store.SealAgentJobSecret(ctx, claim, f.fingerprint, f.binding, f.key); e == nil || len(data) != 0 {
				t.Fatal("lost authority delivered a grant", failure)
			}
			if failure == "restart" {
				f.store.Close()
			}
		})
	}
}

func TestAgentGrantRejectsRecipientCorruptionAndEveryContextMismatch(t *testing.T) {
	f := newAgentSecretFixture(t)
	ctx := context.Background()
	sealed, e := f.store.SealAgentJobSecret(ctx, f.claim, f.fingerprint, f.binding, f.key)
	if e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"agent", "job", "execution", "policy", "source", "repository", "native-id", "config", "expiry", "start-window", "corruption", "recipient"} {
		t.Run(field, func(t *testing.T) {
			offer := f.offer()
			agent, repo, config, key := f.binding.AgentID(), f.binding.NativeRepositoryID(), f.binding.NativeConfigSHA256(), f.agentKey
			cipher := append([]byte(nil), sealed...)
			now := time.Now().UTC()
			switch field {
			case "start-window":
				offer.StartBefore = time.Now().Add(time.Minute)
			case "agent":
				agent = "other-agent"
			case "job":
				offer.JobID = "other-job"
			case "execution":
				offer.ExecutionID = strings.Repeat("b", 32)
			case "policy":
				offer.PolicyID = "other-policy"
			case "source":
				offer.SourceID = "other-source"
			case "repository":
				offer.RepositoryID = "other-repo"
			case "native-id":
				repo = strings.Repeat("b", 64)
			case "config":
				config = strings.Repeat("c", 64)
			case "expiry":
				now = offer.LeaseUntil
			case "corruption":
				cipher[len(cipher)-1] ^= 1
			case "recipient":
				path := filepath.Join(t.TempDir(), "other-keys")
				if e := secrets.InitializeIdentity(path); e != nil {
					t.Fatal(e)
				}
				key, e = secrets.ReadIdentity(filepath.Join(path, "identity.txt"))
				if e != nil {
					t.Fatal(e)
				}
			}
			if value, e := agentgrant.Open(cipher, key, offer, agent, repo, config, now); e == nil || len(value) != 0 {
				clear(value)
				t.Fatal("mismatched grant disclosed plaintext", field)
			}
		})
	}
}

func TestAgentGrantAndOfferCarryPersistedStartWindow(t *testing.T) {
	f := newAgentSecretFixture(t, true)
	ctx := context.Background()
	now := time.Now().UTC()
	offers, err := f.store.AgentOffers(ctx, f.fingerprint, now)
	if err != nil || len(offers) != 1 || offers[0].StartBefore.IsZero() || !offers[0].StartBefore.Equal(f.claim.StartBefore) {
		t.Fatal("offer lost durable start window", err)
	}
	cipher, err := f.store.SealAgentJobSecret(ctx, f.claim, f.fingerprint, f.binding, f.key)
	if err != nil {
		t.Fatal(err)
	}
	value, err := agentgrant.Open(cipher, f.agentKey, offers[0], f.binding.AgentID(), f.binding.NativeRepositoryID(), f.binding.NativeConfigSHA256(), now)
	if err != nil || len(value) == 0 {
		t.Fatal("bound start-window grant rejected", err)
	}
	clear(value)
	for _, deadline := range []time.Time{time.Time{}, f.claim.StartBefore.Add(time.Second), f.claim.StartBefore.Add(-time.Second)} {
		altered := offers[0]
		altered.StartBefore = deadline
		if value, err = agentgrant.Open(cipher, f.agentKey, altered, f.binding.AgentID(), f.binding.NativeRepositoryID(), f.binding.NativeConfigSHA256(), now); err == nil || len(value) != 0 {
			t.Fatal("grant accepted removed or changed start window")
		}
	}
	after, err := f.store.AgentOffers(ctx, f.fingerprint, f.claim.StartBefore.Add(time.Second))
	if err != nil || len(after) != 1 || !after[0].StartBefore.Equal(f.claim.StartBefore) {
		t.Fatal("window close removed running dispatch", err)
	}
	bad := f.claim
	bad.StartBefore = time.Time{}
	if cipher, err = f.store.SealAgentJobSecret(ctx, bad, f.fingerprint, f.binding, f.key); err == nil || len(cipher) != 0 {
		t.Fatal("forged claim window released grant")
	}
}
