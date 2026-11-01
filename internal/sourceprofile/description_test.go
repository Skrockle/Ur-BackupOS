package sourceprofile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func TestSourceDescriptionIsNotLiveRootAuthority(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private profile storage unsupported")
	}
	base := testsupport.TempDir(t)
	source, state := filepath.Join(base, "source"), filepath.Join(base, "state")
	for _, p := range []string{source, state} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	binding := agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
	p := Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: source, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}}
	bundle := filepath.Join(base, "profile")
	if err := Initialize(bundle, p, binding, []string{state}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, filepath.Join(base, "original-unavailable")); err != nil {
		t.Fatal(err)
	}
	description, err := Describe(bundle, binding, []string{state})
	if err != nil {
		t.Fatal("saved description required original source", err)
	}
	copy := description.Profile()
	copy.Paths[0] = "changed"
	if description.Profile().Paths[0] != "." {
		t.Fatal("caller changed private description")
	}
	if h, err := description.Open(); err == nil {
		h.Close()
		t.Fatal("missing source opened")
	}
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if h, err := description.Open(); err == nil {
		h.Close()
		t.Fatal("replacement source acquired old authority")
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(state, source); err != nil {
		t.Fatal(err)
	}
	if _, err := Describe(bundle, binding, []string{state}); err != nil {
		t.Fatal("description followed replaced source", err)
	}
	if h, err := description.Open(); err == nil {
		h.Close()
		t.Fatal("symlink source acquired authority")
	}
	if h, err := Open(bundle, binding, []string{state}); err == nil {
		h.Close()
		t.Fatal("legacy live Open was weakened")
	}
}

func TestSourceDescriptionRejectsInvalidIdentityAndChangedPrivateProfile(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private profile storage unsupported")
	}
	for _, kind := range []string{"missing-identity", "invalid-identity", "foreign-binding", "changed-profile"} {
		t.Run(kind, func(t *testing.T) {
			base := testsupport.TempDir(t)
			source, state := filepath.Join(base, "source"), filepath.Join(base, "state")
			for _, path := range []string{source, state} {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			binding := agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
			p := Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: source, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}}
			bundle := filepath.Join(base, "profile")
			if err := Initialize(bundle, p, binding, []string{state}); err != nil {
				t.Fatal(err)
			}
			d, err := Describe(bundle, binding, []string{state})
			if err != nil {
				t.Fatal(err)
			}
			if kind == "foreign-binding" {
				binding.SourceID = "foreign"
				if _, err := Describe(bundle, binding, []string{state}); err == nil {
					t.Fatal("foreign description accepted")
				}
				return
			}
			data, err := os.ReadFile(filepath.Join(bundle, "profile.json"))
			if err != nil {
				t.Fatal(err)
			}
			var stored diskProfile
			if json.Unmarshal(data, &stored) != nil {
				t.Fatal("fixture")
			}
			switch kind {
			case "missing-identity":
				stored.RootIdentity = ""
			case "invalid-identity":
				stored.RootIdentity = strings.Repeat("Z", 64)
			case "changed-profile":
				stored.Profile.ExcludePaths = []string{"different"}
			}
			changed, err := json.Marshal(stored)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bundle, "profile.json"), changed, 0600); err != nil {
				t.Fatal(err)
			}
			if kind != "changed-profile" {
				if _, err := Describe(bundle, binding, []string{state}); err == nil {
					t.Fatal("invalid root identity accepted")
				}
			}
			if h, err := d.Open(); err == nil {
				h.Close()
				t.Fatal("changed private profile acquired old capability")
			}
		})
	}
}
