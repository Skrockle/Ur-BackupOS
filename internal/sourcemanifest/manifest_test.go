package sourcemanifest

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ur-backupos/internal/testsupport"
)

func binding() Binding {
	return Binding{Instance: strings.Repeat("a", 32), JobID: "job", ExecutionID: strings.Repeat("b", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", NativeRepositoryID: strings.Repeat("1", 64)}
}

func fixtureTree(t *testing.T) string {
	t.Helper()
	root := filepath.Join(testsupport.TempDir(t), "source")
	for _, err := range []error{
		os.MkdirAll(filepath.Join(root, "docs", "nested"), 0o700),
		os.WriteFile(filepath.Join(root, "docs", "a.txt"), []byte("alpha"), 0o600),
		os.WriteFile(filepath.Join(root, "docs", "nested", "b.bin"), []byte{}, 0o600),
		os.WriteFile(filepath.Join(root, "top"), []byte("top-level"), 0o600),
		os.Symlink("docs/a.txt", filepath.Join(root, "link")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func build(t *testing.T, root string) []Entry {
	t.Helper()
	handle, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	entries, err := Build(handle.FS())
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestBuildListsEveryNodeWithoutFollowingLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink fixture needs a POSIX source")
	}
	entries := build(t, fixtureTree(t))
	want := []Entry{
		{Path: "docs", Kind: "dir"},
		{Path: "docs/a.txt", Kind: "file", Size: 5},
		{Path: "docs/nested", Kind: "dir"},
		{Path: "docs/nested/b.bin", Kind: "file"},
		{Path: "link", Kind: "symlink", LinkTarget: "docs/a.txt"},
		{Path: "top", Kind: "file", Size: 9},
	}
	if Compare(want, entries) != nil || len(entries) != len(want) {
		t.Fatalf("manifest differs from the source tree: %+v", entries)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Fatalf("manifest not sorted canonically: %+v", entries)
		}
	}
}

func TestManifestRoundTripIsCanonical(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink fixture needs a POSIX source")
	}
	entries := build(t, fixtureTree(t))
	var buffer bytes.Buffer
	if err := Write(&buffer, binding(), entries); err != nil {
		t.Fatal(err)
	}
	b, decoded, err := Read(bytes.NewReader(buffer.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if b.ExecutionID != binding().ExecutionID || b.Entries != uint64(len(entries)) || b.Format != Format || Compare(entries, decoded) != nil {
		t.Fatalf("round trip changed the manifest: %+v %+v", b, decoded)
	}
}

func TestReadRejectsEveryDeviation(t *testing.T) {
	header := `{"format":2,"instance":"` + strings.Repeat("a", 32) + `","job_id":"job","execution_id":"` + strings.Repeat("b", 32) + `","policy_id":"daily","source_id":"source","repository_id":"repo","native_repository_id":"` + strings.Repeat("1", 64) + `","entries":%d}`
	h := func(n int) string { return strings.Replace(header, "%d", string(rune('0'+n)), 1) + "\n" }
	dir := `{"path":"d","kind":"dir","size":0}` + "\n"
	file := `{"path":"d/f","kind":"file","size":3}` + "\n"
	valid := h(2) + dir + file
	if _, _, err := Read(strings.NewReader(valid)); err != nil {
		t.Fatal("valid manifest rejected", err)
	}
	for name, body := range map[string]string{
		"missing entry":     h(3) + dir + file,
		"extra entry":       h(1) + dir + file,
		"unsorted":          h(2) + file + dir,
		"duplicate":         h(2) + dir + dir,
		"missing parent":    h(1) + file,
		"parent not dir":    h(2) + `{"path":"d","kind":"file","size":0}` + "\n" + file,
		"absolute path":     h(1) + `{"path":"/etc","kind":"dir","size":0}` + "\n",
		"dot segment":       h(1) + `{"path":"a/../b","kind":"dir","size":0}` + "\n",
		"unknown kind":      h(1) + `{"path":"p","kind":"fifo","size":0}` + "\n",
		"dir with size":     h(1) + `{"path":"p","kind":"dir","size":1}` + "\n",
		"symlink no target": h(1) + `{"path":"p","kind":"symlink","size":0}` + "\n",
		"extra field":       h(1) + `{"path":"d","kind":"dir","size":0,"sha":"x"}` + "\n",
		"non canonical":     h(1) + `{"kind":"dir","path":"d","size":0}` + "\n",
		"old format":        strings.Replace(h(2), `"format":2`, `"format":1`, 1) + dir + file,
		"bad execution":     strings.Replace(h(2), strings.Repeat("b", 32), "b", 1) + dir + file,
		"empty":             "",
	} {
		if _, _, err := Read(strings.NewReader(body)); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestCompareIsExact(t *testing.T) {
	want := []Entry{{Path: "d", Kind: "dir"}, {Path: "d/f", Kind: "file", Size: 3}, {Path: "l", Kind: "symlink", LinkTarget: "d/f"}}
	actual := []Entry{want[2], want[0], want[1]}
	if err := Compare(want, actual); err != nil {
		t.Fatal("same entries in another order rejected", err)
	}
	for name, change := range map[string][]Entry{
		"missing file":   {want[0], want[2]},
		"extra file":     append(append([]Entry(nil), want...), Entry{Path: "d/g", Kind: "file"}),
		"same length":    {want[0], {Path: "d/f", Kind: "file", Size: 4}, want[2]},
		"kind changed":   {want[0], {Path: "d/f", Kind: "dir"}, want[2]},
		"link retargets": {want[0], want[1], {Path: "l", Kind: "symlink", LinkTarget: "elsewhere"}},
		"duplicate":      {want[0], want[0], want[2]},
	} {
		if err := Compare(want, change); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}

func buildSelection(t *testing.T, root string, paths, excludes []string) ([]Entry, error) {
	t.Helper()
	handle, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	return BuildSelection(handle.FS(), paths, excludes)
}

// The manifest mirrors the profile's literal selection: selected subtrees,
// their parent directories, minus excluded subtrees.
func TestBuildSelectionMirrorsPathsAndExcludes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink fixture needs a POSIX source")
	}
	root := fixtureTree(t)
	entries, err := buildSelection(t, root, []string{"docs/nested", "top", "docs/nested/b.bin"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Path: "docs", Kind: "dir"},
		{Path: "docs/nested", Kind: "dir"},
		{Path: "docs/nested/b.bin", Kind: "file"},
		{Path: "top", Kind: "file", Size: 9},
	}
	if Compare(want, entries) != nil {
		t.Fatalf("selection manifest differs: %+v", entries)
	}
	entries, err = buildSelection(t, root, []string{"."}, []string{"docs/nested", "link"})
	if err != nil {
		t.Fatal(err)
	}
	want = []Entry{
		{Path: "docs", Kind: "dir"},
		{Path: "docs/a.txt", Kind: "file", Size: 5},
		{Path: "top", Kind: "file", Size: 9},
	}
	if Compare(want, entries) != nil {
		t.Fatalf("excluded subtree recorded: %+v", entries)
	}
	for name, selection := range map[string][2][]string{
		"missing path":       {{"absent"}, nil},
		"excluded selection": {{"docs/nested"}, {"docs"}},
		"escaping path":      {{"../outside"}, nil},
		"no path":            {nil, nil},
		"invalid exclude":    {{"."}, {"/abs"}},
	} {
		if entries, err := buildSelection(t, root, selection[0], selection[1]); err == nil || entries != nil {
			t.Fatalf("%s produced a manifest", name)
		}
	}
}
