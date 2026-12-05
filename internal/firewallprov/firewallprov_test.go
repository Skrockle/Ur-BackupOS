package firewallprov

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeFirewalld models what firewalld does that matters here: a rule has a
// runtime part (possibly with a timer) and a permanent part, and adding a
// rule that already exists at runtime fails with ALREADY_ENABLED and keeps
// its timer.
type fakeFirewalld struct {
	runtime   map[string]bool // rule -> has timer
	permanent map[string]bool
	calls     []string
}

func newFake() *fakeFirewalld {
	return &fakeFirewalld{runtime: map[string]bool{}, permanent: map[string]bool{}}
}

func ruleOf(args []string) (rule string, op string) {
	for _, a := range args {
		switch {
		case strings.HasPrefix(a, "--add-port="):
			return "port " + strings.TrimPrefix(a, "--add-port="), "add"
		case strings.HasPrefix(a, "--remove-port="):
			return "port " + strings.TrimPrefix(a, "--remove-port="), "remove"
		case strings.HasPrefix(a, "--query-port="):
			return "port " + strings.TrimPrefix(a, "--query-port="), "query"
		case strings.HasPrefix(a, "--add-rich-rule="):
			return strings.TrimPrefix(a, "--add-rich-rule="), "add"
		case strings.HasPrefix(a, "--remove-rich-rule="):
			return strings.TrimPrefix(a, "--remove-rich-rule="), "remove"
		case strings.HasPrefix(a, "--query-rich-rule="):
			return strings.TrimPrefix(a, "--query-rich-rule="), "query"
		}
	}
	return "", ""
}

func (f *fakeFirewalld) Run(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	perm, timer := false, false
	for _, a := range args {
		perm = perm || a == "--permanent"
		timer = timer || strings.HasPrefix(a, "--timeout=")
		if a == "--list-rich-rules" {
			set := f.runtime
			if perm {
				set = map[string]bool{}
				for k := range f.permanent {
					set[k] = true
				}
			}
			out := []string{}
			for k := range set {
				if strings.HasPrefix(k, "rule ") {
					out = append(out, k)
				}
			}
			return []byte(strings.Join(out, "\n")), nil
		}
	}
	rule, op := ruleOf(args)
	set := f.runtime
	if perm {
		set = f.permanent
	}
	switch op {
	case "add":
		if _, ok := set[rule]; ok {
			return nil, errors.New("ALREADY_ENABLED")
		}
		set[rule] = timer
	case "remove":
		if _, ok := set[rule]; !ok {
			return nil, errors.New("NOT_ENABLED")
		}
		delete(set, rule)
	case "query":
		if _, ok := set[rule]; ok {
			return []byte("yes\n"), nil
		}
		return []byte("no\n"), errors.New("exit 1")
	}
	return nil, nil
}

func TestNormalizeRefusesLockoutAndDisguisedAnywhere(t *testing.T) {
	good := Policy{Port: 9301, Scope: ScopeNetworks, Networks: []string{"192.168.1.77/24", "192.168.1.0/24"}}
	p, err := Normalize(good)
	if err != nil || len(p.Networks) != 1 || p.Networks[0] != "192.168.1.0/24" {
		t.Fatal("canonical network", p, err)
	}
	for name, bad := range map[string]Policy{
		"low port":     {Port: 22, Scope: ScopeAnywhere},
		"zero net":     {Port: 9301, Scope: ScopeNetworks, Networks: []string{"0.0.0.0/0"}},
		"too wide":     {Port: 9301, Scope: ScopeNetworks, Networks: []string{"10.0.0.0/7"}},
		"v6 wide":      {Port: 9301, Scope: ScopeNetworks, Networks: []string{"::/16"}},
		"garbage":      {Port: 9301, Scope: ScopeNetworks, Networks: []string{"x; rm -rf"}},
		"none":         {Port: 9301, Scope: ScopeNetworks},
		"anywhere+net": {Port: 9301, Scope: ScopeAnywhere, Networks: []string{"10.0.0.0/8"}},
		"scope":        {Port: 9301, Scope: "all"},
	} {
		if _, err := Normalize(bad); err == nil {
			t.Fatal("accepted", name)
		}
	}
}

