// Package poolusage is the contract between the console and the root helper
// `urbackupos-quota usage`: what the storage engine of the appliance says about
// the buckets of its computers. The helper takes no request; the server only
// reads the last status.
package poolusage

import (
	"errors"
	"time"

	"ur-backupos/internal/restic"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

const (
	// StatusFile is written by the helper only and gone after a restart.
	StatusFile = "/run/urbackupos-usage/status.json"
	// Lifetime covers more than three missed runs of the timer.
	Lifetime = 2 * time.Hour
	// MaxBuckets bounds one round.
	MaxBuckets = 64

	maxStatus = 64 << 10
)

// Status is one round through all buckets.
type Status struct {
	At      time.Time `json:"at"`
	Buckets []Bucket  `json:"buckets"`
}

// Bucket is one bucket as the engine reported it. What it did not report stays
// empty; a quota of 0 means that there is none.
type Bucket struct {
	Name       string  `json:"name"`
	SizeBytes  *uint64 `json:"size_bytes,omitempty"`
	Objects    *uint64 `json:"objects,omitempty"`
	QuotaBytes *uint64 `json:"quota_bytes,omitempty"`
	LockMode   string  `json:"lock_mode,omitempty"`
	LockDays   *int    `json:"lock_days,omitempty"`
	Versioning string  `json:"versioning,omitempty"`
}

// Valid checks the bounds of a list of buckets.
func Valid(buckets []Bucket) bool {
	names := map[string]bool{}
	for _, b := range buckets {
		if !restic.S3BucketValid(b.Name) || names[b.Name] || (b.LockMode != "" && b.LockMode != "COMPLIANCE" && b.LockMode != "GOVERNANCE") ||
			(b.LockDays != nil && (*b.LockDays < 1 || *b.LockDays > 36500)) || (b.Versioning != "" && b.Versioning != "Enabled" && b.Versioning != "Suspended") {
			return false
		}
		names[b.Name] = true
	}
	return len(buckets) <= MaxBuckets
}

// Read returns the last status, unless it is too old to say anything.
func Read(path string, now time.Time) (Status, error) {
	data, err := spool.Read(path, maxStatus)
	if err != nil {
		return Status{}, err
	}
	var s Status
	if strictjson.Decode(data, &s) != nil || !Valid(s.Buckets) {
		return Status{}, errors.New("invalid usage status")
	}
	if age := now.Sub(s.At); age > Lifetime || age < -time.Minute {
		return Status{}, errors.New("usage status is out of date")
	}
	return s, nil
}
