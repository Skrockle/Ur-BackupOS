// Package diskhealth is the contract between the console and the root helper
// urbackupos-disks: what the disks of the appliance say about themselves
// (SMART). The helper takes no request; the server only reads the last status.
package diskhealth

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

const (
	// StatusFile is written by the helper only and gone after a restart.
	StatusFile = "/run/urbackupos-disks/status.json"
	// Lifetime covers more than three missed runs of the timer.
	Lifetime = 2 * time.Hour

	maxDisks  = 64
	maxStatus = 64 << 10
	maxModel  = 64
	// Some disks pack several counters into one raw value. What is larger is
	// not a number of sectors.
	maxCount = 1 << 32
)

// Status is one round through all disks.
type Status struct {
	At    time.Time `json:"at"`
	Disks []Disk    `json:"disks"`
}

// Disk is what one disk reported. A value it did not report stays empty.
type Disk struct {
	Serial string `json:"serial,omitempty"`
	Model  string `json:"model,omitempty"`
	// System marks the disk the appliance runs from.
	System bool `json:"system,omitempty"`
	// Asleep: the disk was left alone, the values are those of At.
	Asleep bool `json:"asleep,omitempty"`
	// At is when the values were read; without it there are none.
	At time.Time `json:"at,omitzero"`
	// Passed is the verdict of the disk itself.
	Passed      *bool   `json:"passed,omitempty"`
	Temperature *int    `json:"temperature,omitempty"`
	Hours       *uint64 `json:"hours,omitempty"`
	// Replaced sectors were taken out of use, unreadable ones may hold data.
	Replaced   *uint64 `json:"replaced,omitempty"`
	Unreadable *uint64 `json:"unreadable,omitempty"`
	// Worn is the used share of the expected life in percent; it can exceed 100.
	Worn *int `json:"worn,omitempty"`
}

type Verdict string

const (
	Unknown Verdict = "unknown"
	Good    Verdict = "good"
	Worse   Verdict = "worse"   // still works, but lost sectors or is worn out
	Failing Verdict = "failing" // expects its own failure
)

func (d Disk) Verdict() Verdict {
	above := func(n *uint64) bool { return n != nil && *n > 0 }
	switch {
	case d.Passed != nil && !*d.Passed:
		return Failing
	case above(d.Replaced), above(d.Unreadable), d.Worn != nil && *d.Worn >= 100:
		return Worse
	case d.Passed != nil:
		return Good
	}
	return Unknown
}

// Read returns the last status, unless it is too old to say anything.
func Read(path string, now time.Time) (Status, error) {
	var s Status
	data, err := spool.Read(path, maxStatus)
	if err != nil {
		return s, err
	}
	if strictjson.Decode(data, &s) != nil || len(s.Disks) > maxDisks {
		return Status{}, errors.New("invalid disk status")
	}
	if age := now.Sub(s.At); age > Lifetime || age < -time.Minute {
		return Status{}, errors.New("disk status is out of date")
	}
	return s, nil
}

var modelName = regexp.MustCompile(`[^A-Za-z0-9 ._/()+-]+`)

// Parse takes the few values the console shows out of the JSON of smartctl.
func Parse(report []byte, at time.Time) (Disk, error) {
	var r struct {
		Model     string `json:"model_name"`
		ScsiModel string `json:"scsi_model_name"`
		Status    struct {
			Passed *bool `json:"passed"`
		} `json:"smart_status"`
		Temperature struct {
			Current *int `json:"current"`
		} `json:"temperature"`
		PowerOn struct {
			Hours *uint64 `json:"hours"`
		} `json:"power_on_time"`
		ATA struct {
			Table []struct {
				ID  int `json:"id"`
				Raw struct {
					Value uint64 `json:"value"`
				} `json:"raw"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`
		NVMe struct {
			Used   *int    `json:"percentage_used"`
			Errors *uint64 `json:"media_errors"`
		} `json:"nvme_smart_health_information_log"`
		Grown *uint64 `json:"scsi_grown_defect_list"`
		Worn  *int    `json:"scsi_percentage_used_endurance_indicator"`
	}
	if err := json.Unmarshal(report, &r); err != nil {
		return Disk{}, errors.New("invalid disk report")
	}
	d := Disk{Model: r.Model, Passed: r.Status.Passed, Replaced: count(r.Grown), Unreadable: count(r.NVMe.Errors), Worn: r.NVMe.Used, Hours: r.PowerOn.Hours}
	if d.Model == "" {
		d.Model = r.ScsiModel
	}
	d.Model = strings.TrimSpace(modelName.ReplaceAllString(d.Model, " "))
	if len(d.Model) > maxModel {
		d.Model = d.Model[:maxModel]
	}
	if d.Worn == nil {
		d.Worn = r.Worn
	}
	if d.Worn != nil && (*d.Worn < 0 || *d.Worn > 255) {
		d.Worn = nil
	}
	// Disks without a sensor report 0 or nonsense.
	if t := r.Temperature.Current; t != nil && *t > 0 && *t < 150 {
		d.Temperature = t
	}
	for _, a := range r.ATA.Table {
		n := count(&a.Raw.Value)
		switch {
		case n == nil:
		case a.ID == 5:
			d.Replaced = n
		case a.ID == 197 || a.ID == 198:
			// Both count the same sectors, one of them only in a self-test.
			if d.Unreadable == nil || *n > *d.Unreadable {
				d.Unreadable = n
			}
		}
	}
	if d.Passed != nil || d.Temperature != nil || d.Hours != nil {
		d.At = at
	}
	return d, nil
}

func count(n *uint64) *uint64 {
	if n == nil || *n >= maxCount {
		return nil
	}
	return n
}
