package rustfsiam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/restic"
)

// Limits of one bucket quota and of the sources the appliance helper manages.
const (
	MinBucketQuota  = 1_000_000_000
	MaxBucketQuota  = 1_000_000_000_000_000
	MaxRetention    = 365 // days; a compliance lock cannot be shortened
	MaxPoolSources  = 32
	policyNameStart = "ubos-src-"
)

// ErrUserExists reports that the source already has an engine user. Its keys
// are only replaced when the request says that nobody holds them.
var ErrUserExists = errors.New("source already has an engine user")

// StorageSpec is one source on the storage engine, without any vault or state.
type StorageSpec struct {
	SourceID      string
	Endpoint      string
	CACertPath    string
	RetentionDays int
	QuotaBytes    uint64
	ReplaceUser   bool
}

// Valid checks everything the helper accepts from the unprivileged server.
func (s StorageSpec) Valid() bool {
	return identifiers.Valid(s.SourceID) && len(s.SourceID) <= maxSourceID && restic.S3EndpointValid(s.Endpoint) &&
		s.RetentionDays >= 1 && s.RetentionDays <= MaxRetention && s.QuotaBytes >= MinBucketQuota && s.QuotaBytes <= MaxBucketQuota
}

// SourceBucket derives the bucket name of one source. IDs that are no valid
// bucket name use their digest; the two prefixes keep both forms apart.
func SourceBucket(source string) string {
	if name := "ubos-s-" + source; restic.S3BucketValid(name) {
		return name
	}
	return "ubos-h-" + digestHex(source)[:40]
}

// EnsureStorage creates or completes bucket, quota, policy and user of one
// source and returns fresh keys. Everything that exists is checked, never
// replaced: a different lock, quota or policy is an error. The bucket and its
// quota exist before the first user, so no key ever works without the limit.
func (p Provisioner) EnsureStorage(ctx context.Context, spec StorageSpec, progress func(string)) (SourceKeys, error) {
	if !spec.Valid() || p.Admin == nil || len(p.MaintenanceAccess) < 1 || len(p.MaintenanceSecret) < 1 {
		return SourceKeys{}, ErrProvision
	}
	policy, bucket := PolicyName(spec.SourceID), SourceBucket(spec.SourceID)
	document := SourcePolicy(bucket, "")
	progress("check")
	policies, err := p.Admin.Policies(ctx)
	if err != nil {
		return SourceKeys{}, err
	}
	existing, known := policies[policy]
	if known && !sameJSON(existing, document) {
		return SourceKeys{}, step("engine policy of this source has a different content")
	}
	if !known {
		sources := 0
		for name := range policies {
			if strings.HasPrefix(name, policyNameStart) {
				sources++
			}
		}
		if sources >= MaxPoolSources {
			return SourceKeys{}, step("too many sources on this pool")
		}
	}
	if !known {
		// The engine refuses a new bucket while a disk is missing, but what it
		// keeps of the attempt makes the bucket name unusable for good.
		complete, err := p.Admin.DisksComplete(ctx)
		if err != nil {
			return SourceKeys{}, err
		}
		if !complete {
			return SourceKeys{}, step("a new source needs all disks of the pool; a disk is missing")
		}
	}
	users, err := p.Admin.Users(ctx)
	if err != nil {
		return SourceKeys{}, err
	}
	var old []string
	for access, bound := range users {
		if bound == policy || bound == "" && strings.HasPrefix(access, sourceMark(spec.SourceID)) {
			old = append(old, access)
		}
	}
	if len(old) > 0 && !spec.ReplaceUser {
		return SourceKeys{}, ErrUserExists
	}
	progress("bucket")
	ensure := p.BucketEnsure
	if ensure == nil {
		ensure = restic.EnsureS3Bucket
	}
	contract := restic.S3ObjectLockContract{Mode: "COMPLIANCE", Days: spec.RetentionDays}
	if err = ensure(ctx, spec.Endpoint, spec.CACertPath, p.MaintenanceAccess, p.MaintenanceSecret, bucket, contract, !known); err != nil {
		switch {
		case errors.Is(err, restic.ErrS3BucketInUse):
			return SourceKeys{}, step("a bucket with data already exists under the name of this source")
		case errors.Is(err, restic.ErrS3BucketLock):
			return SourceKeys{}, step("bucket has a different object lock")
		}
		// The engine text may quote the maintenance access key.
		return SourceKeys{}, step("bucket with object lock could not be created or checked")
	}
	progress("quota")
	quota, err := p.Admin.BucketQuota(ctx, bucket)
	if err != nil {
		return SourceKeys{}, err
	}
	if quota == 0 {
		if err = p.Admin.SetBucketQuota(ctx, bucket, spec.QuotaBytes); err != nil {
			return SourceKeys{}, err
		}
		if quota, err = p.Admin.BucketQuota(ctx, bucket); err != nil {
			return SourceKeys{}, err
		}
	}
	if quota != spec.QuotaBytes {
		return SourceKeys{}, step("bucket has a different quota")
	}
	progress("policy")
	if !known {
		if err = p.Admin.AddPolicy(ctx, policy, document); err != nil {
			return SourceKeys{}, err
		}
	}
	progress("user")
	for _, access := range old {
		if err = p.Admin.RemoveUser(ctx, access); err != nil {
			return SourceKeys{}, err
		}
	}
	return p.createUser(ctx, spec.SourceID, policy)
}

// sameJSON compares two documents independent of field order and spacing.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	left, errA := json.Marshal(x)
	right, errB := json.Marshal(y)
	return errA == nil && errB == nil && bytes.Equal(left, right)
}
