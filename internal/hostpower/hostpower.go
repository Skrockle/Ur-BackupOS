// Package hostpower is the contract between the console and the root helper
// urbackupos-power: restart or power off the system, or restart one of three
// services. Nothing else.
package hostpower

import (
	"errors"
	"strings"
	"time"

	"ur-backupos/internal/identifiers"
)

const (
	Restart = "restart"
	Off     = "off"

	// Restarts of one service. The names are the whole choice; the unit
	// behind each is fixed in Unit.
	RestartServer  = "restart-server"
	RestartStorage = "restart-storage"
	RestartTime    = "restart-time"

	Accepted = "accepted" // the system is going down, or the service restarts
	Done     = "done"     // the service runs again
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

// Unit is the service an action restarts, empty for the system itself.
func Unit(action string) string {
	switch action {
	case RestartServer:
		return "urbackupos-server.service"
	case RestartStorage:
		return "rustfs.service"
	case RestartTime:
		return "chronyd.service"
	}
	return ""
}

// Check validates a request for the running boot.
func (r Request) Check(bootID string, now time.Time) error {
	if (r.Action != Restart && r.Action != Off && Unit(r.Action) == "") || !identifiers.Valid(r.Actor) {
		return errors.New("invalid request")
	}
	age := now.Sub(r.At)
	if bootID == "" || r.BootID != bootID || age < -5*time.Second || age > MaxAge {
		return errors.New("request is outdated")
	}
	return nil
}

// BusyUnits must be at rest before the system goes down: an interrupted run
// would leave work half done.
var BusyUnits = []string{"urbackupos-pool.service", "urbackupos-pool-source.service", "urbackupos-quota.service", "urbackupos-network.service", "urbackupos-firewall.service", "urbackupos-host.service", "urbackupos-setup.service", "urbackupos-sysupdate.service", "urbackupos-config-restore.service"}

// Busy reads the answer of "systemctl is-active" for BusyUnits. It prints one
// state per unit and fails when none is active, so only the answer counts.
func Busy(answer string) (busy, known bool) {
	states := strings.Fields(answer)
	for _, s := range states {
		busy = busy || (s != "inactive" && s != "failed")
	}
	return busy, len(states) == len(BusyUnits)
}
