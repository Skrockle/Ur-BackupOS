package state

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"time"

	"filippo.io/age"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/auditwire"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/strictjson"
)

const maxVaultSecrets = 256
const maxVaultVersions = 1024
const maxSecretVersions = 32
const MaxSecretBytes = agentwire.MaxRepositorySecretBytes

var errVault = errors.New("vault operation rejected")
var vaultTables = []string{"vault_config", "vault_secrets", "vault_versions", "vault_events"}
var vaultSchema = map[string]string{
	"vault_config":   `CREATE TABLE vault_config (id INTEGER PRIMARY KEY NOT NULL CHECK(id=1), recipient TEXT NOT NULL CHECK(length(recipient)<=128), recovery_pending INTEGER NOT NULL CHECK(recovery_pending IN (0,1))) STRICT`,
	"vault_secrets":  `CREATE TABLE vault_secrets (id TEXT PRIMARY KEY NOT NULL CHECK(length(id) BETWEEN 1 AND 64), source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE RESTRICT, repository_id TEXT NOT NULL REFERENCES targets(id) ON DELETE RESTRICT, purpose TEXT NOT NULL CHECK(purpose IN ('restic-password','s3-access-key','s3-secret-key')), current_version INTEGER NOT NULL CHECK(current_version BETWEEN 1 AND 32), UNIQUE(repository_id,purpose)) STRICT`,
	"vault_versions": `CREATE TABLE vault_versions (secret_id TEXT NOT NULL REFERENCES vault_secrets(id) ON DELETE RESTRICT, version INTEGER NOT NULL CHECK(version BETWEEN 1 AND 32), ciphertext BLOB NOT NULL CHECK(length(ciphertext) BETWEEN 1 AND 32768), PRIMARY KEY(secret_id,version)) STRICT`,
	"vault_events":   `CREATE TABLE vault_events (seq INTEGER PRIMARY KEY NOT NULL, occurred INTEGER NOT NULL CHECK(occurred>0), actor TEXT NOT NULL CHECK(length(actor) BETWEEN 1 AND 64), subject TEXT NOT NULL CHECK(length(subject)<=64), job_id TEXT NOT NULL CHECK(length(job_id)<=64), action TEXT NOT NULL CHECK(action IN ('vault.initialized','vault.rekeyed','secret.stored','metadata.read','audit.read','secret.released','recovery.prepared','recovery.completed','recovery.staged')), accepted INTEGER NOT NULL CHECK(accepted IN (0,1))) STRICT`,
}

// VaultCaller MUST originate from verified server bindings. Bootstrap comes
// only from private configuration, never from wire input. Local owner authority
// is reserved for the stopped-server CLI, which owns the exclusive store lock.
type VaultCaller struct {
	Principal   access.Principal
	Fingerprint string
	Bootstrap   bool
	local       bool
	job         *Claim
}

func LocalVaultCaller() VaultCaller {
	return VaultCaller{Principal: access.Principal{ID: "local-admin", Role: access.Administrator}, local: true}
}

type VaultSecret struct {
	ID           string `json:"id"`
	SourceID     string `json:"source_id"`
	RepositoryID string `json:"repository_id"`
	Purpose      string `json:"purpose"`
	Version      int    `json:"version"`
}
type VaultReference struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}
type VaultEvent = auditwire.VaultEvent

type vaultEnvelope struct {
	Format int         `json:"format"`
	Secret VaultSecret `json:"secret"`
	Value  []byte      `json:"value"`
}

func validSecret(m VaultSecret) bool {
	return validID(m.ID) && validID(m.SourceID) && validID(m.RepositoryID) && (m.Purpose == "restic-password" || m.Purpose == "s3-access-key" || m.Purpose == "s3-secret-key")
}
func canonicalRecipient(text string) bool {
	key, err := age.ParseX25519Recipient(text)
	return err == nil && key.String() == text
}
func migrateVaultTx(ctx context.Context, tx *sql.Tx) error {
	for _, name := range vaultTables {
		if _, err := tx.ExecContext(ctx, tablesV4[name]); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "PRAGMA user_version=4")
	return err
}

