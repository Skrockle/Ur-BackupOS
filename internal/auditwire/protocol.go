// Package auditwire contains bounded, secret-free metadata contracts. TLS and
// independently administered storage provide authenticity, not the content hash.
package auditwire

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"ur-backupos/internal/identifiers"
)

const MaxBody = 4 << 20
const MaxEvents = 8192
const MaxSequence = 1000000000

type VaultEvent struct {
	Sequence int       `json:"sequence"`
	Occurred time.Time `json:"occurred"`
	Actor    string    `json:"actor"`
	Subject  string    `json:"subject"`
	JobID    string    `json:"job_id,omitempty"`
	Action   string    `json:"action"`
	Accepted bool      `json:"accepted"`
}
type IdentityEvent struct {
	Sequence int64  `json:"sequence"`
	Occurred int64  `json:"occurred"`
	Actor    string `json:"actor"`
	Subject  string `json:"subject"`
	Action   string `json:"action"`
}
type Batch struct {
	Format       int             `json:"format"`
	Instance     string          `json:"instance"`
	Epoch        int64           `json:"epoch"`
	ID           string          `json:"id"`
	BaseVault    int64           `json:"base_vault"`
	BaseIdentity int64           `json:"base_identity"`
	Vault        []VaultEvent    `json:"vault"`
	Identity     []IdentityEvent `json:"identity"`
}
type Receipt struct {
	Instance        string `json:"instance"`
	Epoch           int64  `json:"epoch"`
	ID              string `json:"id"`
	Digest          string `json:"digest"`
	VaultThrough    int64  `json:"vault_through"`
	IdentityThrough int64  `json:"identity_through"`
}
type RecoveryRequest struct {
	Instance     string `json:"instance"`
	SourceEpoch  int64  `json:"source_epoch"`
	RestoreID    string `json:"restore_id"`
	Snapshot     string `json:"snapshot"`
	Admin        string `json:"admin"`
	Writer       string `json:"writer"`
	BaseVault    int64  `json:"base_vault"`
	BaseIdentity int64  `json:"base_identity"`
}
type Grant struct {
	Authority string `json:"authority"`
	RecoveryRequest
	ID    string `json:"id"`
	Epoch int64  `json:"epoch"`
}
type Head struct {
	Instance        string `json:"instance"`
	Epoch           int64  `json:"epoch"`
	Writer          string `json:"writer"`
	VaultThrough    int64  `json:"vault_through"`
	IdentityThrough int64  `json:"identity_through"`
	Grant           *Grant `json:"grant,omitempty"`
}

func NewID() string { b := make([]byte, 16); _, _ = rand.Read(b); return hex.EncodeToString(b) }
func Hex(s string, n int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == n && hex.EncodeToString(b) == s
}
func Time(t time.Time) bool {
	return !t.Before(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) && t.Before(time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC))
}
func VaultValid(e VaultEvent) bool {
	if e.Sequence < 1 || e.Sequence > MaxSequence || !Time(e.Occurred) || !identifiers.Valid(e.Actor) || (e.Subject != "" && !identifiers.Valid(e.Subject)) || (e.JobID != "" && !identifiers.Valid(e.JobID)) {
		return false
	}
	switch e.Action {
	case "restore.requested", "catalog.requested", "retention.requested":
		return e.Subject != "" && ((e.Accepted && e.JobID == e.Subject) || (!e.Accepted && e.JobID == ""))
	case "system.requested", "system.completed":
		return e.Subject != ""
	case "configuration.pool-created", "configuration.source-created", "configuration.target-created", "configuration.plan-created", "vault.initialized", "vault.rekeyed", "secret.stored", "metadata.read", "audit.read", "secret.released", "recovery.prepared", "recovery.completed", "recovery.staged", "browser.login", "browser.logout", "identity.denied", "retention.pinned", "retention.unpinned", "pki.ca-prepared", "pki.ca-completed", "pki.issue-prepared", "pki.issue-completed":
		return true
	}
	return false
}
func IdentityValid(e IdentityEvent) bool {
	if e.Sequence < 1 || e.Sequence > MaxSequence || !Time(time.Unix(e.Occurred, 0)) || !identifiers.Valid(e.Actor) || !identifiers.Valid(e.Subject) {
		return false
	}
	switch e.Action {
	case "identity.invited", "identity.enrolled", "credential.rotation-prepared", "credential.rotated", "identity.revoked":
		return true
	}
	return false
}
func seq(n int64) bool { return n >= 0 && n <= MaxSequence }
func (b Batch) Valid() bool {
	if b.Format != 1 || !Hex(b.Instance, 16) || !Hex(b.ID, 16) || b.Epoch < 1 || b.Epoch > 1000000 || !seq(b.BaseVault) || !seq(b.BaseIdentity) || len(b.Vault) > MaxEvents || len(b.Identity) > MaxEvents || len(b.Vault)+len(b.Identity) == 0 {
		return false
	}
	for i, e := range b.Vault {
		if !VaultValid(e) || int64(e.Sequence) != b.BaseVault+int64(i)+1 {
			return false
		}
	}
	for i, e := range b.Identity {
		if !IdentityValid(e) || e.Sequence != b.BaseIdentity+int64(i)+1 {
			return false
		}
	}
	return true
}
func (b Batch) Through() (int64, int64) {
	return b.BaseVault + int64(len(b.Vault)), b.BaseIdentity + int64(len(b.Identity))
}
func (r RecoveryRequest) Valid() bool {
	return Hex(r.Instance, 16) && Hex(r.RestoreID, 16) && Hex(r.Snapshot, 32) && Hex(r.Admin, 32) && Hex(r.Writer, 32) && r.Admin != r.Writer && r.SourceEpoch > 0 && r.SourceEpoch <= 1000000 && seq(r.BaseVault) && seq(r.BaseIdentity)
}
func (h Head) Valid() bool {
	if !Hex(h.Instance, 16) || !Hex(h.Writer, 32) || h.Epoch < 1 || h.Epoch > 1000000 || !seq(h.VaultThrough) || !seq(h.IdentityThrough) {
		return false
	}
	return h.Grant == nil || (h.Grant.RecoveryRequest.Valid() && Hex(h.Grant.Authority, 32) && Hex(h.Grant.ID, 16) && h.Grant.Epoch == h.Epoch && h.Grant.Instance == h.Instance && h.Grant.Writer == h.Writer)
}
func Digest(v any) (string, []byte, error) {
	data, err := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), data, err
}
