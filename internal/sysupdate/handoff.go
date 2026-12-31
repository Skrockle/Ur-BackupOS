package sysupdate

import (
	"errors"
	"time"

	"ur-backupos/internal/identifiers"
)

// Directory lies on the services partition: the uploaded package and the last
// status outlive the switch. Requests lie in Spool, because SELinux lets systemd
// watch files below /var/lib but not on the services partition.
const (
	Directory   = "/srv/ubos/update"
	Spool       = "/var/lib/urbackupos-sysupdate"
	PackageFile = "package.ubos"
	RequestFile = "request.json"
	StatusFile  = "status.json"
)

// Actions of the console.
const (
	ActionCheck   = "check"   // verify the uploaded package
	ActionPrepare = "prepare" // write it into the other slot
	ActionStart   = "start"   // switch over; the console has drained the jobs
)

// States of the last request.
const (
	Working  = "working"
	Checked  = "checked"
	Prepared = "prepared"
	Trying   = "trying"    // restarting into the new version
	Done     = "confirmed" // the new version runs and is the default
	Returned = "returned"  // the old version runs again
	Failed   = "failed"
)

// MaxAge bounds how old a request may be when the helper reads it.
const MaxAge = time.Minute

type Request struct {
	Action string    `json:"action"`
	Actor  string    `json:"actor"`
	BootID string    `json:"boot_id"`
	At     time.Time `json:"at"`
}

// Status is written by the helper only. Release is set once the package passed
// its signature check.
type Status struct {
	Action  string    `json:"action"`
	Actor   string    `json:"actor"`
	State   string    `json:"state"`
	BootID  string    `json:"boot_id"`
	At      time.Time `json:"at"`
	Release *Release  `json:"release,omitempty"`
	Reason  string    `json:"reason,omitempty"`
}

func (r Request) Check(bootID string, now time.Time) error {
	if (r.Action != ActionCheck && r.Action != ActionPrepare && r.Action != ActionStart && r.Action != ActionStable && r.Action != ActionDev) || !identifiers.Valid(r.Actor) {
		return errors.New("invalid request")
	}
	if age := now.Sub(r.At); bootID == "" || r.BootID != bootID || age < -5*time.Second || age > MaxAge {
		return errors.New("request is outdated")
	}
	return nil
}

// Reason is the stable word for a refusal; the console explains it.
func Reason(err error) string {
	for word, known := range map[string]error{
		"not-newer": ErrNotNewer, "too-old": ErrTooOld, "schema": ErrSchema, "restic": ErrRestic, "rustfs": ErrRustFS, "base": ErrBase,
		"package": ErrPackage, "signature": ErrSignature, "expired": ErrExpired, "no-trust": ErrNoTrust, "channel": ErrChannel, "busy": ErrBusy,
	} {
		if errors.Is(err, known) {
			return word
		}
	}
	return "internal"
}

// ErrBusy: another system task or running jobs stand in the way.
var ErrBusy = errors.New("the system is busy")
