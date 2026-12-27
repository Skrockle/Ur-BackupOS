// Package firewallprov is the access policy of the appliance: which networks
// may reach the web console and which the agents' port. The image refuses all
// other incoming traffic; this package only fills the chain "ubos_access" of
// its nftables table. Only the root helper urbackupos-firewall loads it.
package firewallprov

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

const (
	AgentPort = 9300
	WebPort   = 9301

	maxNetworks = 8
)

// Access says who may open one port. Without All, the networks must be named.
type Access struct {
	All      bool     `json:"all"`
	Networks []string `json:"networks,omitempty"`
}

type Policy struct {
	Web    Access `json:"web"`
	Agents Access `json:"agents"`
}

// Default is the rule of a new appliance: every network it is attached to.
func Default() Policy { return Policy{Web: Access{All: true}, Agents: Access{All: true}} }

func (a Access) normalize() (Access, error) {
	if a.All {
		if len(a.Networks) != 0 {
			return Access{}, errors.New("all networks takes no list")
		}
		return a, nil
	}
	if len(a.Networks) < 1 || len(a.Networks) > maxNetworks {
		return Access{}, errors.New("1 to 8 networks required")
	}
	seen, out := map[string]bool{}, []string{}
	for _, raw := range a.Networks {
		pre, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return Access{}, errors.New("invalid network")
		}
		pre = pre.Masked()
		ip := pre.Addr()
		if ip.Is4In6() || ip.IsUnspecified() || ip.IsMulticast() {
			return Access{}, errors.New("invalid network")
		}
		// Too wide a prefix is "all" in disguise.
		if (ip.Is4() && pre.Bits() < 8) || (ip.Is6() && pre.Bits() < 32) {
			return Access{}, errors.New("network too wide")
		}
		if s := pre.String(); !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return Access{Networks: out}, nil
}

// Normalize validates a policy and returns it with canonical networks.
func Normalize(p Policy) (Policy, error) {
	var err error
	if p.Web, err = p.Web.normalize(); err != nil {
		return Policy{}, err
	}
	if p.Agents, err = p.Agents.normalize(); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// Allows says whether an address belongs to the named networks.
func (a Access) Allows(ip netip.Addr) bool {
	if a.All {
		return ip.IsValid()
	}
	for _, n := range a.Networks {
		if pre, err := netip.ParsePrefix(n); err == nil && pre.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

// Ruleset is the nft input for a policy. nft loads it as one transaction, so
// there is no moment without rules. The policy must be normalized.
func Ruleset(p Policy) []byte {
	var b strings.Builder
	b.WriteString("flush chain inet ubos_filter ubos_access\n")
	for _, port := range []struct {
		number int
		access Access
	}{{AgentPort, p.Agents}, {WebPort, p.Web}} {
		if port.access.All {
			fmt.Fprintf(&b, "add rule inet ubos_filter ubos_access tcp dport %d accept\n", port.number)
		}
		for _, n := range port.access.Networks {
			family := "ip"
			if strings.Contains(n, ":") {
				family = "ip6"
			}
			fmt.Fprintf(&b, "add rule inet ubos_filter ubos_access %s saddr %s tcp dport %d accept\n", family, n, port.number)
		}
	}
	return []byte(b.String())
}