func vaultActor(ctx context.Context, tx *sql.Tx, c VaultCaller, now time.Time) (access.Principal, error) {
	if c.job != nil {
		if c.local || c.Bootstrap {
			return access.Principal{}, errVault
		}
		if c.Fingerprint != "" {
			principal, e := authenticateIdentity(ctx, tx, c.Fingerprint, now)
			if e != nil || principal.Role != access.Agent || c.Principal.Role != access.Agent || principal.ID != c.Principal.ID {
				return access.Principal{}, errVault
			}
			return principal, nil
		}
		return access.Principal{ID: "job-worker"}, nil
	}
	if c.local && c.Principal.ID == "local-admin" && c.Principal.Role == access.Administrator && c.Principal.Validate() == nil && c.Fingerprint == "" && !c.Bootstrap {
		return c.Principal, nil
	}
	if c.local || c.Principal.ID == "local-admin" || c.Principal.Validate() != nil || !validFingerprint(c.Fingerprint) {
		return access.Principal{}, errVault
	}
	if c.Bootstrap {
		return c.Principal, nil
	}
	actual, err := authenticateIdentity(ctx, tx, c.Fingerprint, now)
	if err != nil || actual.ID != c.Principal.ID {
		return access.Principal{}, errVault
	}
	return actual, nil
}
func vaultEvent(ctx context.Context, tx *sql.Tx, actor, subject, job, action string, accepted bool, now time.Time) error {
	if err := vaultRoom(ctx, tx, action, 1); err != nil {
		return err
	}
	if !validID(actor) {
		actor = "unverified"
	}
	if subject != "" && !validID(subject) {
		subject = "invalid"
	}
	if job != "" && !validID(job) {
		job = "invalid"
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO vault_events(occurred,actor,subject,job_id,action,accepted) VALUES(?,?,?,?,?,?)", now.Unix(), actor, subject, job, action, accepted)
	return err
}

// A failed operation rolls back its savepoint but commits a bounded sanitized
// denial. An audit/commit failure never releases plaintext or confirms a write.
func (s *Store) vaultOperation(ctx context.Context, c VaultCaller, action, subject string, fn func(context.Context, *sql.Tx, access.Principal) error) error {
	return s.vaultOperationGuarded(ctx, c, action, subject, nil, fn)
}

// A guard rejects read-only recovery before even a denial event can be written.
func (s *Store) vaultOperationGuarded(ctx context.Context, c VaultCaller, action, subject string, before func(context.Context, *sql.Tx) error, fn func(context.Context, *sql.Tx, access.Principal) error) error {
	var decision error
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if before != nil {
			if err := before(ctx, tx); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		if !validTime(now) {
			return errVault
		}
		actor, authErr := vaultActor(ctx, tx, c, now)
		originalActor := actor
		originalActor.SourceIDs = slices.Clone(actor.SourceIDs)
		originalActor.RepositoryIDs = slices.Clone(actor.RepositoryIDs)
		// A job actor is meaningful only while its current claim and all
		// resource locks remain valid in this same transaction. Individual
		// operations must still check their own scope and dispatch rules.
		if authErr == nil && c.job != nil {
			if _, err := s.checkedClaim(ctx, tx, *c.job, now); err != nil {
				authErr = errVault
			}
		}
		if _, err := tx.ExecContext(ctx, "SAVEPOINT vault_operation"); err != nil {
			return err
		}
		decision = authErr
		if decision == nil {
			decision = fn(ctx, tx, actor)
		}
		// Cryptographic or filesystem work in fn may outlast the lease. Never
		// commit an accepted release using only the earlier authorization check.
		if decision == nil && c.job != nil {
			now := time.Now().UTC()
			if _, err := s.checkedClaim(ctx, tx, *c.job, now); err != nil {
				decision = errVault
			}
		}
		// Managed identities can expire during work even though SQLite
		// serializes revocation. Preserve the role and full object scopes used
		// by the operation as well as the certificate binding.
		if decision == nil && c.Fingerprint != "" && !c.Bootstrap {
			fresh, err := vaultActor(ctx, tx, c, time.Now().UTC())
			if err != nil || !samePrincipal(fresh, originalActor) {
				decision = errVault
			}
		}
		if decision != nil {
			if _, err := tx.ExecContext(ctx, "ROLLBACK TO vault_operation"); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "RELEASE vault_operation"); err != nil {
			return err
		}
		id := actor.ID
		if id == "" {
			id = c.Principal.ID
		}
		job := ""
		if c.job != nil {
			job = c.job.ID
		}
		if action == "restore.requested" || action == "catalog.requested" || action == "retention.requested" {
			job = ""
			if decision == nil {
				var count int
				table := "restore_requests"
				if action == "catalog.requested" {
					table = "catalog_requests"
				} else if action == "retention.requested" {
					table = "prune_requests"
				}
				if tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE job_id=?", subject).Scan(&count) != nil || count != 1 {
					return errVault
				}
				job = subject
			}
		}
		// Read-only metadata/audit polling does not consume the change ledger.
		// Evidence remains readable at quota; no plaintext release uses this path.
		if (action == "audit.read" || action == "metadata.read") && decision == nil {
			return nil
		}
		return vaultEvent(ctx, tx, id, subject, job, action, decision == nil, now)
	})
	if err != nil || decision != nil {
		return errVault
	}
	return nil
}
func vaultConfig(ctx context.Context, db schemaReader) (string, error) {
	var recipient string
	var pending int
	if err := db.QueryRowContext(ctx, "SELECT recipient,recovery_pending FROM vault_config WHERE id=1").Scan(&recipient, &pending); err != nil || pending != 0 || !canonicalRecipient(recipient) {
		return "", errVault
	}
	return recipient, nil
}
func (s *Store) InitializeVault(ctx context.Context, c VaultCaller, recipientFile string) error {
	return s.vaultOperation(ctx, c, "vault.initialized", "", func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if p.Role != access.Administrator {
			return errVault
		}
		recipient, err := secrets.ReadRecipient(recipientFile)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO vault_config VALUES(1,?,0)", recipient)
		return err
	})
}
func readVaultSecret(ctx context.Context, db schemaReader, id string) (VaultSecret, error) {
	var m VaultSecret
	err := db.QueryRowContext(ctx, "SELECT id,source_id,repository_id,purpose,current_version FROM vault_secrets WHERE id=?", id).Scan(&m.ID, &m.SourceID, &m.RepositoryID, &m.Purpose, &m.Version)
	return m, err
}

