package restic

import (
	"context"
	"path"
	"slices"
	"strings"

	"ur-backupos/internal/literalpaths"
)

// selectRestoreCatalog projects only an already authenticated and validated
// buildRestoreCatalog result. It is not a parser, claim or execution grant.
func selectRestoreCatalog(ctx context.Context, c *restoreCatalog, paths []string) (*restoreCatalog, error) {
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	canonical, err := literalpaths.CanonicalPaths(paths)
	if err != nil || !slices.Equal(paths, canonical) || c == nil {
		return nil, ErrProtocol
	}
	if len(paths) == 1 && paths[0] == "." {
		return c, nil
	}
	parents := make(map[string]bool)
	for _, name := range paths {
		if _, exists := c.Entries[name]; !exists {
			return nil, ErrIdentity
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			node, exists := c.Entries[parent]
			if !exists || node.Type != "dir" {
				return nil, ErrIdentity
			}
			parents[parent] = true
		}
	}
	selected := &restoreCatalog{Root: c.Root, Entries: make(map[string]nativeTreeNode), Trees: c.Trees, ServiceOwner: c.ServiceOwner}
	for name, node := range c.Entries {
		if ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		include := parents[name]
		for _, choice := range paths {
			if name == choice || strings.HasPrefix(name, choice+"/") {
				include = true
				break
			}
		}
		if include {
			selected.Entries[name] = node
			if bits := c.Special[name]; bits != 0 {
				selected.addSpecial(name, bits)
			}
			if node.Type == "file" {
				selected.Files++
				selected.Bytes += node.Size
			}
		}
	}
	if bits := c.Special["."]; bits != 0 {
		selected.addSpecial(".", bits)
	}
	return selected, nil
}

func (c *restoreCatalog) addSpecial(name string, bits uint32) {
	if c.Special == nil {
		c.Special = map[string]uint32{}
	}
	c.Special[name] = bits
}
