package firewallprov

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fake struct {
	calls []string
	rich  string
}

func (f *fake) Run(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	for _, a := range args {
		if a == "--list-rich-rules" {
			return []byte(f.rich), nil
		}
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
	plan, err := BuildPlan(pol)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	if _, err := Apply(context.Background(), f, pol, "wrong"); err == nil || len(f.calls) != 0 {
		t.Fatal("applied without digest")
	}
	if _, err := Apply(context.Background(), f, pol, plan.Digest); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || !strings.Contains(f.calls[0], "--timeout=120") || strings.Contains(f.calls[0], "--permanent") {
		t.Fatal("trial rule must be runtime only with timeout", f.calls)
	}
}

func TestConfirmReplacesOnlyOwnRulesForThePort(t *testing.T) {
	pol := Policy{Port: 9301, Scope: ScopeNetworks, Networks: []string{"192.168.1.0/24"}}
	plan, _ := BuildPlan(pol)
	f := &fake{rich: "rule family=\"ipv4\" source address=\"10.0.0.0/8\" port port=\"9301\" protocol=\"tcp\" accept\nrule family=\"ipv4\" source address=\"10.0.0.0/8\" port port=\"443\" protocol=\"tcp\" accept\nrule service name=\"ssh\" accept\n"}
	if _, err := Confirm(context.Background(), f, pol, plan.Digest); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(f.calls, "\n")
	if !strings.Contains(all, `--remove-rich-rule=rule family="ipv4" source address="10.0.0.0/8" port port="9301"`) {
		t.Fatal("old rule for the port not removed")
	}
	if strings.Contains(all, `port="443"`) && strings.Contains(all, "--remove-rich-rule=rule family=\"ipv4\" source address=\"10.0.0.0/8\" port port=\"443\"") || strings.Contains(all, "ssh") && strings.Contains(all, "--remove-rich-rule=rule service") {
		t.Fatal("removed a foreign rule")
	}
	if !strings.Contains(all, "--permanent --add-rich-rule=") {
		t.Fatal("rule not made permanent")
	}
}

func TestApplyFailureIsReported(t *testing.T) {
	pol := Policy{Port: 9301, Scope: ScopeAnywhere}
	plan, _ := BuildPlan(pol)
	if _, err := Apply(context.Background(), failing{}, pol, plan.Digest); err == nil {
		t.Fatal("failure hidden")
	}
}

type failing struct{}

func (failing) Run(context.Context, []byte, string, ...string) ([]byte, error) {
	return nil, errors.New("boom")
}
