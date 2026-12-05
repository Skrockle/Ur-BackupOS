// Package firewallprov applies one typed policy to firewalld: who may reach
// the admin console port. It is used only by the narrow root helper
// urbackupos-firewall. The unprivileged server never runs it.
//
// Lockout safety: Apply adds the new rules with a short timeout so they
// vanish by themselves unless Confirm is run from a session that arrived
// through the new rules. Confirm then makes them permanent and removes the
// previous rules for the port.
package firewallprov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// Runner runs one fixed command. The helper maps names to absolute paths.
type Runner interface {
	Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error)
}

const (
	ScopeNetworks = "networks"
	ScopeAnywhere = "anywhere"
	// TrialSeconds is how long applied rules live without confirmation.
	TrialSeconds = 120
	maxNetworks  = 8
)

// Policy says who may open the admin port.
type Policy struct {
	Port     int      `json:"port"`
	Scope    string   `json:"scope"`
	Networks []string `json:"networks"`
}

// Plan is the exact, ordered list of firewall-cmd argument lists plus a digest
// that must be passed back to apply and confirm.
type Plan struct {
	Policy Policy     `json:"policy"`
	Rules  []string   `json:"rules"` // rich rules, or "port" for scope anywhere
	Digest string     `json:"digest"`
	Steps  [][]string `json:"-"`
}

// Normalize validates the policy and returns it with canonical networks.
func Normalize(p Policy) (Policy, error) {
	if p.Port < 1024 || p.Port > 65535 {
		return Policy{}, errors.New("port must be 1024-65535")
	}
	switch p.Scope {
	case ScopeAnywhere:
		if len(p.Networks) != 0 {
			return Policy{}, errors.New("scope anywhere takes no networks")
		}
		return p, nil
	case ScopeNetworks:
	default:
		return Policy{}, errors.New("unknown scope")
	}
	if len(p.Networks) < 1 || len(p.Networks) > maxNetworks {
		return Policy{}, errors.New("1 to 8 networks required")
	}
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range p.Networks {
		pre, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return Policy{}, errors.New("invalid network")
		}
		pre = pre.Masked()
		a := pre.Addr()
		if a.Is4In6() || a.IsUnspecified() || a.IsMulticast() || pre.Bits() == 0 {
			return Policy{}, errors.New("invalid network")
		}
		// Too wide a prefix is "anywhere" in disguise: use the explicit scope.
		if (a.Is4() && pre.Bits() < 8) || (a.Is6() && pre.Bits() < 32) {
			return Policy{}, errors.New("network too wide; use scope anywhere")
		}
		s := pre.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return Policy{Port: p.Port, Scope: ScopeNetworks, Networks: out}, nil
}

func richRule(pre string, port int) string {
	fam := "ipv4"
	if strings.Contains(pre, ":") {
		fam = "ipv6"
	}
	return fmt.Sprintf(`rule family="%s" source address="%s" port port="%d" protocol="tcp" accept`, fam, pre, port)
}

// BuildPlan returns the rules for a policy. Pure function, no side effects.
func BuildPlan(p Policy) (Plan, error) {
	p, err := Normalize(p)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{Policy: p}
	if p.Scope == ScopeAnywhere {
		plan.Rules = []string{fmt.Sprintf("port %d/tcp", p.Port)}
	} else {
		for _, n := range p.Networks {
			plan.Rules = append(plan.Rules, richRule(n, p.Port))
		}
	}
	raw, _ := json.Marshal(plan.Rules)
	sum := sha256.Sum256(raw)
	plan.Digest = hex.EncodeToString(sum[:])
	return plan, nil
}

func addArgs(rule string, timeout int, permanent bool) []string {
	a := []string{}
	if permanent {
		a = append(a, "--permanent")
	}
	if strings.HasPrefix(rule, "port ") {
		a = append(a, "--add-port="+strings.TrimPrefix(rule, "port "))
	} else {
		a = append(a, "--add-rich-rule="+rule)
	}
	if timeout > 0 {
		a = append(a, fmt.Sprintf("--timeout=%d", timeout))
	}
	return a
}