// RekeyVault changes the encryption recipient atomically for every retained
// value version. Existing exports still need their old keys; nothing is deleted.
func (s *Store) RekeyVault(ctx context.Context, c VaultCaller, identityFile, recipientFile string) error {
	return s.vaultOperation(ctx, c, "vault.rekeyed", "", func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if p.Role != access.Administrator {
			return errVault
		}
		current, err := vaultConfig(ctx, tx)
		if err != nil {
			return err
		}
		identity, err := secrets.ReadIdentity(identityFile)
		if err != nil {
			return err
		}
		key, err := age.ParseX25519Identity(identity)
		if err != nil || key.Recipient().String() != current {
			return errVault
		}
		recipient, err := secrets.ReadRecipient(recipientFile)
		if err != nil || recipient == current {
			return errVault
		}
		versions, err := allVaultVersions(ctx, tx)
		if err != nil {
			return err
		}
		for _, m := range versions {
			value, err := decryptVaultVersion(ctx, tx, m, identity)
			if err != nil {
				return err
			}
			plain, err := json.Marshal(vaultEnvelope{Format: 1, Secret: m, Value: value})
			clear(value)
			if err != nil {
				return err
			}
			ciphertext, err := secrets.Seal(plain, recipient)
			clear(plain)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE vault_versions SET ciphertext=? WHERE secret_id=? AND version=?", ciphertext, m.ID, m.Version); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE vault_config SET recipient=? WHERE id=1", recipient)
		return err
	})
}
func (s *Store) PutVaultSecret(ctx context.Context, c VaultCaller, m VaultSecret, expected int, value []byte) error {
	return s.vaultOperation(ctx, c, "secret.stored", m.ID, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if p.Role != access.Administrator || !validSecret(m) || m.Version != 0 || expected < 0 || expected >= maxSecretVersions || len(value) < 1 || len(value) > MaxSecretBytes {
			return errVault
		}
		recipient, err := vaultConfig(ctx, tx)
		if err != nil {
			return err
		}
		var kind string
		if err = tx.QueryRowContext(ctx, "SELECT kind FROM targets WHERE id=?", m.RepositoryID).Scan(&kind); err != nil || (m.Purpose != "restic-password" && kind != "s3") {
			return errVault
		}
		var count int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM vault_versions").Scan(&count); err != nil || count >= maxVaultVersions {
			return errVault
		}
		current, err := readVaultSecret(ctx, tx, m.ID)
		if expected == 0 {
			if err != sql.ErrNoRows {
				return errVault
			}
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM vault_secrets").Scan(&count); err != nil || count >= maxVaultSecrets {
				return errVault
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO vault_secrets VALUES(?,?,?,?,1)", m.ID, m.SourceID, m.RepositoryID, m.Purpose); err != nil {
				return err
			}
		} else {
			if err != nil || current.Version != expected || current.SourceID != m.SourceID || current.RepositoryID != m.RepositoryID || current.Purpose != m.Purpose {
				return errVault
			}
			if _, err = tx.ExecContext(ctx, "UPDATE vault_secrets SET current_version=? WHERE id=?", expected+1, m.ID); err != nil {
				return err
			}
		}
		m.Version = expected + 1
		plain, err := json.Marshal(vaultEnvelope{Format: 1, Secret: m, Value: value})
		if err != nil {
			return err
		}
		defer clear(plain)
		encrypted, err := secrets.Seal(plain, recipient)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO vault_versions VALUES(?,?,?)", m.ID, m.Version, encrypted)
		return err
	})
}
func metadataAllowed(p access.Principal, m VaultSecret) bool {
	return (p.Role == access.Administrator || p.Role == access.Auditor || p.Role == access.BackupOperator) && p.Allows(access.ReadObject, access.Scope{SourceID: m.SourceID, RepositoryIDs: []string{m.RepositoryID}})
}
func (s *Store) ListVault(ctx context.Context, c VaultCaller) ([]VaultSecret, error) {
	var out []VaultSecret
	err := s.vaultOperation(ctx, c, "metadata.read", "", func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if p.Role != access.Administrator && p.Role != access.Auditor && p.Role != access.BackupOperator {
			return errVault
		}
		rows, err := tx.QueryContext(ctx, "SELECT id,source_id,repository_id,purpose,current_version FROM vault_secrets ORDER BY id LIMIT 257")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m VaultSecret
			if err = rows.Scan(&m.ID, &m.SourceID, &m.RepositoryID, &m.Purpose, &m.Version); err != nil {
				return err
			}
			if metadataAllowed(p, m) {
				if !validSecret(m) || m.Version < 1 || m.Version > maxSecretVersions {
					return errVault
				}
				out = append(out, m)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// maxAuditRead is how many entries one read returns at most.
const maxAuditRead = 8192

// AuditQuery selects entries of a security ledger, newest first.
type AuditQuery struct {
	Before int64  // only entries below this sequence; 0 for all
	Prefix string // of the object or the job
	Skip   int
	Limit  int // at most 8192
}

func (q AuditQuery) valid() bool {
	return q.Before >= 0 && q.Skip >= 0 && q.Limit >= 1 && q.Limit <= maxAuditRead && (q.Prefix == "" || validID(q.Prefix))
}

// VaultAudit returns the newest entries that the caller may see, oldest first.
// VaultAuditPage reaches the earlier ones.
func (s *Store) VaultAudit(ctx context.Context, c VaultCaller) ([]VaultEvent, error) {
	out, _, err := s.VaultAuditPage(ctx, c, AuditQuery{Limit: maxAuditRead})
	slices.Reverse(out)
	return out, err
}

// VaultAuditPage returns the selected entries and how many match in total.
// The plain list of an administrator reads only what it returns; a search and
// the limited view of an auditor go through the ledger.
func (s *Store) VaultAuditPage(ctx context.Context, c VaultCaller, q AuditQuery) ([]VaultEvent, int, error) {
	if !q.valid() {
		return nil, 0, errVault
	}
	var out []VaultEvent
	total := 0
	err := s.vaultOperation(ctx, c, "audit.read", "", func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if p.Role != access.Administrator && p.Role != access.Auditor {
			return errVault
		}
		var first, last int64
		if err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT min(seq) FROM vault_events),1),coalesce((SELECT max(seq) FROM vault_events),0)").Scan(&first, &last); err != nil {
			return err
		}
		if q.Before > 0 {
			last = min(last, q.Before-1)
		}
		skip, limit := q.Skip, int64(-1)
		plain := p.Role == access.Administrator && q.Prefix == ""
		if plain {
			total = int(max(last-first+1, 0))
			last, skip, limit = last-int64(skip), 0, int64(q.Limit)
		}
		rows, err := tx.QueryContext(ctx, `SELECT e.seq,e.occurred,e.actor,e.subject,e.job_id,e.action,e.accepted,coalesce(s.source_id,''),coalesce(s.repository_id,''),coalesce(p.source_id,''),coalesce(p.target_id,'') FROM vault_events e LEFT JOIN vault_secrets s ON s.id=e.subject LEFT JOIN jobs j ON j.id=e.job_id LEFT JOIN policies p ON p.id=j.policy_id WHERE e.seq<=? AND (?='' OR substr(e.subject,1,length(?))=? OR substr(e.job_id,1,length(?))=?) ORDER BY e.seq DESC LIMIT ?`, last, q.Prefix, q.Prefix, q.Prefix, q.Prefix, q.Prefix, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		seen := 0
		for rows.Next() {
			var e VaultEvent
			var stamp int64
			var source, repo, jobSource, jobRepo string
			if err = rows.Scan(&e.Sequence, &stamp, &e.Actor, &e.Subject, &e.JobID, &e.Action, &e.Accepted, &source, &repo, &jobSource, &jobRepo); err != nil {
				return err
			}
			e.Occurred = time.Unix(stamp, 0).UTC()
			if !validVaultEvent(e) {
				return errVault
			}
			// Global event subjects may coincide with secret IDs. Only actual
			// secret actions inherit the referenced secret scope.
			scoped := e.Action == "secret.stored" || e.Action == "secret.released" || e.Action == "metadata.read"
			jobScoped := (e.Action == "restore.requested" || e.Action == "catalog.requested") && e.Accepted && e.JobID != "" && metadataAllowed(p, VaultSecret{SourceID: jobSource, RepositoryID: jobRepo})
			if p.Role == access.Administrator || jobScoped || (scoped && metadataAllowed(p, VaultSecret{SourceID: source, RepositoryID: repo})) {
				seen++
				if seen > skip && len(out) < q.Limit {
					out = append(out, e)
				}
			}
		}
		if !plain {
			total = seen
		}
		return rows.Err()
	})
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func decryptVaultVersion(ctx context.Context, db schemaReader, m VaultSecret, identity string) ([]byte, error) {
	var ciphertext []byte
	if err := db.QueryRowContext(ctx, "SELECT ciphertext FROM vault_versions WHERE secret_id=? AND version=?", m.ID, m.Version).Scan(&ciphertext); err != nil {
		return nil, errVault
	}
	plain, err := secrets.Unseal(ciphertext, identity)
	if err != nil {
		return nil, errVault
	}
	defer clear(plain)
	var envelope vaultEnvelope
	if strictjson.Decode(plain, &envelope) != nil || envelope.Format != 1 || envelope.Secret != m || len(envelope.Value) < 1 || len(envelope.Value) > MaxSecretBytes {
		clear(envelope.Value)
		return nil, errVault
	}
	return envelope.Value, nil
}
func (s *Store) UseJobSecret(ctx context.Context, c Claim, ref VaultReference, identityFile string, consume func(io.Reader) error) error {
	var plain []byte
	defer func() { clear(plain) }()
	err := s.vaultOperation(ctx, VaultCaller{job: &c}, "secret.released", ref.ID, func(ctx context.Context, tx *sql.Tx, _ access.Principal) error {
		if consume == nil || !validID(ref.ID) || ref.Version < 1 || ref.Version > maxSecretVersions {
			return errVault
		}
		if _, err := vaultConfig(ctx, tx); err != nil {
			return err
		}
		actual, err := s.checkedClaim(ctx, tx, c, time.Now().UTC())
		if err != nil {
			return err
		}
		m, err := readVaultSecret(ctx, tx, ref.ID)
		if err != nil {
			return err
		}
		m.Version = ref.Version
		var source, repo string
		if err = tx.QueryRowContext(ctx, "SELECT source_id,target_id FROM policies WHERE id=?", actual.PolicyID).Scan(&source, &repo); err != nil || m.SourceID != source || (m.RepositoryID != repo && m.RepositoryID != actual.ArchiveTargetID) {
			return errVault
		}
		identity, err := secrets.ReadIdentity(identityFile)
		if err != nil {
			return err
		}
		plain, err = decryptVaultVersion(ctx, tx, m, identity)
		return err
	})
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errVault
	}
	if err = consume(bytes.NewReader(plain)); err != nil {
		return errors.New("backend secret consumer failed")
	}
	return nil
}

