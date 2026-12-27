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
	// ServiceOwner and Special are set only for files of another computer:
	// Special holds the setuid, setgid and sticky bits (07000) by name. The
	// nodes then carry the mode without them, and the target must too.
	ServiceOwner bool              `json:"-"` // bound by the plan of the execution
	Special      map[string]uint32 `json:",omitempty"`
}

const specialModes = os.ModeSetuid | os.ModeSetgid | os.ModeSticky

func takeSpecialMode(n *nativeTreeNode) uint32 {
	if n.Mode == nil || n.Type != "dir" && n.Type != "file" || *n.Mode&specialModes == 0 {
		return 0
	}
	var bits uint32
	for flag, bit := range map[os.FileMode]uint32{os.ModeSetuid: 0o4000, os.ModeSetgid: 0o2000, os.ModeSticky: 0o1000} {
		if *n.Mode&flag != 0 {
			bits |= bit
		}
	}
	mode := *n.Mode &^ specialModes
	n.Mode = &mode
	return bits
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
	return buildOwnedRestoreCatalog(ctx, root, false, load)
}

func buildOwnedRestoreCatalog(ctx context.Context, root nativeTreeNode, serviceOwner bool, load func(string) ([]byte, error)) (*restoreCatalog, error) {
	special := map[string]uint32{}
	if serviceOwner {
		if bits := takeSpecialMode(&root); bits != 0 {
			special["."] = bits
		}
	}
	if root.Type != "dir" || validateCatalogNode(root) != nil {
		return nil, ErrProtocol
	}
	c := &restoreCatalog{Root: root, Entries: map[string]nativeTreeNode{}, ServiceOwner: serviceOwner}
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
			var bits uint32
			if serviceOwner {
				bits = takeSpecialMode(&node)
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
			if bits != 0 {
				special[name] = bits
			}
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
	if len(special) != 0 {
		c.Special = special
	}
	return c, nil
}

// ownersChanged counts the entries, with the root, of a saved owner other than
// the service user this process runs as.
func (c *restoreCatalog) ownersChanged() int {
	if !c.ServiceOwner {
		return 0
	}
	uid, gid, count := uint32(os.Geteuid()), uint32(os.Getegid()), 0
	changed := func(n nativeTreeNode) {
		if *n.UID != uid || *n.GID != gid {
			count++
		}
	}
	changed(c.Root)
	for _, node := range c.Entries {
		changed(node)
	}
	return count
}
