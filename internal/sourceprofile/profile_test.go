package sourceprofile

import (
	"path/filepath"
	"testing"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/testsupport"
)

func TestSourceProfilesRequireLocalBindingAndExplicitConsistency(t *testing.T) {
	binding := agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
	valid := Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: filepath.Join(testsupport.TempDir(t), "source"), Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}, ExcludePaths: []string{"cache"}}
	if e := valid.Validate(binding); e != nil {
		t.Fatal(e)
	}
	for _, change := range []func(*Profile){func(p *Profile) { p.ExplicitLive = false }, func(p *Profile) { p.Consistency = "snapshot" }, func(p *Profile) { p.PolicyID = "foreign" }, func(p *Profile) { p.SourceID = "foreign" }, func(p *Profile) { p.Root = "relative" }, func(p *Profile) { p.Paths = []string{"../secret"} }, func(p *Profile) { p.Paths = []string{"a\\..\\secret"} }, func(p *Profile) { p.ExcludePaths = []string{"*"} }, func(p *Profile) { p.ExcludePaths = []string{"."} }, func(p *Profile) { p.Paths = []string{"a", "a"} }} {
		p := valid
		change(&p)
		if p.Validate(binding) == nil {
			t.Fatal("unsafe local profile accepted")
		}
	}
}