// UseOwnerSecret releases one vault secret to the local adapter owner without
// a job claim: the opaque value flows exclusively through the vault under the
// local owner's authority, never argv, URLs or logs (SEC-008). The caller
// owns the identity file.
func (s *Store) UseOwnerSecret(ctx context.Context, ref VaultReference, identityFile string, consume func(io.Reader) error) error {
	var plain []byte
	defer func() { clear(plain) }()
	err := s.vaultOperation(ctx, LocalVaultCaller(), "secret.released", ref.ID, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if consume == nil || !validID(ref.ID) || ref.Version < 1 || ref.Version > maxSecretVersions {
			return errVault
		}
		if _, err := vaultConfig(ctx, tx); err != nil {
			return err
		}
		m, err := readVaultSecret(ctx, tx, ref.ID)
		if err != nil {
			return err
		}
		m.Version = ref.Version
		if !metadataAllowed(p, m) {
			return errVault
		}
		identity, err := secrets.ReadIdentity(identityFile)
		if err != nil {
			return err
		}
		plain, err = decryptVaultVersion(ctx, tx, m, identity)
		return err
	})
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errVault
	}
	if err = consume(bytes.NewReader(plain)); err != nil {
		return errors.New("backend secret consumer failed")
	}
	return nil
}

func (s *Store) VaultRecoveryPending(ctx context.Context) (bool, error) {
	pending := false
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var n int
		err := tx.QueryRowContext(ctx, "SELECT recovery_pending FROM vault_config WHERE id=1").Scan(&n)
		if err == sql.ErrNoRows {
			return nil
		}
		pending = n != 0
		return err
	})
	return pending, err
}

