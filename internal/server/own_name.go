package server

import (
	"net"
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

// movedTo is the address of this page once the appliance is called name. It is
// empty when the browser did not use the old name, which stops working.
func movedTo(host, name string) string {
	used, port, err := net.SplitHostPort(strings.ToLower(host))
	old, ok := systemName()
	if err != nil || !ok || name == old || !slices.Contains(OwnNames(), used) {
		return ""
	}
	return "https://" + name + strings.TrimPrefix(used, old) + ":" + port + "/admin/system/host"
}

// OwnNames are the names of the appliance in the local network.
func OwnNames() []string {
	name, ok := systemName()
	if !ok {
		return nil
	}
	return []string{name, name + ".local"}
}
