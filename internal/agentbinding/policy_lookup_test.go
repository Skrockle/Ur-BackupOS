package agentbinding

import (
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
)

// The dispatch owner resolves the registered agent from the policy alone. Only
// a unique registration may answer; a missing or ambiguous policy fails closed.
func TestPolicyLookupRequiresOneRegisteredAgent(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private binding storage unsupported")
	}
	keys := filepath.Join(t.TempDir(), "keys")
	if err := secrets.InitializeIdentity(keys); err != nil {
		t.Fatal(err)
	}
	base := Registration{AgentID: "agent", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SecretID: "password", SecretVersion: 1, RecipientFile: filepath.Join(keys, "recipient.txt"), NativeRepositoryID: strings.Repeat("1", 64), NativeConfigSHA256: strings.Repeat("2", 64)}
	other := base
	other.AgentID = "second-agent"
	other.PolicyID = "weekly"
	bundle := filepath.Join(t.TempDir(), "bindings")
	if err := Initialize(bundle, []Registration{base, other}); err != nil {
		t.Fatal(err)
	}
	registry, err := Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := registry.LookupPolicy("daily")
	if err != nil || binding.AgentID() != "agent" || binding.PolicyID() != "daily" || !binding.Valid() {
		t.Fatalf("unique policy registration was not resolved: %v %+v", err, binding)
	}
	if _, err = registry.LookupPolicy("unregistered"); err == nil {
		t.Fatal("unregistered policy resolved to an agent")
	}
	if policies := registry.Policies(); len(policies) != 2 || policies[0] != "daily" || policies[1] != "weekly" {
		t.Fatalf("registry policy inventory differs: %v", policies)
	}
	if _, err = (*Registry)(nil).LookupPolicy("daily"); err == nil {
		t.Fatal("nil registry resolved a policy")
	}
	// Two agents registered for the same policy are ambiguous, never a choice.
	duplicate := filepath.Join(t.TempDir(), "ambiguous")
	twin := base
	twin.AgentID = "second-agent"
	if err := Initialize(duplicate, []Registration{base, twin}); err != nil {
		t.Fatal(err)
	}
	ambiguous, err := Open(duplicate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ambiguous.LookupPolicy("daily"); err == nil {
		t.Fatal("ambiguous policy registration resolved to one agent")
	}
}
