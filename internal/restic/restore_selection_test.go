package restic

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"

	"ur-backupos/internal/literalpaths"
)

func selectionCatalog(t *testing.T) *restoreCatalog {
	t.Helper()
	root := catalogNode("root", "dir")
	parent := catalogNode("parent", "dir")
	childID := strings.Repeat("b", 64)
	parent.Subtree = &childID
	file := catalogNode("file[1]*?", "file")
	file.Size = 3
	file.Content = []byte(`["` + strings.Repeat("c", 64) + `"]`)
	file.DeviceID, file.Inode, file.Links = 1, 2, 2
	alias := file
	alias.Name = "alias"
	c, err := buildRestoreCatalog(context.Background(), root, func(id string) ([]byte, error) {
		if id == *root.Subtree {
			return catalogJSON(t, parent, catalogNode("parent-like", "file")), nil
		}
		return catalogJSON(t, file, alias, catalogNode("link", "symlink")), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRestoreCatalogSelectionIsLiteralAndIncludesOnlyRequiredParents(t *testing.T) {
	c := selectionCatalog(t)
	before := objectDigest(c)
	for _, tc := range []struct {
		paths, names []string
		files        int
		bytes        uint64
	}{
		{[]string{"parent/file[1]*?"}, []string{"parent", "parent/file[1]*?"}, 1, 3},
		{[]string{"parent/link"}, []string{"parent", "parent/link"}, 0, 0},
		{[]string{"parent"}, []string{"parent", "parent/alias", "parent/file[1]*?", "parent/link"}, 2, 6},
		{[]string{"parent-like", "parent/file[1]*?"}, []string{"parent", "parent-like", "parent/file[1]*?"}, 2, 3},
	} {
		t.Run(strings.Join(tc.paths, "+"), func(t *testing.T) {
			paths, err := literalpaths.CanonicalPaths(tc.paths)
			if err != nil {
				t.Fatal(err)
			}
			selected, err := selectRestoreCatalog(context.Background(), c, paths)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for name, node := range selected.Entries {
				names = append(names, name)
				if !reflect.DeepEqual(node, c.Entries[name]) {
					t.Fatal("selected native metadata rewritten")
				}
			}
			sort.Strings(names)
			if !reflect.DeepEqual(names, tc.names) || selected.Files != tc.files || selected.Bytes != tc.bytes || selected.Trees != c.Trees || objectDigest(selected.Root) != objectDigest(c.Root) {
				t.Fatal("selected catalog differs", names)
			}
		})
	}
	whole, err := selectRestoreCatalog(context.Background(), c, []string{"."})
	if err != nil || objectDigest(whole) != before || objectDigest(c) != before {
		t.Fatal("whole-root catalog identity changed")
	}
}

func TestRestoreCatalogSelectionRejectsMissingNoncanonicalAndSymlinkTraversal(t *testing.T) {
	c := selectionCatalog(t)
	for _, paths := range [][]string{nil, {}, {"missing"}, {"parent/missing"}, {"parent/link/child"}, {"parent/file[1]*?/child"}, {"../parent"}, {"/parent"}, {"parent", "parent/alias"}, {"parent/alias", "parent/alias"}, {".", "parent"}, {"parent/alias", "parent-like"}} {
		if _, err := selectRestoreCatalog(context.Background(), c, paths); err == nil {
			t.Fatal("unsupported selection accepted", paths)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := selectRestoreCatalog(ctx, c, []string{"."}); err == nil {
		t.Fatal("canceled whole-root selection accepted")
	}
}
