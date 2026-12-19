package rustfsiam

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

// ErrProvision rejects a request before anything is changed, or reports a
// step that failed after the engine changes were rolled back.
var ErrProvision = errors.New("s3 source provisioning rejected")

func step(what string) error { return fmt.Errorf("%w: %s", ErrProvision, what) }

// Request names one source, its S3 target and the bucket layout. Credentials
// are never part of the request.
type Request struct {
	SourceID     string                      `json:"source_id"`
	RepositoryID string                      `json:"repository_id"`
	Endpoint     string                      `json:"s3_endpoint"`
	CACertPath   string                      `json:"ca_cert_path"`
	Bucket       string                      `json:"s3_bucket"`
	Prefix       string                      `json:"s3_prefix,omitempty"`
	ObjectLock   restic.S3ObjectLockContract `json:"s3_object_lock"`
}

// Result is the binding fragment for the S3 job section: vault references,
// never values.
type Result struct {
	SourceID     string                      `json:"source_id"`
	RepositoryID string                      `json:"repository_id"`
	Policy       string                      `json:"rustfs_policy"`
	Endpoint     string                      `json:"s3_endpoint"`
	Bucket       string                      `json:"s3_bucket"`
	Prefix       string                      `json:"s3_prefix,omitempty"`
	AccessKey    state.VaultReference        `json:"s3_access_key"`
	SecretKey    state.VaultReference        `json:"s3_secret_key"`
	ObjectLock   restic.S3ObjectLockContract `json:"s3_object_lock"`
}

// PolicyName, AccessKeySecretID and SecretKeySecretID derive the fixed names
// of one source, so a second run for the same source is refused instead of
// creating a parallel identity.
func PolicyName(source string) string        { return "ubos-src-" + source }
func AccessKeySecretID(source string) string { return "s3-ak-" + source }
func SecretKeySecretID(source string) string { return "s3-sk-" + source }

// maxSourceID keeps every derived vault ID within the identifier limit.
const maxSourceID = 58

// Store is the part of the state store provisioning needs.
type Store interface {
	Snapshot(context.Context) (state.Snapshot, error)
	ListVault(context.Context, state.VaultCaller) ([]state.VaultSecret, error)
	PutVaultSecret(context.Context, state.VaultCaller, state.VaultSecret, int, []byte) error
}

// Provisioner carries the maintenance identity. BucketProvision replaces the
// bucket step in tests; nil uses restic.ProvisionS3Bucket.
type Provisioner struct {
	Admin             *Admin
	MaintenanceAccess []byte
	MaintenanceSecret []byte
	BucketProvision   func(ctx context.Context, endpoint, caPath string, access, secret []byte, bucket string, contract restic.S3ObjectLockContract) error
	Random            func([]byte) (int, error)
}

func validRequest(r Request) bool {
	return identifiers.Valid(r.SourceID) && len(r.SourceID) <= maxSourceID && identifiers.Valid(r.RepositoryID) &&
		restic.S3BucketValid(r.Bucket) && restic.S3PrefixValid(r.Prefix) && restic.S3EndpointValid(r.Endpoint) &&
		restic.S3ObjectLockContractValid(r.ObjectLock)
}

func randomHex(read func([]byte) (int, error), n int) (string, error) {
	seed := make([]byte, n)
	defer clear(seed)
	if _, err := read(seed); err != nil {
		return "", err
	}
	return hex.EncodeToString(seed), nil
}

