// Package hostpower is the contract between the console and the root helper
// urbackupos-power: restart or power off, nothing else.
package hostpower

import (
	"errors"
	"time"

	"ur-backupos/internal/identifiers"
)

const (
	Restart = "restart"
	Off     = "off"

	Accepted = "accepted" // the system is going down
	Failed   = "failed"

	// MaxAge bounds how old a request may be when the helper reads it.
	MaxAge = time.Minute
)

// BusyError is the reason the helper gives while a system task runs.
const BusyError = "a system task is still running"

// Request belongs to one boot: a request that is left over never acts again.
type Request struct {
	Action string    `json:"action"`
	Actor  string    `json:"actor"`
	BootID string    `json:"boot_id"`
	At     time.Time `json:"at"`
}

type Status struct {
	Action string    `json:"action"`
	Actor  string    `json:"actor"`
	State  string    `json:"state"`
	BootID string    `json:"boot_id"`
	At     time.Time `json:"at"`
	Error  string    `json:"error,omitempty"`
}

// Check validates a request for the running boot.
func (r Request) Check(bootID string, now time.Time) error {
	if (r.Action != Restart && r.Action != Off) || !identifiers.Valid(r.Actor) {
		return errors.New("invalid request")
	}
	age := now.Sub(r.At)
	if bootID == "" || r.BootID != bootID || age < -5*time.Second || age > MaxAge {
		return errors.New("request is outdated")
	}
	return nil
}
