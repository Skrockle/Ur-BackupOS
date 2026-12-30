package server

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restic"
	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/strictjson"
)

const storageObservationLifetime = 15 * time.Minute
const maxStorageSlots = storageprov.MaxPoolDisks

// maxStorageFile leaves room for that many devices.
const maxStorageFile = 512 << 10

type storageObservation struct {
	Version    int              `json:"version"`
	ObservedAt time.Time        `json:"observed_at"`
	Capacity   *storageCapacity `json:"capacity"`
	Devices    []storageDevice  `json:"devices"`
	Heal       *struct {
		CheckedAt time.Time `json:"checked_at"`
		Result    string    `json:"result"`
	} `json:"heal"`
	// Pool is the optional storage engine view, only valid in version 3. It
	// carries what the engine reported without credentials: health, quorum
	// and the erasure set layout. Anything absent is unknown, never assumed.
	Pool *storagePool `json:"pool,omitempty"`
}

type storageCapacity struct {
	Total *uint64 `json:"total_bytes"`
	Free  *uint64 `json:"free_bytes"`
}

type storagePool struct {
	Engine            string       `json:"engine"`
	Version           string       `json:"version"`
	Ready             *bool        `json:"ready"`
	ReadQuorum        *bool        `json:"read_quorum"`
	WriteQuorum       *bool        `json:"write_quorum"`
	MissingDrives     *int         `json:"missing_drives"`
	UnavailableDrives *int         `json:"unavailable_drives"`
	Sets              []storageSet `json:"sets"`
	// Engine reported usage, only present when a read-only engine account
	// supplied it. Absent means unknown.
	Buckets      *uint64 `json:"buckets,omitempty"`
	Objects      *uint64 `json:"objects,omitempty"`
	DataBytes    *uint64 `json:"data_bytes,omitempty"`
	UsableBytes  *uint64 `json:"usable_bytes,omitempty"`
	UsedRawBytes *uint64 `json:"used_raw_bytes,omitempty"`
	// Buckets carries per-bucket engine facts, only what the read-only
	// account could read. An absent field is unknown, never zero.
	BucketDetails []storageBucket `json:"bucket_details,omitempty"`
	// Recovery is the engine's replacement recovery view
	// (/rustfs/admin/v4/heal/replacement-recovery) plus drives that report
	// online without an engine identity. Absent means not read.
	Recovery *storageRecovery `json:"recovery,omitempty"`
}

type storageRecovery struct {
	Definitive         bool                    `json:"definitive"`
	Records            []storageRecoveryRecord `json:"records"`
	Blocked            []storageRecoveryBlock  `json:"blocked"`
	UnidentifiedDrives *int                    `json:"unidentified_drives,omitempty"`
}

// storageRecoveryRecord is one durable replacement generation.
type storageRecoveryRecord struct {
	State   string `json:"state"`
	Targets int    `json:"targets"`
	Reason  string `json:"reason,omitempty"`
}

// storageRecoveryBlock is one generation the engine could not verify.
type storageRecoveryBlock struct {
	Reason          string    `json:"reason"`
	Since           time.Time `json:"since"`
	ReservesTargets bool      `json:"reserves_targets"`
}

var recoveryStates = []string{"waiting_for_replacement", "running", "incomplete", "unrecoverable", "cleanup_pending", "completed", "unknown"}

