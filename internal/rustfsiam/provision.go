package rustfsiam

import (
	"context"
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

// StepError is an ErrProvision with a fixed text that never quotes the engine.
type StepError string

func (e StepError) Error() string { return ErrProvision.Error() + ": " + string(e) }
func (StepError) Unwrap() error   { return ErrProvision }

func step(what string) error { return StepError(what) }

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
func PolicyName(source string) string        { return policyNameStart + source }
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
// bucket step in tests; nil uses restic.ProvisionS3Bucket, and for
// EnsureStorage restic.EnsureS3Bucket.
type Provisioner struct {
	Admin             *Admin
	MaintenanceAccess []byte
	MaintenanceSecret []byte
	BucketProvision   func(ctx context.Context, endpoint, caPath string, access, secret []byte, bucket string, contract restic.S3ObjectLockContract) error
	BucketEnsure      func(ctx context.Context, endpoint, caPath string, access, secret []byte, bucket string, contract restic.S3ObjectLockContract, requireEmpty bool) error
	Random            func([]byte) (int, error)
}

func validRequest(r Request) bool {
	return identifiers.Valid(r.SourceID) && len(r.SourceID) <= maxSourceID && identifiers.Valid(r.RepositoryID) &&
		restic.S3BucketValid(r.Bucket) && restic.S3PrefixValid(r.Prefix) && restic.S3EndpointValid(r.Endpoint) &&
		restic.S3ObjectLockContractValid(r.ObjectLock)
}

// Registered checks that the state knows the source and an S3 target.
func Registered(ctx context.Context, store Store, source, repository string) error {
	snap, err := store.Snapshot(ctx)
	if err != nil {
		return step("state unavailable")
	}
	var sourceOK, targetOK bool
	for _, s := range snap.Sources {
		sourceOK = sourceOK || s.ID == source
	}
	for _, t := range snap.Targets {
		targetOK = targetOK || (t.ID == repository && t.Kind == "s3")
	}
	if !sourceOK || !targetOK {
		return step("source or S3 target not registered")
	}
	return nil
}

// Provision creates the per-source identity: bucket with object lock (or a
// verified existing one), the append-only policy, an enabled user bound to it
// and both keys in the vault. Any failure after the first engine change removes
// the user and the policy again; the bucket stays (it may hold locked data).
func (p Provisioner) Provision(ctx context.Context, store Store, r Request) (res Result, err error) {
	if !validRequest(r) || p.Admin == nil || len(p.MaintenanceAccess) < 1 || len(p.MaintenanceSecret) < 1 {
		return res, ErrProvision
	}
	if err = Registered(ctx, store, r.SourceID, r.RepositoryID); err != nil {
		return res, err
	}
	caller := state.LocalVaultCaller()
	if _, complete, refErr := SourceKeyReferences(ctx, store, caller, r.SourceID, r.RepositoryID); refErr != nil {
		return res, refErr
	} else if complete {
		return res, step("source already has S3 keys in the vault")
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
	var keys SourceKeys
	defer func() { keys.Clear() }()
	var policyAdded bool
	defer func() {
		if err == nil {
			return
		}
		// Roll back with a fresh bound: the caller's context may be the
		// reason for the failure.
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if len(keys.Access) > 0 {
			err = errors.Join(err, p.Admin.RemoveUser(cleanup, string(keys.Access)))
		}
		if policyAdded {
			err = errors.Join(err, p.Admin.RemovePolicy(cleanup, policy))
		}
	}()
	if err = p.Admin.AddPolicy(ctx, policy, SourcePolicy(r.Bucket, r.Prefix)); err != nil {
		return res, err
	}
	policyAdded = true
	if keys, err = p.createUser(ctx, r.SourceID, policy); err != nil {
		return res, err
	}
	refs, err := StoreSourceKeys(ctx, store, caller, r.SourceID, r.RepositoryID, keys)
	if err != nil {
		return res, err
	}
	return Result{SourceID: r.SourceID, RepositoryID: r.RepositoryID, Policy: policy, Endpoint: r.Endpoint, Bucket: r.Bucket, Prefix: r.Prefix,
		AccessKey: refs.Access, SecretKey: refs.Secret, ObjectLock: r.ObjectLock}, nil
}
