package server

import (
	"slices"
	"strconv"
	"strings"

	"ur-backupos/internal/hostsetup"
)

// systemName is replaced by tests.
var systemName = hostsetup.SystemName

// ownName reports whether host is this appliance by name: the plain name,
// which only the local network can resolve, or the one under .local. Neither
// can be registered by anyone, so a foreign page cannot point one of its own
// names here.
func ownName(host string, port uint16) bool {
	name, ok := strings.CutSuffix(strings.ToLower(host), ":"+strconv.Itoa(int(port)))
	return ok && slices.Contains(OwnNames(), name)
}

// OwnNames are the names of the appliance in the local network.
func OwnNames() []string {
	name, ok := systemName()
	if !ok {
		return nil
	}
	return []string{name, name + ".local"}
}
