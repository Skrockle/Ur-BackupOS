package sourceprofile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/testsupport"
)

// The same rule for the directory a computer backs up.
func TestSourceRootSurvivesAnotherDeviceNumber(t *testing.T) {
	const other = "00000000000000000000000000000000000000000000000000000000000000aa"
	for name, c := range map[string]struct {
		change func(*diskProfile)
		ok     bool
	}{
		"another number":           {func(d *diskProfile) { d.RootIdentity = other }, true},
		"another file system":      {func(d *diskProfile) { d.StableIdentity = other }, false},
		"old format, same number":  {func(d *diskProfile) { d.StableIdentity = "" }, true},
		"old format, other number": {func(d *diskProfile) { d.StableIdentity, d.RootIdentity = "", other }, false},
	} {
		base := testsupport.TempDir(t)
		source, state, bundle := filepath.Join(base, "source"), filepath.Join(base, "state"), filepath.Join(base, "profile")
		if err := errors.Join(os.Mkdir(source, 0o700), os.Mkdir(state, 0o700)); err != nil {
			t.Fatal(err)
		}
		binding := agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
		profile := Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: source, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}}
		if err := Initialize(bundle, profile, binding, []string{state}); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(bundle, "profile.json")
		data, err := os.ReadFile(path)
		var d diskProfile
		if err != nil || json.Unmarshal(data, &d) != nil {
			t.Fatal("fixture", err)
		}
		c.change(&d)
		if data, err = json.Marshal(d); err != nil || os.WriteFile(path, data, 0o600) != nil {
			t.Fatal("fixture", err)
		}
		before, err := Describe(bundle, binding, []string{state})
		if err != nil {
			t.Fatal(name, err)
		}
		for range 2 {
			handle, err := Open(bundle, binding, []string{state})
			if (err == nil) != c.ok {
				t.Errorf("%s: %v", name, err)
			}
			if err == nil {
				handle.Close()
			}
		}
		if after, err := Describe(bundle, binding, []string{state}); err != nil || after.Fingerprint() != before.Fingerprint() {
			t.Errorf("%s: pinned description changed: %v", name, err)
		}
		if err := errors.Join(os.Rename(source, source+"-old"), os.Mkdir(source, 0o700)); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(bundle, binding, []string{state}); err == nil {
			t.Errorf("%s: replaced source accepted", name)
		}
	}
}
