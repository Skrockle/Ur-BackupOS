package sourceprofile

import (
	"os"
	"path/filepath"
	"testing"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func TestPrivateSourceBundlePinsRootAndProtectsState(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private profile storage unsupported")
	}
	base := testsupport.TempDir(t)
	source, state := filepath.Join(base, "source"), filepath.Join(base, "state")
	for _, p := range []string{source, state} {
		if e := os.Mkdir(p, 0o700); e != nil {
			t.Fatal(e)
		}
	}
	binding := agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
	profile := Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: source, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}}
	bundle := filepath.Join(base, "profile")
	if e := Initialize(bundle, profile, binding, []string{state}); e != nil {
		t.Fatal(e)
	}
	if Initialize(bundle, profile, binding, []string{state}) == nil {
		t.Fatal("profile overwritten")
	}
	handle, e := Open(bundle, binding, []string{state})
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	if e = handle.Check(); e != nil {
		t.Fatal(e)
	}
	p, e := handle.Profile()
	if e != nil {
		t.Fatal(e)
	}
	p.Paths[0] = "changed"
	again, e := handle.Profile()
	if e != nil || again.Paths[0] != "." {
		t.Fatal("exported profile mutated owner", e)
	}
	rootFD, e := handle.DuplicateRootForExec()
	if e != nil {
		t.Fatal(e)
	}
	defer rootFD.Close()
	if e = os.Rename(source, filepath.Join(base, "old-source")); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(source, 0o700); e != nil {
		t.Fatal(e)
	}
	if handle.Check() == nil {
		t.Fatal("replacement source accepted")
	}
	if replacementFD, e := handle.DuplicateRootForExec(); e == nil {
		replacementFD.Close()
		t.Fatal("replacement source descriptor accepted")
	}
	if changed, e := Open(bundle, binding, []string{state}); e == nil {
		changed.Close()
		t.Fatal("replacement source accepted after reopening profile")
	}
	if Initialize(filepath.Join(source, "nested-profile"), profile, binding, []string{state}) == nil {
		t.Fatal("profile inside source accepted")
	}
	if _, e = Open(bundle, binding, []string{filepath.Join(source, "secret")}); e == nil {
		t.Fatal("protected key inside source accepted")
	}
	if e = handle.Close(); e != nil {
		t.Fatal(e)
	}
	if handle.Check() == nil {
		t.Fatal("closed source accepted")
	}
	if closedFD, e := handle.DuplicateRootForExec(); e == nil {
		closedFD.Close()
		t.Fatal("closed source exported a descriptor")
	}
}

func TestSourceSelectionCannotTraverseOutsideHeldRoot(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private profile storage unsupported")
	}
	base := testsupport.TempDir(t)
	source, outside, state := filepath.Join(base, "source"), filepath.Join(base, "outside"), filepath.Join(base, "state")
	for _, path := range []string{source, outside, state} {
		if e := os.Mkdir(path, 0o700); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(filepath.Join(outside, "secret"), []byte("synthetic-protected"), 0o600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(source, "escape")); e != nil {
		t.Fatal(e)
	}
	binding := agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
	profile := Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: source, Consistency: "live-files", ExplicitLive: true, Paths: []string{"escape/secret"}}
	if Initialize(filepath.Join(base, "profile"), profile, binding, []string{state}) == nil {
		t.Fatal("selection through escaping intermediate symlink accepted")
	}
	// A selected symlink itself is metadata, not authority to follow its target.
	profile.Paths = []string{"escape"}
	if e := Initialize(filepath.Join(base, "link-profile"), profile, binding, []string{state}); e != nil {
		t.Fatal("symlink metadata selection rejected", e)
	}
	profile.Root = filepath.Join(base, "root-link")
	profile.Paths = []string{"."}
	if e := os.Symlink(source, profile.Root); e != nil {
		t.Fatal(e)
	}
	if Initialize(filepath.Join(base, "symlink-root-profile"), profile, binding, []string{state}) == nil {
		t.Fatal("symlink root accepted")
	}
}
