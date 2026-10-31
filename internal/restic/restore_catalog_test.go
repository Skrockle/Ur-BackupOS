package restic

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func catalogNode(name, kind string) nativeTreeNode {
	mode := os.FileMode(0600)
	if kind == "dir" {
		mode = os.ModeDir | 0700
	}
	if kind == "symlink" {
		mode = os.ModeSymlink | 0777
	}
	mtime, atime := time.Unix(1700000000, 123), time.Unix(1700000000, 456)
	uid, gid := uint32(1000), uint32(1000)
	n := nativeTreeNode{Name: name, Type: kind, Mode: &mode, ModTime: &mtime, AccessTime: &atime, UID: &uid, GID: &gid, Content: json.RawMessage("null")}
	if kind == "dir" {
		id := strings.Repeat("a", 64)
		n.Subtree = &id
	}
	if kind == "file" {
		n.Inode = 1
		n.Links = 1
	}
	if kind == "symlink" {
		n.LinkTarget = "file"
	}
	return n
}
func catalogJSON(t *testing.T, nodes ...nativeTreeNode) []byte {
	t.Helper()
	if nodes == nil {
		nodes = []nativeTreeNode{}
	}
	raw, err := json.Marshal(struct {
		Nodes []nativeTreeNode `json:"nodes"`
	}{nodes})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestRestoreCatalogTraversesAuthenticatedTreesAndReusesNativeReads(t *testing.T) {
	root := catalogNode("root", "dir")
	a := catalogNode("a", "dir")
	b := catalogNode("b", "dir")
	child := strings.Repeat("b", 64)
	a.Subtree = &child
	b.Subtree = &child
	file := catalogNode("file", "file")
	calls := map[string]int{}
	catalog, err := buildRestoreCatalog(context.Background(), root, func(id string) ([]byte, error) {
		calls[id]++
		if id == *root.Subtree {
			return catalogJSON(t, a, b), nil
		}
		return catalogJSON(t, file), nil
	})
	if err != nil || len(catalog.Entries) != 4 || catalog.Files != 2 || calls[child] != 1 {
		t.Fatal("native tree/catalog reuse differs", err)
	}
}
func TestRestoreCatalogRejectsUnsupportedIncompleteOrCyclicNodes(t *testing.T) {
	for _, kind := range []string{"cycle", "error", "unknown-type", "missing-owner", "foreign-mode", "generic", "invalid-content", "hardlink-identity", "invalid-name"} {
		t.Run(kind, func(t *testing.T) {
			root := catalogNode("root", "dir")
			node := catalogNode("file", "file")
			switch kind {
			case "cycle":
				node = catalogNode("loop", "dir")
			case "error":
				node.Error = "incomplete"
			case "unknown-type":
				node.Type = "fifo"
			case "missing-owner":
				node.UID = nil
			case "foreign-mode":
				mode := os.ModeDir | 0600
				node.Mode = &mode
			case "generic":
				node.GenericAttributes = map[string]json.RawMessage{"future": json.RawMessage(`true`)}
			case "invalid-content":
				node.Size = 1
			case "hardlink-identity":
				node.Links = 2
			case "invalid-name":
				node.Name = ".."
			}
			if _, err := buildRestoreCatalog(context.Background(), root, func(string) ([]byte, error) { return catalogJSON(t, node), nil }); err == nil {
				t.Fatal("unsupported native catalog accepted")
			}
		})
	}
}

func FuzzRestoreCatalog(f *testing.F) {
	f.Add([]byte(`{"nodes":[]}`))
	f.Add([]byte(`{"nodes":null}`))
	seed, err := json.Marshal(struct {
		Nodes []nativeTreeNode `json:"nodes"`
	}{[]nativeTreeNode{catalogNode("empty", "file")}})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed)
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > maxOutput {
			return
		}
		catalog, err := buildRestoreCatalog(context.Background(), catalogNode("root", "dir"), func(string) ([]byte, error) { return raw, nil })
		if err == nil && (len(catalog.Entries) > maxRestoreEntries || catalog.Trees > maxRestoreTrees || catalog.Bytes > maxRestoreBytes) {
			t.Fatal("catalog escaped limits")
		}
	})
}
