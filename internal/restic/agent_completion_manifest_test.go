package restic

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"ur-backupos/internal/sourcemanifest"
	"ur-backupos/internal/state"
)

// Scope rejection happens before the closed verifier boundary, therefore
// before Vault or engine access, exactly like the selection verifier.
func TestAgentManifestRejectsScopeBeforeNativeOperation(t *testing.T) {
	nativeID := strings.Repeat("a", 64)
	instance := strings.Repeat("c", 32)
	claim := state.Claim{ID: "job", Kind: "backup", PolicyID: "daily", ExecutionID: strings.Repeat("a", 32)}
	entries := []sourcemanifest.Entry{{Path: "child", Kind: "dir"}}
	valid := sourcemanifest.Binding{Format: sourcemanifest.Format, Instance: instance, JobID: claim.ID, ExecutionID: claim.ExecutionID, PolicyID: claim.PolicyID, SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeID, Entries: 1}
	base := Binding{PolicyID: claim.PolicyID, SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeID, SourcePath: "/source"}
	cases := []struct {
		name, backend string
		alter         func(*sourcemanifest.Binding)
		want          error
	}{
		{name: "local control", want: ErrUnavailable},
		{name: "REST", backend: "rest", want: ErrIdentity},
		{name: "S3", backend: "s3", want: ErrUnavailable},
		{name: "old format", alter: func(b *sourcemanifest.Binding) { b.Format = 1 }, want: ErrIdentity},
		{name: "count differs", alter: func(b *sourcemanifest.Binding) { b.Entries = 2 }, want: ErrIdentity},
		{name: "foreign instance", alter: func(b *sourcemanifest.Binding) { b.Instance = strings.Repeat("d", 32) }, want: ErrIdentity},
		{name: "foreign execution", alter: func(b *sourcemanifest.Binding) { b.ExecutionID = strings.Repeat("e", 32) }, want: ErrIdentity},
		{name: "foreign job", alter: func(b *sourcemanifest.Binding) { b.JobID = "other" }, want: ErrIdentity},
		{name: "foreign source", alter: func(b *sourcemanifest.Binding) { b.SourceID = "other" }, want: ErrIdentity},
		{name: "foreign repository", alter: func(b *sourcemanifest.Binding) { b.RepositoryID = "other" }, want: ErrIdentity},
		{name: "foreign native identity", alter: func(b *sourcemanifest.Binding) { b.NativeRepositoryID = strings.Repeat("b", 64) }, want: ErrIdentity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest := valid
			if tc.alter != nil {
				tc.alter(&manifest)
			}
			binding := base
			binding.RepositoryKind = tc.backend
			v := &AgentCompletion{instance: instance, closed: true, bindings: map[string]Binding{claim.PolicyID: binding}}
			proof, err := v.VerifyManifest(context.Background(), claim, manifest, entries)
			if !errors.Is(err, tc.want) || proof != (VerifiedAgentSnapshot{}) {
				t.Fatalf("got %v, want %v before native operation", err, tc.want)
			}
		})
	}
}

func TestManifestEntriesProjectAuthenticatedCatalog(t *testing.T) {
	link := os.ModeSymlink | 0o777
	catalog := &restoreCatalog{Entries: map[string]nativeTreeNode{
		"d":     {Name: "d", Type: "dir"},
		"d/f":   {Name: "f", Type: "file", Size: 7},
		"l":     {Name: "l", Type: "symlink", Mode: &link, LinkTarget: "replaced", LinkTargetRaw: []byte("d/f")},
		"d/raw": {Name: "raw", Type: "symlink", Mode: &link, LinkTarget: "plain"},
	}}
	got, err := manifestEntries(catalog)
	if err != nil {
		t.Fatal(err)
	}
	want := []sourcemanifest.Entry{{Path: "d", Kind: "dir"}, {Path: "d/f", Kind: "file", Size: 7}, {Path: "l", Kind: "symlink", LinkTarget: "d/f"}, {Path: "d/raw", Kind: "symlink", LinkTarget: "plain"}}
	if sourcemanifest.Compare(want, got) != nil {
		t.Fatalf("catalog projection differs: %+v", got)
	}
	catalog.Entries["dev"] = nativeTreeNode{Name: "dev", Type: "dev"}
	if entries, err := manifestEntries(catalog); err == nil || entries != nil {
		t.Fatal("unqualified node kind projected into a manifest")
	}
}

// A program with special mode bits must not keep its backup open forever.
func TestSavedEntriesWithSpecialModes(t *testing.T) {
	source := catalogNode("source", "dir")
	program := catalogNode("program", "file")
	setuid := os.ModeSetuid | 0o755
	program.Mode = &setuid
	load := func(kind, id string) ([]byte, error) {
		if kind == "tree" {
			return catalogJSON(t, source), nil
		}
		return catalogJSON(t, program), nil
	}
	b := Binding{SourcePath: "/data/source", ServiceOwner: true}
	got, err := savedEntries(context.Background(), b, "point", load)
	want := []sourcemanifest.Entry{{Path: "program", Kind: "file", Size: program.Size}}
	if err != nil || sourcemanifest.Compare(want, got) != nil {
		t.Fatal(got, err)
	}
	// Without the rule the point could not be restored: no success either.
	b.ServiceOwner = false
	if got, err = savedEntries(context.Background(), b, "point", load); err == nil || got != nil {
		t.Fatal("special modes accepted without the rule")
	}
}
