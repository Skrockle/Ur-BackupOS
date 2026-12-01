package restic

import (
	"errors"
	"strings"
	"testing"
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
