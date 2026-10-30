package agentbinding

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/secrets"
)

func TestPrivateImmutableRegistryAndOpaqueBindings(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private binding storage unsupported")
	}
	keys := filepath.Join(t.TempDir(), "keys")
	if e := secrets.InitializeIdentity(keys); e != nil {
		t.Fatal(e)
	}
	r := Registration{AgentID: "agent", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", SecretID: "password", SecretVersion: 1, RecipientFile: filepath.Join(keys, "recipient.txt"), NativeRepositoryID: strings.Repeat("1", 64), NativeConfigSHA256: strings.Repeat("2", 64)}
	path := filepath.Join(t.TempDir(), "bindings")
	if e := Initialize(path, []Registration{r}); e != nil {
		t.Fatal(e)
	}
	if Initialize(path, []Registration{r}) == nil {
		t.Fatal("registry overwritten")
	}
	for range 2 {
		registry, e := Open(path)
		if e != nil {
			t.Fatal(e)
		}
		binding, e := registry.Lookup("agent", "daily")
		if e != nil || !binding.Valid() {
			t.Fatal("persisted binding missing", e)
		}
		if _, e = registry.Lookup("other", "daily"); e == nil {
			t.Fatal("foreign agent binding returned")
		}
	}
	var forged Binding
	if e := json.Unmarshal([]byte(`{"agent_id":"agent","recipient":"chosen-by-request"}`), &forged); e != nil {
		t.Fatal(e)
	}
	if forged.Valid() {
		t.Fatal("network input constructed trusted binding")
	}
	if Initialize(filepath.Join(t.TempDir(), "duplicate"), []Registration{r, r}) == nil {
		t.Fatal("duplicate binding accepted")
	}
	other := filepath.Join(t.TempDir(), "other-keys")
	if e := secrets.InitializeIdentity(other); e != nil {
		t.Fatal(e)
	}
	r2 := r
	r2.PolicyID = "weekly"
	r2.RecipientFile = filepath.Join(other, "recipient.txt")
	if Initialize(filepath.Join(t.TempDir(), "split"), []Registration{r, r2}) == nil {
		t.Fatal("one identity assigned conflicting recipients")
	}
}
