package restic

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"unicode/utf8"
)

const maxRestoreEntries = 100000
const maxRestoreTrees = 1024
const maxRestoreMetadata = 64 << 20
const maxRestoreBytes = uint64(1 << 50)

type restoreCatalog struct {
	Root    nativeTreeNode
	Entries map[string]nativeTreeNode
	Files   int
	Bytes   uint64
	Trees   int
}

func validateCatalogNode(n nativeTreeNode) error {
	if !treeComponent(n.Name) || !utf8.ValidString(n.Name) {
		return ErrProtocol
	}
	if _, err := requiredNodeMetadata(n); err != nil {
		return err
	}
	if n.Type == "dir" {
		_, err := directoryMetadata(n)
		return err
	}
	if n.Subtree != nil || n.Device != 0 {
		return ErrProtocol
	}
	switch n.Type {
	case "file":
		if *n.Mode & ^os.ModePerm != 0 || n.LinkTarget != "" || n.LinkTargetRaw != nil || n.Inode == 0 || n.Links == 0 || n.Links > 1 && n.DeviceID == 0 || n.Size > maxRestoreBytes || len(n.Content) == 0 {
			return ErrProtocol
		}
		var chunks []string
		if json.Unmarshal(n.Content, &chunks) != nil || len(chunks) > 65536 || n.Size > 0 && len(chunks) == 0 || n.Size == 0 && len(chunks) != 0 {
			return ErrProtocol
		}
		for _, id := range chunks {
			if !digestID(id) {
				return ErrProtocol
			}
		}
	case "symlink":
		if *n.Mode != os.ModeSymlink|0777 || strings.TrimSpace(string(n.Content)) != "null" || n.Size != 0 || n.Links > 1 {
			return ErrProtocol
		}
		target := n.LinkTarget
		if n.LinkTargetRaw != nil {
			target = string(n.LinkTargetRaw)
		}
		if len(target) == 0 || len(target) > 4096 || !utf8.ValidString(target) || strings.ContainsRune(target, 0) {
			return ErrProtocol
		}
	default:
		return ErrProtocol
	}
	return nil
}

func buildRestoreCatalog(ctx context.Context, root nativeTreeNode, load func(string) ([]byte, error)) (*restoreCatalog, error) {
	if root.Type != "dir" || validateCatalogNode(root) != nil {
		return nil, ErrProtocol
	}
	c := &restoreCatalog{Root: root, Entries: map[string]nativeTreeNode{}}
	cache := map[string][]nativeTreeNode{}
	active := map[string]bool{}
	readBytes, expandedBytes := 0, 0
	groups := map[string]string{}
	var visit func(string, string, int) error
	visit = func(prefix, id string, depth int) error {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		if depth > 64 || active[id] {
			return ErrProtocol
		}
		nodes, ok := cache[id]
		if !ok {
			if len(cache) >= maxRestoreTrees {
				return ErrProtocol
			}
			raw, err := load(id)
			if err != nil {
				return err
			}
			readBytes += len(raw)
			if readBytes > maxRestoreMetadata {
				return ErrProtocol
			}
			nodes, err = parseNativeTree(raw)
			if err != nil {
				return err
			}
			cache[id] = nodes
		}
		active[id] = true
		defer delete(active, id)
		for _, node := range nodes {
			if ctx.Err() != nil {
				return ErrUnavailable
			}
			if validateCatalogNode(node) != nil || len(c.Entries) >= maxRestoreEntries {
				return ErrProtocol
			}
			name := path.Join(prefix, node.Name)
			if len(name) > 4096 {
				return ErrProtocol
			}
			if _, exists := c.Entries[name]; exists {
				return ErrProtocol
			}
			encoded, err := json.Marshal(node)
			if err != nil {
				return ErrProtocol
			}
			expandedBytes += len(name) + len(encoded)
			if expandedBytes > maxRestoreMetadata {
				return ErrProtocol
			}
			c.Entries[name] = node
			if node.Type == "file" {
				if node.Size > maxRestoreBytes-c.Bytes {
					return ErrProtocol
				}
				c.Bytes += node.Size
				c.Files++
				if node.Links > 1 {
					key := objectDigest(struct{ Device, Inode uint64 }{node.DeviceID, node.Inode})
					copy := node
					copy.Name = ""
					value := objectDigest(copy)
					if previous, exists := groups[key]; exists && previous != value {
						return ErrProtocol
					}
					groups[key] = value
				}
			}
			if node.Type == "dir" {
				if err := visit(name, *node.Subtree, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit("", *root.Subtree, 0); err != nil {
		return nil, err
	}
	c.Trees = len(cache)
	return c, nil
}
