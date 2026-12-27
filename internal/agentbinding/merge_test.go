package agentbinding

import (
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/secrets"
	"ur-backupos/internal/testsupport"
)

func TestMergeKeepsTheRulesOfOneBundle(t *testing.T) {
	base := testsupport.TempDir(t)
	open := func(name, agent, policy, keys string) *Registry {
		t.Helper()
		if err := secrets.InitializeIdentity(filepath.Join(base, keys)); err != nil {
			t.Fatal(err)
		}
		recipient, err := secrets.ReadRecipient(filepath.Join(base, keys, "recipient.txt"))
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(base, name)
		if err := Initialize(dir, []Registration{{AgentID: agent, PolicyID: policy, SourceID: "source-" + policy, RepositoryID: "repo-" + policy, SecretID: "password-" + policy, SecretVersion: 1, Recipient: recipient, NativeRepositoryID: strings.Repeat("1", 64), NativeConfigSHA256: strings.Repeat("2", 64)}}); err != nil {
			t.Fatal(err)
		}
		r, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b := open("a", "agent-a", "daily-a", "key-a"), open("b", "agent-b", "daily-b", "key-b")
	merged, err := Merge(a, b)
	if err != nil || len(merged.Policies()) != 2 {
		t.Fatal(err)
	}
	if found, err := merged.LookupPolicy("daily-b"); err != nil || found.AgentID() != "agent-b" {
		t.Fatal("second registration lost", err)
	}
	for name, set := range map[string][]*Registry{"twice": {a, a}, "missing": {a, nil}, "empty": nil, "one agent with two keys": {a, open("c", "agent-a", "daily-c", "key-c")}} {
		if _, err := Merge(set...); err == nil {
			t.Fatal("accepted:", name)
		}
	}
}
