package restorebinding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func fixture(t *testing.T) (string, Registration, []string) {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("native private profiles unqualified")
	}
	base := testsupport.TempDir(t)
	root := filepath.Join(base, "destination")
	protected := filepath.Join(base, "controller")
	for _, path := range []string{root, protected} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(base, "profile"), Registration{"restore-volume", "daily", "source", "repo", root}, []string{protected}
}
func TestPrivateDestinationBindingSurvivesReopenAndFencesRootSwap(t *testing.T) {
	profile, r, protected := fixture(t)
	if err := Initialize(profile, []Registration{r}, protected); err != nil {
		t.Fatal(err)
	}
	if Initialize(profile, []Registration{r}, protected) == nil {
		t.Fatal("profile overwritten")
	}
	registry, err := Open(profile, protected)
	if err != nil {
		t.Fatal(err)
	}
	b, err := registry.Lookup(r.ID, r.PolicyID)
	if err != nil || !b.Valid() || len(b.Fingerprint()) != 64 || b.Check() != nil {
		t.Fatal("binding unavailable", err)
	}
	if b.SourceID() != r.SourceID || b.RepositoryID() != r.RepositoryID || b.ID() != r.ID || b.PolicyID() != r.PolicyID {
		t.Fatal("scope changed")
	}
	reopened, err := Open(profile, protected)
	if err != nil {
		t.Fatal(err)
	}
	other, err := reopened.Lookup(r.ID, r.PolicyID)
	if err != nil || other.Fingerprint() != b.Fingerprint() {
		t.Fatal("binding changed across reopen")
	}
	parent, err := b.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	old := r.Root + "-original"
	if os.Rename(r.Root, old) != nil || os.Mkdir(r.Root, 0700) != nil {
		t.Fatal("synthetic swap failed")
	}
	if b.Check() == nil {
		t.Fatal("replacement root accepted")
	}
	if candidate, err := b.OpenParent(); err == nil {
		candidate.Close()
		t.Fatal("replacement capability granted")
	}
	if _, err := Open(profile, protected); err == nil {
		t.Fatal("restart accepted replacement root")
	}
	if err := parent.Mkdir("held-original", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(old, "held-original")); err != nil {
		t.Fatal("held root did not retain original", err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, "held-original")); !os.IsNotExist(err) {
		t.Fatal("held capability wrote replacement")
	}
}
func TestBindingIsOpaqueAndDestinationScopesAreExplicit(t *testing.T) {
	profile, r, protected := fixture(t)
	second := r
	second.PolicyID = "weekly"
	second.SourceID = "other-source"
	second.RepositoryID = "other-repo"
	if err := Initialize(profile, []Registration{r, second}, protected); err != nil {
		t.Fatal(err)
	}
	registry, err := Open(profile, protected)
	if err != nil {
		t.Fatal(err)
	}
	first, err := registry.Lookup(r.ID, r.PolicyID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := registry.Lookup(r.ID, second.PolicyID)
	if err != nil || other.SourceID() != second.SourceID || other.Fingerprint() == first.Fingerprint() {
		t.Fatal("scope binding confused")
	}
	for _, pair := range [][2]string{{"unknown", r.PolicyID}, {r.ID, "unbound-policy"}} {
		if _, err := registry.Lookup(pair[0], pair[1]); err == nil {
			t.Fatal("unbound scope returned")
		}
	}
	var forged Binding
	if err := json.Unmarshal([]byte(`{"loaded":true,"ID":"restore-volume","root":"/","source_id":"source"}`), &forged); err != nil {
		t.Fatal(err)
	}
	if forged.Valid() || forged.Fingerprint() != "" || forged.Check() == nil {
		t.Fatal("network DTO minted authority")
	}
	if value, err := json.Marshal(first); err != nil || string(value) != "{}" {
		t.Fatal("opaque binding exposed private metadata")
	}
	r.Root = "/changed-by-caller"
	if first.Check() != nil {
		t.Fatal("registration mutation changed loaded binding")
	}
}
func TestProfileRefusesAliasesOverlapAndUnsafePermissions(t *testing.T) {
	for _, name := range []string{"duplicate", "root-alias", "id-alias", "nested-root", "protected-child", "protected-parent", "bundle-inside", "root-link", "group-access"} {
		t.Run(name, func(t *testing.T) {
			profile, r, protected := fixture(t)
			records := []Registration{r}
			switch name {
			case "duplicate":
				records = append(records, r)
			case "root-alias":
				alias := r
				alias.ID = "other-destination"
				alias.PolicyID = "weekly"
				records = append(records, alias)
			case "id-alias":
				alias := r
				alias.PolicyID = "weekly"
				alias.Root = r.Root + "-other"
				if os.Mkdir(alias.Root, 0700) != nil {
					t.Fatal("mkdir")
				}
				records = append(records, alias)
			case "nested-root":
				alias := r
				alias.ID = "nested"
				alias.PolicyID = "weekly"
				alias.Root = filepath.Join(r.Root, "nested")
				if os.Mkdir(alias.Root, 0700) != nil {
					t.Fatal("mkdir")
				}
				records = append(records, alias)
			case "protected-child":
				protected = []string{filepath.Join(r.Root, "key.pem")}
			case "protected-parent":
				protected = []string{filepath.Dir(r.Root)}
			case "bundle-inside":
				profile = filepath.Join(r.Root, "profile")
			case "root-link":
				link := r.Root + "-link"
				if os.Symlink(r.Root, link) != nil {
					t.Fatal("symlink")
				}
				records[0].Root = link
			case "group-access":
				if os.Chmod(r.Root, 0750) != nil {
					t.Fatal("chmod")
				}
			}
			if Initialize(profile, records, protected) == nil {
				t.Fatal("unsafe destination profile accepted")
			}
		})
	}
}