// Provision creates the per-source identity: bucket with object lock (or a
// verified existing one), the append-only policy, an enabled user bound to it
// and both keys in the vault. Any failure after the first engine change removes
// the user and the policy again; the bucket stays (it may hold locked data).
func (p Provisioner) Provision(ctx context.Context, store Store, r Request) (res Result, err error) {
	if !validRequest(r) || p.Admin == nil || len(p.MaintenanceAccess) < 1 || len(p.MaintenanceSecret) < 1 {
		return res, ErrProvision
	}
	snap, err := store.Snapshot(ctx)
	if err != nil {
		return res, step("state unavailable")
	}
	var sourceOK, targetOK bool
	for _, s := range snap.Sources {
		sourceOK = sourceOK || s.ID == r.SourceID
	}
	for _, t := range snap.Targets {
		targetOK = targetOK || (t.ID == r.RepositoryID && t.Kind == "s3")
	}
	if !sourceOK || !targetOK {
		return res, step("source or S3 target not registered")
	}
	caller := state.LocalVaultCaller()
	vault, err := store.ListVault(ctx, caller)
	if err != nil {
		return res, step("vault unavailable")
	}
	for _, s := range vault {
		if s.ID == AccessKeySecretID(r.SourceID) || s.ID == SecretKeySecretID(r.SourceID) {
			return res, step("source already has S3 keys in the vault")
		}
	}
	policy := PolicyName(r.SourceID)
	exists, err := p.Admin.PolicyExists(ctx, policy)
	if err != nil {
		return res, err
	}
	if exists {
		return res, step("engine policy " + policy + " already exists")
	}
	bucket := p.BucketProvision
	if bucket == nil {
		bucket = restic.ProvisionS3Bucket
	}
	if err = bucket(ctx, r.Endpoint, r.CACertPath, p.MaintenanceAccess, p.MaintenanceSecret, r.Bucket, r.ObjectLock); err != nil {
		return res, fmt.Errorf("%w: bucket with object lock: %v", ErrProvision, err)
	}
	read := p.Random
	if read == nil {
		read = rand.Read
	}
	suffix, err := randomHex(read, 8)
	if err != nil {
		return res, ErrProvision
	}
	accessKey := "ubos" + suffix
	secretText, err := randomHex(read, 20)
	if err != nil {
		return res, ErrProvision
	}
	secretKey := []byte(secretText)
	defer clear(secretKey)

	var policyAdded, userAdded bool
	defer func() {
		if err == nil {
			return
		}
		// Roll back with a fresh bound: the caller's context may be the
		// reason for the failure.
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if userAdded {
			err = errors.Join(err, p.Admin.RemoveUser(cleanup, accessKey))
		}
		if policyAdded {
			err = errors.Join(err, p.Admin.RemovePolicy(cleanup, policy))
		}
	}()
	if err = p.Admin.AddPolicy(ctx, policy, SourcePolicy(r.Bucket, r.Prefix)); err != nil {
		return res, err
	}
	policyAdded = true
	taken, err := p.Admin.UserExists(ctx, accessKey)
	if err != nil {
		return res, err
	}
	if taken {
		err = step("generated access key already taken")
		return res, err
	}
	if err = p.Admin.AddUser(ctx, accessKey, secretKey); err != nil {
		return res, err
	}
	userAdded = true
	if err = p.Admin.AttachPolicy(ctx, accessKey, policy); err != nil {
		return res, err
	}
	bound, err := p.Admin.UserPolicy(ctx, accessKey)
	if err != nil {
		return res, err
	}
	if bound != policy {
		err = step("engine reports a different policy for the new user")
		return res, err
	}
	ak := state.VaultSecret{ID: AccessKeySecretID(r.SourceID), SourceID: r.SourceID, RepositoryID: r.RepositoryID, Purpose: "s3-access-key"}
	sk := state.VaultSecret{ID: SecretKeySecretID(r.SourceID), SourceID: r.SourceID, RepositoryID: r.RepositoryID, Purpose: "s3-secret-key"}
	if err = store.PutVaultSecret(ctx, caller, ak, 0, []byte(accessKey)); err != nil {
		err = step("storing the access key in the vault")
		return res, err
	}
	if err = store.PutVaultSecret(ctx, caller, sk, 0, secretKey); err != nil {
		err = step("storing the secret key in the vault (access key entry " + ak.ID + " stays and must be replaced)")
		return res, err
	}
	return Result{SourceID: r.SourceID, RepositoryID: r.RepositoryID, Policy: policy, Endpoint: r.Endpoint, Bucket: r.Bucket, Prefix: r.Prefix,
		AccessKey: state.VaultReference{ID: ak.ID, Version: 1}, SecretKey: state.VaultReference{ID: sk.ID, Version: 1}, ObjectLock: r.ObjectLock}, nil
}