func TestApplyNeedsDigestAndUsesTimeout(t *testing.T) {
	pol := Policy{Port: 9301, Scope: ScopeNetworks, Networks: []string{"192.168.1.0/24"}}
	plan, _ := BuildPlan(pol)
	f := newFake()
	if _, _, err := Apply(context.Background(), f, pol, "wrong"); err == nil || len(f.calls) != 0 {
		t.Fatal("applied without digest")
	}
	if _, already, err := Apply(context.Background(), f, pol, plan.Digest); err != nil || already {
		t.Fatal(err, already)
	}
	if len(f.permanent) != 0 || len(f.runtime) != 1 {
		t.Fatal("trial must be runtime only", f.runtime, f.permanent)
	}
	for _, timer := range f.runtime {
		if !timer {
			t.Fatal("trial rule has no timer")
		}
	}
}

// The incident: confirming left the trial rule on its timer, so the port
// closed two minutes later although the rule was permanent.
func TestConfirmLeavesNoTimerOnTheRuntimeRule(t *testing.T) {
	for name, pol := range map[string]Policy{
		"networks": {Port: 9301, Scope: ScopeNetworks, Networks: []string{"192.168.1.0/24"}},
		"anywhere": {Port: 9301, Scope: ScopeAnywhere},
	} {
		plan, _ := BuildPlan(pol)
		f := newFake()
		// An older rule for the same port that Confirm must replace.
		f.runtime[`rule family="ipv4" source address="10.0.0.0/8" port port="9301" protocol="tcp" accept`] = false
		f.permanent[`rule family="ipv4" source address="10.0.0.0/8" port port="9301" protocol="tcp" accept`] = false
		if _, _, err := Apply(context.Background(), f, pol, plan.Digest); err != nil {
			t.Fatal(name, err)
		}
		if _, err := Confirm(context.Background(), f, pol, plan.Digest); err != nil {
			t.Fatal(name, err)
		}
		for _, rule := range plan.Rules {
			timer, ok := f.runtime[rule]
			if !ok || timer {
				t.Fatal(name, "runtime rule missing or still on a timer", rule)
			}
			if _, ok := f.permanent[rule]; !ok {
				t.Fatal(name, "rule not permanent")
			}
		}
		if _, ok := f.runtime[`rule family="ipv4" source address="10.0.0.0/8" port port="9301" protocol="tcp" accept`]; ok && pol.Scope == ScopeNetworks {
			t.Fatal(name, "old rule kept")
		}
	}
}

func TestApplyOfAnAlreadyPermanentRuleStartsNoTimer(t *testing.T) {
	pol := Policy{Port: 9301, Scope: ScopeAnywhere}
	plan, _ := BuildPlan(pol)
	f := newFake()
	f.permanent["port 9301/tcp"], f.runtime["port 9301/tcp"] = false, false
	_, already, err := Apply(context.Background(), f, pol, plan.Digest)
	if err != nil || !already || f.runtime["port 9301/tcp"] {
		t.Fatal("permanent rule got a timer", err, already)
	}
}

func TestConfirmDoesNotTouchForeignRules(t *testing.T) {
	pol := Policy{Port: 9301, Scope: ScopeNetworks, Networks: []string{"192.168.1.0/24"}}
	plan, _ := BuildPlan(pol)
	f := newFake()
	foreign := `rule family="ipv4" source address="10.0.0.0/8" port port="443" protocol="tcp" accept`
	f.runtime[foreign], f.permanent[foreign] = false, false
	if _, err := Confirm(context.Background(), f, pol, plan.Digest); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.runtime[foreign]; !ok {
		t.Fatal("removed a foreign rule")
	}
}