func validVaultEvent(e VaultEvent) bool { return auditwire.VaultValid(e) }

func validateVault(ctx context.Context, db schemaReader) error {
	for _, limit := range []struct {
		name string
		n    int64
	}{{"vault_config", 1}, {"vault_secrets", maxVaultSecrets}, {"vault_versions", maxVaultVersions}, {"vault_events", maxVaultEvents}} {
		var count int64
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+limit.name).Scan(&count); err != nil || count > limit.n {
			return errVault
		}
	}
	var configCount, secretCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM vault_config").Scan(&configCount); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM vault_secrets").Scan(&secretCount); err != nil || configCount == 0 && secretCount != 0 {
		return errVault
	}
	if configCount != 0 {
		var recipient string
		var pending int
		if err := db.QueryRowContext(ctx, "SELECT recipient,recovery_pending FROM vault_config WHERE id=1").Scan(&recipient, &pending); err != nil || !canonicalRecipient(recipient) || pending < 0 || pending > 1 {
			return errVault
		}
	}
	rows, err := db.QueryContext(ctx, "SELECT s.id,s.source_id,s.repository_id,s.purpose,s.current_version,count(v.version),min(v.version),max(v.version) FROM vault_secrets s LEFT JOIN vault_versions v ON v.secret_id=s.id GROUP BY s.id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var m VaultSecret
		var count, min, max int
		if err = rows.Scan(&m.ID, &m.SourceID, &m.RepositoryID, &m.Purpose, &m.Version, &count, &min, &max); err != nil || !validSecret(m) || count != m.Version || min != 1 || max != m.Version {
			return errVault
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, "SELECT seq,occurred,actor,subject,job_id,action,accepted FROM vault_events ORDER BY seq")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e VaultEvent
		var stamp int64
		if err = rows.Scan(&e.Sequence, &stamp, &e.Actor, &e.Subject, &e.JobID, &e.Action, &e.Accepted); err != nil {
			return err
		}
		e.Occurred = time.Unix(stamp, 0).UTC()
		if !validVaultEvent(e) {
			return errVault
		}
	}
	return rows.Err()
}
