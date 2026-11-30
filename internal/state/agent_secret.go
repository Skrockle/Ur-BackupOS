package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/secrets"
)

// SealAgentJobSecret is an INTERNAL controller-owner operation, not an HTTP
// permission check or lookup by a client-supplied recipient/secret reference.
// Bindings originate only from immutable private controller configuration.
func (s *Store) SealAgentJobSecret(ctx context.Context, c Claim, fingerprint string, binding agentbinding.Binding, identityFile string) ([]byte, error) {
	if !binding.Valid() || !validFingerprint(fingerprint) {
		return nil, errVault
	}
	var ciphertext []byte
	before := func(ctx context.Context, tx *sql.Tx) error {
		var pending int
		if tx.QueryRowContext(ctx, "SELECT coalesce(max(recovery_pending),0) FROM vault_config").Scan(&pending) != nil || pending != 0 {
			return errVault
		}
		return nil
	}
	err := s.vaultOperationGuarded(ctx, VaultCaller{job: &c, Fingerprint: fingerprint, Principal: access.Principal{ID: binding.AgentID(), Role: access.Agent}}, "secret.released", binding.SecretID(), before, func(ctx context.Context, tx *sql.Tx, principal access.Principal) error {
		now := time.Now().UTC()
		current, e := s.checkedClaim(ctx, tx, c, now)
		if e != nil || current.Kind != "backup" || current.State != "running" || current.PolicyID != binding.PolicyID() || principal.ID != binding.AgentID() {
			return errVault
		}
		var identity, epoch, policy, job string
		var sequence int64
		var digest, observation string
		if tx.QueryRowContext(ctx, "SELECT identity_id,owner_epoch,policy_id,job_id,last_sequence,observation_hash,observation_json FROM agent_dispatches WHERE execution_id=?", current.ExecutionID).Scan(&identity, &epoch, &policy, &job, &sequence, &digest, &observation) != nil || identity != principal.ID || epoch != current.Epoch || policy != current.PolicyID || job != current.ID {
			return errVault
		}
		previous, e := checkedDispatchObservation(sequence, digest, observation, current.ID, current.ExecutionID)
		if e != nil || previous.Phase == "failed" || previous.Phase == "awaiting_reconciliation" || previous.Phase == "ended" {
			return errVault
		}
		var source, repository string
		if tx.QueryRowContext(ctx, "SELECT source_id,target_id FROM policies WHERE id=?", current.PolicyID).Scan(&source, &repository) != nil || source != binding.SourceID() || repository != binding.RepositoryID() || !principal.Allows(access.NativeRepository, access.Scope{SourceID: source, RepositoryIDs: []string{repository}}) {
			return errVault
		}
		m, e := readVaultSecret(ctx, tx, binding.SecretID())
		if e != nil || m.SourceID != source || m.RepositoryID != repository || m.Purpose != "restic-password" {
			return errVault
		}
		m.Version = binding.SecretVersion()
		key, e := secrets.ReadIdentity(identityFile)
		if e != nil {
			return errVault
		}
		plain, e := decryptVaultVersion(ctx, tx, m, key)
		if e != nil {
			return errVault
		}
		defer clear(plain)
		offer := agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: current.ID, ExecutionID: current.ExecutionID, PolicyID: current.PolicyID, SourceID: source, RepositoryID: repository, Operation: "backup", LeaseUntil: current.LeaseUntil, StartBefore: current.StartBefore}
		payload, e := json.Marshal(agentwire.SecretPayload{Format: 1, AgentID: principal.ID, Offer: offer, Purpose: "restic-password", NativeRepositoryID: binding.NativeRepositoryID(), NativeConfigSHA256: binding.NativeConfigSHA256(), Value: plain})
		if e != nil {
			return errVault
		}
		defer clear(payload)
		ciphertext, e = secrets.Seal(payload, binding.Recipient())
		if e != nil {
			return errVault
		}
		// Authorization/expiry must still hold at the end of the cryptographic
		// work, before the shared audit transaction can authorize delivery.
		if _, e = s.checkedClaim(ctx, tx, c, time.Now().UTC()); e != nil {
			return errVault
		}
		fresh, e := authenticateIdentity(ctx, tx, fingerprint, time.Now().UTC())
		if e != nil || fresh.ID != principal.ID || fresh.Role != access.Agent {
			return errVault
		}
		return nil
	})
	if err != nil || ctx.Err() != nil {
		clear(ciphertext)
		return nil, errVault
	}
	return ciphertext, nil
}