func queryArg(rule string) string {
	if strings.HasPrefix(rule, "port ") {
		return "--query-port=" + strings.TrimPrefix(rule, "port ")
	}
	return "--query-rich-rule=" + rule
}

func removeArgs(rule string, permanent bool) []string {
	a := []string{}
	if permanent {
		a = append(a, "--permanent")
	}
	if strings.HasPrefix(rule, "port ") {
		return append(a, "--remove-port="+strings.TrimPrefix(rule, "port "))
	}
	return append(a, "--remove-rich-rule="+rule)
}

// Apply adds the planned rules to the runtime configuration with a timeout.
// A rule that is already permanent is left alone: firewalld would otherwise
// attach the timeout to it and close the port when the trial ends. The result
// says whether every rule was already permanent, in which case there is
// nothing to try and nothing to confirm.
func Apply(ctx context.Context, r Runner, p Policy, digest string) (Plan, bool, error) {
	plan, err := BuildPlan(p)
	if err != nil {
		return Plan{}, false, err
	}
	if plan.Digest != digest {
		return Plan{}, false, errors.New("plan digest does not match")
	}
	allPermanent := true
	for _, rule := range plan.Rules {
		if out, err := r.Run(ctx, nil, "firewall-cmd", "--permanent", queryArg(rule)); err == nil && strings.TrimSpace(string(out)) == "yes" {
			continue
		}
		allPermanent = false
		if _, err := r.Run(ctx, nil, "firewall-cmd", addArgs(rule, TrialSeconds, false)...); err != nil {
			return Plan{}, false, errors.New("firewall-cmd failed while adding a rule")
		}
	}
	return plan, allPermanent, nil
}

// Confirm makes the policy permanent and removes earlier rules for the port
// that this helper could have created (its own rich rules and a plain port).
// The runtime rule of the trial still carries its timeout, so it is removed
// and added again without one; otherwise the port closes when the trial ends.
func Confirm(ctx context.Context, r Runner, p Policy, digest string) (Plan, error) {
	plan, err := BuildPlan(p)
	if err != nil {
		return Plan{}, err
	}
	if plan.Digest != digest {
		return Plan{}, errors.New("plan digest does not match")
	}
	want := map[string]bool{}
	for _, rule := range plan.Rules {
		want[rule] = true
	}
	portRule := fmt.Sprintf("port %d/tcp", p.Port)
	for _, permanent := range []bool{false, true} {
		pre := []string{}
		if permanent {
			pre = []string{"--permanent"}
		}
		out, err := r.Run(ctx, nil, "firewall-cmd", append(append([]string{}, pre...), "--list-rich-rules")...)
		if err != nil {
			return Plan{}, errors.New("cannot list rules")
		}
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if m := oldRule.FindStringSubmatch(line); m != nil && m[1] == fmt.Sprint(p.Port) && !want[line] {
				if _, err := r.Run(ctx, nil, "firewall-cmd", append(append([]string{}, pre...), "--remove-rich-rule="+line)...); err != nil {
					return Plan{}, errors.New("cannot remove an old rule")
				}
			}
		}
		if !want[portRule] {
			// Removing a port that is not open is fine; failure is ignored on purpose.
			_, _ = r.Run(ctx, nil, "firewall-cmd", append(append([]string{}, pre...), fmt.Sprintf("--remove-port=%d/tcp", p.Port))...)
		}
	}
	for _, rule := range plan.Rules {
		if _, err := r.Run(ctx, nil, "firewall-cmd", addArgs(rule, 0, true)...); err != nil {
			return Plan{}, errors.New("cannot make a rule permanent")
		}
		// Drop the trial rule with its timer, then set it again without one.
		_, _ = r.Run(ctx, nil, "firewall-cmd", removeArgs(rule, false)...)
		if _, err := r.Run(ctx, nil, "firewall-cmd", addArgs(rule, 0, false)...); err != nil {
			return Plan{}, errors.New("cannot keep the rule active")
		}
	}
	return plan, nil
}

var oldRule = regexp.MustCompile(`^rule family="ipv[46]" source address="[0-9a-fA-F:./]+" port port="([0-9]+)" protocol="tcp" accept$`)
