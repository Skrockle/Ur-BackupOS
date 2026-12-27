package firewallprov

import (
	"net/netip"
	"strings"
	"testing"
)

func TestPolicyRefusesDisguisedAllAndFreeText(t *testing.T) {
	p, err := Normalize(Policy{Web: Access{Networks: []string{"192.168.1.77/24", " 192.168.1.0/24"}}, Agents: Access{All: true}})
	if err != nil || len(p.Web.Networks) != 1 || p.Web.Networks[0] != "192.168.1.0/24" {
		t.Fatal(p, err)
	}
	for name, bad := range map[string]Access{
		"empty":     {},
		"zero":      {Networks: []string{"0.0.0.0/0"}},
		"too wide":  {Networks: []string{"10.0.0.0/7"}},
		"v6 wide":   {Networks: []string{"fd00::/16"}},
		"free text": {Networks: []string{"10.0.0.0/8 accept; drop"}},
		"bare":      {Networks: []string{"10.0.0.1"}},
		"all+list":  {All: true, Networks: []string{"10.0.0.0/8"}},
		"too many":  {Networks: strings.Split(strings.Repeat("10.0.0.0/8,", 9), ",")},
	} {
		if _, err := Normalize(Policy{Web: bad, Agents: Access{All: true}}); err == nil {
			t.Fatal("web", name)
		}
		if _, err := Normalize(Policy{Web: Access{All: true}, Agents: bad}); err == nil {
			t.Fatal("agents", name)
		}
	}
}

func TestRulesetNamesPortAndNetwork(t *testing.T) {
	p, err := Normalize(Policy{Web: Access{Networks: []string{"192.168.1.0/24", "fd12:3456::/32"}}, Agents: Access{All: true}})
	if err != nil {
		t.Fatal(err)
	}
	want := `flush chain inet ubos_filter ubos_access
add rule inet ubos_filter ubos_access tcp dport 9300 accept
add rule inet ubos_filter ubos_access ip saddr 192.168.1.0/24 tcp dport 9301 accept
add rule inet ubos_filter ubos_access ip6 saddr fd12:3456::/32 tcp dport 9301 accept
`
	if got := string(Ruleset(p)); got != want {
		t.Fatal(got)
	}
	if !p.Web.Allows(netip.MustParseAddr("::ffff:192.168.1.9")) || p.Web.Allows(netip.MustParseAddr("192.168.2.9")) || (Access{All: true}).Allows(netip.Addr{}) {
		t.Fatal("membership")
	}
}
