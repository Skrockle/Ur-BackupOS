// Package hostsetup is the name, time zone and time servers of the appliance.
// The server checks a form with it, the root helper urbackupos-host checks the
// request again.
package hostsetup

import (
	"errors"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"time"
)

const maxServers = 4

type Setup struct {
	Name    string   `json:"name"`
	Zone    string   `json:"zone"`
	Servers []string `json:"servers,omitempty"` // empty: the default pool
}

// Default is what the image starts with.
func Default() Setup { return Setup{Name: "ubos-appliance", Zone: "UTC"} }

var (
	label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	zone  = regexp.MustCompile(`^[A-Z][A-Za-z0-9_+-]*(/[A-Za-z0-9][A-Za-z0-9_+-]*){0,2}$`)
)

// Normalize validates a setup. Nothing in it can be read as an option, a path
// or a second line by the programs that receive it.
func Normalize(s Setup) (Setup, error) {
	s.Name = strings.ToLower(strings.TrimSpace(s.Name))
	if !label.MatchString(s.Name) || strings.Trim(s.Name, "0123456789") == "" || s.Name == "localhost" {
		return Setup{}, errors.New("invalid name")
	}
	if len(s.Zone) > 64 || !zone.MatchString(s.Zone) || s.Zone == "Local" {
		return Setup{}, errors.New("invalid time zone")
	}
	if _, err := time.LoadLocation(s.Zone); err != nil {
		return Setup{}, errors.New("unknown time zone")
	}
	if len(s.Servers) > maxServers {
		return Setup{}, errors.New("too many time servers")
	}
	seen, out := map[string]bool{}, []string(nil)
	for _, raw := range s.Servers {
		server := strings.ToLower(strings.TrimSpace(raw))
		if !validServer(server) {
			return Setup{}, errors.New("invalid time server")
		}
		if !seen[server] {
			seen[server] = true
			out = append(out, server)
		}
	}
	s.Servers = out
	return s, nil
}

func validServer(s string) bool {
	if ip, err := netip.ParseAddr(s); err == nil {
		return ip.Zone() == "" && !ip.Is4In6() && !ip.IsUnspecified() && !ip.IsLoopback() && !ip.IsMulticast()
	}
	parts := strings.Split(s, ".")
	for _, part := range parts {
		if !label.MatchString(part) {
			return false
		}
	}
	// A name of digits only would be a mistyped address.
	return len(s) <= 253 && s != "localhost" && strings.Trim(parts[len(parts)-1], "0123456789") != ""
}

// Sources is the chrony source file for a normalized setup.
func Sources(s Setup) string {
	if len(s.Servers) == 0 {
		return "pool 2.rocky.pool.ntp.org iburst\n"
	}
	var b strings.Builder
	for _, server := range s.Servers {
		b.WriteString("server " + server + " iburst\n")
	}
	return b.String()
}

// SystemName is the name the system runs under, if it is one that Normalize
// accepts.
func SystemName() (string, bool) {
	data, err := os.ReadFile("/proc/sys/kernel/hostname")
	if err != nil {
		return "", false
	}
	s, err := Normalize(Setup{Name: string(data), Zone: "UTC"})
	return s.Name, err == nil
}
