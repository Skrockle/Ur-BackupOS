package restic

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ur-backupos/internal/state"
)

func TestAgentSelectionCanonicalizesWithoutMutatingExpectation(t *testing.T) {
	expected := AgentSelection{Format: 1, Entries: []AgentSelectionEntry{
		{Path: "work/file", Kind: "file", Size: maxAgentSelectionBytes, ContentSHA256: strings.Repeat("a", 64)},
		{Path: "work", Kind: "dir"},
		{Path: "link", Kind: "symlink", LinkTarget: "../data"},
	}}
	result, err := checkedAgentSelection(expected)
	if err != nil || len(result.Entries) != 3 || result.Entries[0].Path != "link" || expected.Entries[0].Path != "work/file" {
		t.Fatal("selection was not defensively canonicalized", err)
	}
	result.Entries[2].Path = "different"
	if expected.Entries[0].Path != "work/file" {
		t.Fatal("canonical selection aliases input")
	}
}

func TestAgentSelectionRejectsUnboundedOrNoncanonicalEntries(t *testing.T) {
	file := AgentSelectionEntry{Path: "file", Kind: "file", Size: maxAgentSelectionBytes, ContentSHA256: strings.Repeat("a", 64)}
	cases := map[string][]AgentSelectionEntry{
		"missing":      nil,
		"too many":     make([]AgentSelectionEntry, maxAgentSelectionEntries+1),
		"traversal":    {{Path: "a/../file", Kind: "dir"}},
		"absolute":     {{Path: "/etc", Kind: "dir"}},
		"root alias":   {{Path: ".", Kind: "dir"}},
		"duplicate":    {file, file},
		"no parent":    {{Path: "missing/nested", Kind: "dir"}},
		"file parent":  {file, {Path: "file/nested", Kind: "dir"}},
		"native link":  {{Path: "link", Kind: "symlink", LinkTarget: "\x00"}},
		"no digest":    {{Path: "file", Kind: "file", Size: 1}},
		"extra bytes":  {file, {Path: "extra", Kind: "file", Size: 1, ContentSHA256: file.ContentSHA256}},
		"long path":    {{Path: strings.Repeat("a", 4097), Kind: "dir"}},
		"unknown type": {{Path: "device", Kind: "device"}},
	}
	for name, rows := range cases {
		t.Run(name, func(t *testing.T) {
			if result, err := checkedAgentSelection(AgentSelection{Format: 1, Entries: rows}); !errors.Is(err, ErrProtocol) || result.Entries != nil {
				t.Fatal("invalid selection accepted", err)
			}
		})
	}
}

// A closed verifier refuses all valid work. Scope rejection must happen
// before that boundary, and therefore before Vault or engine access.
func TestAgentSelectionRejectsScopeBeforeNativeOperation(t *testing.T) {
	nativeID := strings.Repeat("a", 64)
	claim := state.Claim{ID: "job", Kind: "backup", PolicyID: "daily", ExecutionID: strings.Repeat("a", 32)}
	valid := AgentSelection{Format: 1, Instance: "instance", JobID: claim.ID, ExecutionID: claim.ExecutionID, PolicyID: claim.PolicyID, SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeID, Entries: []AgentSelectionEntry{{Path: "child", Kind: "dir"}}}
	base := Binding{PolicyID: claim.PolicyID, SourceID: "source", RepositoryID: "repo", NativeRepositoryID: nativeID, SourcePath: "/source"}
	cases := []struct {
		name, backend string
		alter         func(*AgentSelection)
		want          error
	}{
		{name: "local control", want: ErrUnavailable},
		{name: "REST", backend: "rest", want: ErrIdentity},
		{name: "S3", backend: "s3", want: ErrUnavailable},
		{name: "unsupported backend", backend: "unknown", want: ErrIdentity},
		{name: "foreign source", alter: func(s *AgentSelection) { s.SourceID = "other" }, want: ErrIdentity},
		{name: "foreign repository", alter: func(s *AgentSelection) { s.RepositoryID = "other" }, want: ErrIdentity},
		{name: "foreign native identity", alter: func(s *AgentSelection) { s.NativeRepositoryID = strings.Repeat("b", 64) }, want: ErrIdentity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expected := valid
			if tc.alter != nil {
				tc.alter(&expected)
			}
			binding := base
			binding.RepositoryKind = tc.backend
			v := &AgentCompletion{instance: valid.Instance, closed: true, bindings: map[string]Binding{claim.PolicyID: binding}}
			proof, err := v.VerifySelection(context.Background(), claim, expected)
			if !errors.Is(err, tc.want) || proof != (AgentSelectionVerification{}) {
				t.Fatalf("got %v, want %v before native operation", err, tc.want)
			}
		})
	}
}