// validRecoveryReason allows a short printable engine reason; the page
// escapes it, the bound keeps a hostile engine from filling the page.
func validRecoveryReason(r string) bool {
	if len(r) > 160 {
		return false
	}
	for _, c := range r {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func validRecovery(r *storageRecovery, observed time.Time) bool {
	if len(r.Records) > 16 || len(r.Blocked) > 16 || (r.UnidentifiedDrives != nil && (*r.UnidentifiedDrives < 0 || *r.UnidentifiedDrives > maxStorageSlots)) {
		return false
	}
	for _, rec := range r.Records {
		if !slices.Contains(recoveryStates, rec.State) || rec.Targets < 0 || rec.Targets > maxStorageSlots || !validRecoveryReason(rec.Reason) {
			return false
		}
	}
	for _, b := range r.Blocked {
		if b.Reason == "" || !validRecoveryReason(b.Reason) || !validStorageTime(b.Since, observed) {
			return false
		}
	}
	return true
}

// storageBucket is one bucket as the engine reported it.
type storageBucket struct {
	Name       string  `json:"name"`
	SizeBytes  *uint64 `json:"size_bytes,omitempty"`
	Objects    *uint64 `json:"objects,omitempty"`
	QuotaBytes *uint64 `json:"quota_bytes,omitempty"`
	LockMode   string  `json:"lock_mode,omitempty"`
	LockDays   *int    `json:"lock_days,omitempty"`
	Versioning string  `json:"versioning,omitempty"`
}

const maxStorageBuckets = 64

// storageSet is one erasure set: its member slots and, only when confirmed
// live by the engine, its parity count.
type storageSet struct {
	Slots  []int `json:"slots"`
	Parity *int  `json:"parity,omitempty"`
}

type storageDevice struct {
	Slot        int    `json:"slot"`
	State       string `json:"state"`
	Replacement *bool  `json:"replacement"`
	// Optional detail, only valid in observation version 2. Values are
	// reported facts of the local observer; absent means unknown.
	SizeBytes *uint64 `json:"size_bytes,omitempty"`
	FreeBytes *uint64 `json:"free_bytes,omitempty"`
	Model     string  `json:"model,omitempty"`
	// Measured throughput in bytes per second from two kernel counter
	// samples. Absent means not measured.
	ReadBps  *uint64 `json:"read_bps,omitempty"`
	WriteBps *uint64 `json:"write_bps,omitempty"`
	// Name and Serial are known for the pool disks of the appliance, not from
	// an observation file.
	Name   string `json:"-"`
	Serial string `json:"-"`
}

func readStorageObservation(path string) (storageObservation, error) {
	var obs storageObservation
	reject := errors.New("storage observation unavailable")
	// This is a locally provisioned input, not a path supplied by HTTP. Recheck
	// its private directory and file on every read so no cached data survives failure.
	canonical, err := privatefs.Destination(path)
	if err != nil || canonical != path {
		return obs, reject
	}
	info, err := os.Lstat(filepath.Dir(path))
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return obs, reject
	}
	data, err := privatefs.ReadPrivate(path, maxStorageFile)
	if err != nil || strictjson.Decode(data, &obs) != nil || (obs.Version < 1 || obs.Version > 3) || !validStorageTime(obs.ObservedAt, time.Now()) || len(obs.Devices) > maxStorageSlots {
		return storageObservation{}, reject
	}
	if c := obs.Capacity; c != nil && (c.Total == nil || c.Free == nil || *c.Total == 0 || *c.Free > *c.Total) {
		return storageObservation{}, reject
	}
	seen := [maxStorageSlots + 1]bool{}
	for _, d := range obs.Devices {
		if d.Slot < 1 || d.Slot > maxStorageSlots || seen[d.Slot] || d.Replacement == nil || (d.State != "online" && d.State != "missing" && d.State != "unknown") {
			return storageObservation{}, reject
		}
		if obs.Version == 1 && (d.SizeBytes != nil || d.FreeBytes != nil || d.Model != "") {
			return storageObservation{}, reject
		}
		if obs.Version == 1 && (d.ReadBps != nil || d.WriteBps != nil) {
			return storageObservation{}, reject
		}
		if (d.ReadBps != nil && *d.ReadBps > 1<<40) || (d.WriteBps != nil && *d.WriteBps > 1<<40) {
			return storageObservation{}, reject
		}
		if (d.SizeBytes != nil && *d.SizeBytes == 0) || (d.FreeBytes != nil && (d.SizeBytes == nil || *d.FreeBytes > *d.SizeBytes)) || !validDiskModel(d.Model) {
			return storageObservation{}, reject
		}
		seen[d.Slot] = true
	}
	if h := obs.Heal; h != nil && (!validStorageTime(h.CheckedAt, obs.ObservedAt) || (h.Result != "verified" && h.Result != "incomplete")) {
		return storageObservation{}, reject
	}
	if obs.Pool != nil && !validStoragePool(obs) {
		return storageObservation{}, reject
	}
	slices.SortFunc(obs.Devices, func(a, b storageDevice) int { return a.Slot - b.Slot })
	return obs, nil
}

func validStorageTime(at, until time.Time) bool {
	_, offset := at.Zone()
	return at.Year() >= 2000 && offset == 0 && !at.After(until)
}

// validDiskModel allows only a short printable ASCII label, never markup or
// control characters from a device string.
func validDiskModel(m string) bool {
	if len(m) > 64 {
		return false
	}
	for _, r := range m {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == ' ' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// validStoragePool bounds the pool block: version 3 only, plain labels, every
// set member an observed slot used by exactly one set.
func validStoragePool(obs storageObservation) bool {
	p := obs.Pool
	if obs.Version != 3 || !validDiskModel(p.Engine) || !validDiskModel(p.Version) || len(p.Sets) > maxStorageSlots/2 {
		return false
	}
	if p.UsableBytes != nil && p.UsedRawBytes != nil && *p.UsedRawBytes > *p.UsableBytes*2 {
		return false
	}
	for _, c := range []*int{p.MissingDrives, p.UnavailableDrives} {
		if c != nil && (*c < 0 || *c > maxStorageSlots) {
			return false
		}
	}
	if len(p.BucketDetails) > maxStorageBuckets {
		return false
	}
	if p.Recovery != nil && !validRecovery(p.Recovery, obs.ObservedAt) {
		return false
	}
	names := map[string]bool{}
	for _, b := range p.BucketDetails {
		if !restic.S3BucketValid(b.Name) || names[b.Name] || (b.LockMode != "" && b.LockMode != "COMPLIANCE" && b.LockMode != "GOVERNANCE") ||
			(b.LockDays != nil && (*b.LockDays < 1 || *b.LockDays > 36500)) || (b.Versioning != "" && b.Versioning != "Enabled" && b.Versioning != "Suspended") {
			return false
		}
		names[b.Name] = true
	}
	known := map[int]bool{}
	for _, d := range obs.Devices {
		known[d.Slot] = true
	}
	used := map[int]bool{}
	for _, set := range p.Sets {
		if len(set.Slots) < 2 || len(set.Slots) > maxStorageSlots {
			return false
		}
		if set.Parity != nil && (*set.Parity < 1 || *set.Parity > len(set.Slots)/2) {
			return false
		}
		for _, slot := range set.Slots {
			if !known[slot] || used[slot] {
				return false
			}
			used[slot] = true
		}
	}
	return true
}
