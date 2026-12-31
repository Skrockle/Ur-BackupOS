package server

import (
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

// A request to a root helper stays in its spool directory, and the helper
// writes its answer next to it. A request that is newer than the answer is
// therefore still open. That holds after a reload and a restart of the server
// without another record of it.
const (
	handoffWorking = "working"
	handoffSilent  = "silent" // no answer in the time a helper needs
	handoffWait    = time.Minute
	// networkWait is longer: the helper waits for an address from DHCP.
	networkWait = 2 * time.Minute
	// freshResult is how long a page says what the last change came to.
	freshResult  = 10 * time.Minute
	helperSilent = "Der Helfer antwortet nicht. Protokoll prüfen."
)

func handoffStage(dir string, wait time.Duration, now time.Time) string {
	asked, err := os.Lstat(filepath.Join(dir, "request.json"))
	if err != nil {
		return ""
	}
	if answer, err := os.Lstat(filepath.Join(dir, "status.json")); err == nil && !asked.ModTime().After(answer.ModTime()) {
		return ""
	}
	if now.Sub(asked.ModTime()) < wait {
		return handoffWorking
	}
	return handoffSilent
}

// handoffRequest reads back what was asked for, so that the form shows it
// until the answer is there.
func handoffRequest(dir string, into any) bool {
	data, err := spool.Read(filepath.Join(dir, "request.json"), 8<<10)
	return err == nil && strictjson.Decode(data, into) == nil
}

func (h *firewallHandoff) spool() string {
	if h == nil {
		return ""
	}
	return h.dir
}

func (h *hostHandoff) spool() string {
	if h == nil {
		return ""
	}
	return h.dir
}

func (h *networkHandoff) spool() string {
	if h == nil {
		return ""
	}
	return h.dir
}
