package restic

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func directoryCatalog(t *testing.T) *restoreCatalog {
	t.Helper()
	root := catalogNode("PRIVATE-SOURCE-LEAF", "dir")
	folder := catalogNode("directory", "dir")
	child := strings.Repeat("b", 64)
	folder.Subtree = &child
	empty := catalogNode("empty", "dir")
	emptyID := strings.Repeat("c", 64)
	empty.Subtree = &emptyID
	link := catalogNode("link", "symlink")
	link.LinkTarget = "/PRIVATE/ORIGINAL/ROOT"
	nodes := []nativeTreeNode{folder, empty, link, catalogNode("!literal[1]*?.txt", "file"), catalogNode("-Übersicht 空.txt", "file"), catalogNode("line\nbreak", "file"), catalogNode(`back\slash`, "file")}
	for i := 0; i < 51; i++ {
		nodes = append(nodes, catalogNode(fmt.Sprintf("file-%02d", i), "file"))
	}
	encoded := func(nodes ...nativeTreeNode) []byte {
		for i := range nodes {
			quoted := strconv.Quote(nodes[i].Name)
			nodes[i].Name = quoted[1 : len(quoted)-1]
		}
		return catalogJSON(t, nodes...)
	}
	result, err := buildRestoreCatalog(context.Background(), root, func(id string) ([]byte, error) {
		switch id {
		case *root.Subtree:
			return encoded(append([]nativeTreeNode(nil), nodes...)...), nil
		case child:
			return encoded(catalogNode("nested", "file")), nil
		case emptyID:
			return catalogJSON(t), nil
		}
		return nil, ErrProtocol
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func TestRestoreDirectoryPagesAreStableBoundedAndSanitized(t *testing.T) {
	catalog := directoryCatalog(t)
	var all []RestoreDirectoryEntry
	offset := 0
	for pages := 0; pages < 4; pages++ {
		page, err := catalog.directoryPage(context.Background(), ".", offset)
		if err != nil || page.Total != 58 || page.Offset != offset || len(page.Entries) > 25 || page.Parent != "" {
			t.Fatal("page bounds", page, err)
		}
		if offset == 0 && (page.Entries[0].Name != "directory" || page.Entries[1].Name != "empty" || page.PreviousOffset != -1) {
			t.Fatal("directory ordering", page)
		}
		raw, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, hidden := range []string{"PRIVATE", `"uid"`, `"gid"`, `"content"`, `"subtree"`, `"linktarget"`, `"extended_attributes"`} {
			if strings.Contains(string(raw), hidden) {
				t.Fatal("private metadata exposed", hidden)
			}
		}
		all = append(all, page.Entries...)
		if page.NextOffset == -1 {
			break
		}
		offset = page.NextOffset
	}
	if len(all) != 58 {
		t.Fatal("pagination lost entries", len(all))
	}
	seen := map[string]bool{}
	for _, entry := range all {
		if seen[entry.Path] {
			t.Fatal("duplicate page member")
		}
		seen[entry.Path] = true
		unsupported := strings.ContainsAny(entry.Path, "\n\\")
		if entry.Selectable == unsupported || (unsupported && entry.SelectionIssue != "unsupported-literal-path") {
			t.Fatal("literal syntax misrepresented", entry)
		}
	}
	page, err := catalog.directoryPage(context.Background(), "directory", 0)
	if err != nil || page.Total != 1 || page.Parent != "." || page.Entries[0].Path != "directory/nested" {
		t.Fatal("direct children", page, err)
	}
	page.Entries[0].Name = "mutated-by-client"
	next, err := catalog.directoryPage(context.Background(), "directory", 0)
	if err != nil || next.Entries[0].Name != "nested" {
		t.Fatal("projection aliases catalog")
	}
	empty, err := catalog.directoryPage(context.Background(), "empty", 0)
	raw, _ := json.Marshal(empty)
	if err != nil || empty.Total != 0 || empty.NextOffset != -1 || !strings.Contains(string(raw), `"entries":[]`) {
		t.Fatal("empty directory misrepresented", empty, err)
	}
}
func TestRestoreDirectoryRejectsTraversalSymlinksOffsetsAndInvalidCatalog(t *testing.T) {
	for _, name := range []string{"../outside", "/absolute", "directory/../empty", "directory/", "link", "file-00", "missing"} {
		t.Run(name, func(t *testing.T) {
			page, err := directoryCatalog(t).directoryPage(context.Background(), name, 0)
			if err == nil || page.Directory != "" {
				t.Fatal("invalid directory exposed", name)
			}
		})
	}
	for _, offset := range []int{-1, 58, 100001} {
		if _, err := directoryCatalog(t).directoryPage(context.Background(), ".", offset); err == nil {
			t.Fatal("invalid offset accepted", offset)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if page, err := directoryCatalog(t).directoryPage(ctx, ".", 0); err == nil || len(page.Entries) != 0 {
		t.Fatal("cancelled page returned data")
	}
	for _, mutate := range []func(*restoreCatalog){
		func(c *restoreCatalog) { n := c.Entries["file-00"]; n.ModTime = nil; c.Entries["file-00"] = n },
		func(c *restoreCatalog) { c.Entries["../outside"] = catalogNode("outside", "file") },
		func(c *restoreCatalog) { c.Entries["link/child"] = catalogNode("child", "file") },
		func(c *restoreCatalog) { n := c.Entries["file-00"]; n.Name = "other"; c.Entries["file-00"] = n },
	} {
		c := directoryCatalog(t)
		mutate(c)
		if page, err := c.directoryPage(context.Background(), ".", 0); err == nil || len(page.Entries) != 0 {
			t.Fatal("invalid catalog partially exposed")
		}
	}
}

func TestRestoreDirectoryConcurrentPagesDoNotMutateMetadata(t *testing.T) {
	c := directoryCatalog(t)
	node := c.Entries["file-00"]
	node.Attributes = []rootAttribute{{Name: "user.z-private", Value: []byte("PRIVATE-ATTRIBUTE")}, {Name: "user.a-private", Value: []byte("PRIVATE-ATTRIBUTE")}}
	node.Size = 7
	node.Content = json.RawMessage(`["` + strings.Repeat("d", 64) + `"]`)
	c.Entries["file-00"] = node
	original := append([]rootAttribute(nil), node.Attributes...)
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 8 {
				page, err := c.directoryPage(context.Background(), ".", 0)
				if err != nil {
					errors <- err
					return
				}
				for _, entry := range page.Entries {
					if entry.Name == "file-00" && (entry.Size != 7 || !entry.Modified.Equal(*node.ModTime) || entry.Modified.Location() != time.UTC) {
						errors <- ErrProtocol
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Entries["file-00"].Attributes, original) {
		t.Fatal("page canonicalized caller-owned metadata")
	}
	page, err := c.directoryPage(context.Background(), ".", 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "PRIVATE-ATTRIBUTE") || strings.Contains(string(raw), strings.Repeat("d", 64)) {
		t.Fatal("private attribute/content ID exposed")
	}
}

func FuzzRestoreDirectory(f *testing.F) {
	for _, directory := range []string{".", "directory", "empty", "link", "../outside", "line\nbreak"} {
		f.Add(directory, 0)
	}
	f.Add(".", 25)
	f.Add(".", -1)
	f.Add(".", 100001)
	f.Fuzz(func(t *testing.T, directory string, offset int) {
		if len(directory) > 8192 {
			return
		}
		c := directoryCatalog(t)
		page, err := c.directoryPage(context.Background(), directory, offset)
		if err != nil {
			return
		}
		raw, err := json.Marshal(page)
		if err != nil || len(raw) > maxRestoreDirectoryPageBytes || page.Directory != directory || len(page.Entries) > restoreDirectoryPageSize || page.Total > len(c.Entries) || page.Offset != offset {
			t.Fatal("page escaped bounds")
		}
		for _, entry := range page.Entries {
			if path.Dir(entry.Path) != directory {
				t.Fatal("non-child exposed")
			}
		}
	})
}
