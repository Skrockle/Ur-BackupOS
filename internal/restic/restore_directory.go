package restic

import (
	"context"
	"encoding/json"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
	"ur-backupos/internal/literalpaths"
)

const restoreDirectoryPageSize = 25
const maxRestoreDirectoryPageBytes = 1 << 20

// RestoreDirectoryEntry is a sanitized observation of authenticated metadata.
// Selectable describes literal-path syntax only, never restore authorization,
// supported ownership/ACLs, native contents or a successful restore.
type RestoreDirectoryEntry struct {
	Name           string    `json:"name"`
	Path           string    `json:"path"`
	Type           string    `json:"type"`
	Size           uint64    `json:"size"`
	Modified       time.Time `json:"modified"`
	Selectable     bool      `json:"selectable"`
	SelectionIssue string    `json:"selection_issue,omitempty"`
}
type RestoreDirectoryPage struct {
	Directory      string                  `json:"directory"`
	Parent         string                  `json:"parent"`
	Offset         int                     `json:"offset"`
	Total          int                     `json:"total"`
	PreviousOffset int                     `json:"previous_offset"`
	NextOffset     int                     `json:"next_offset"`
	Entries        []RestoreDirectoryEntry `json:"entries"`
}

func validCatalogPath(value string) bool {
	return len(value) <= 4096 && fs.ValidPath(value) && !strings.ContainsRune(value, 0)
}

func validateDirectoryNode(n nativeTreeNode) error {
	// requiredNodeMetadata canonicalizes attribute ordering; page reads must
	// neither mutate the authenticated catalog nor race another projection.
	n.Attributes = append([]rootAttribute(nil), n.Attributes...)
	return validateCatalogNode(n)
}

// directoryPage projects only a previously authenticated complete catalog. It
// performs no filesystem, engine, Vault, claim, target or journal operation.
// The eventual catalog-result owner must independently bind the point and
// current caller; this value cannot be reused as a grant.
func (c *restoreCatalog) directoryPage(ctx context.Context, directory string, offset int) (RestoreDirectoryPage, error) {
	empty := RestoreDirectoryPage{}
	if ctx == nil || ctx.Err() != nil || c == nil || c.Entries == nil || len(c.Entries) > maxRestoreEntries || validateDirectoryNode(c.Root) != nil || !validCatalogPath(directory) || offset < 0 || offset > maxRestoreEntries {
		return empty, ErrProtocol
	}
	if directory != "." {
		node, ok := c.Entries[directory]
		if !ok || node.Type != "dir" {
			return empty, ErrUnavailable
		}
	}
	children := make([]RestoreDirectoryEntry, 0)
	for name, node := range c.Entries {
		if ctx.Err() != nil {
			return empty, ErrUnavailable
		}
		if name == "." || !validCatalogPath(name) || path.Base(name) != node.Name || validateDirectoryNode(node) != nil {
			return empty, ErrProtocol
		}
		parent := path.Dir(name)
		if parent != "." {
			ancestor, ok := c.Entries[parent]
			if !ok || ancestor.Type != "dir" {
				return empty, ErrProtocol
			}
		}
		if parent != directory {
			continue
		}
		entry := RestoreDirectoryEntry{Name: node.Name, Path: name, Type: node.Type, Modified: node.ModTime.UTC()}
		if node.Type == "file" {
			entry.Size = node.Size
		}
		_, err := literalpaths.CanonicalPaths([]string{name})
		entry.Selectable = err == nil
		if !entry.Selectable {
			entry.SelectionIssue = "unsupported-literal-path"
		}
		children = append(children, entry)
	}
	sort.Slice(children, func(i, j int) bool {
		left, right := children[i], children[j]
		if (left.Type == "dir") != (right.Type == "dir") {
			return left.Type == "dir"
		}
		return left.Name < right.Name
	})
	total := len(children)
	if offset >= total && !(offset == 0 && total == 0) {
		return empty, ErrProtocol
	}
	end := min(offset+restoreDirectoryPageSize, total)
	result := RestoreDirectoryPage{Directory: directory, Offset: offset, Total: total, PreviousOffset: -1, NextOffset: -1, Entries: append([]RestoreDirectoryEntry{}, children[offset:end]...)}
	if directory != "." {
		result.Parent = path.Dir(directory)
	}
	if offset > 0 {
		result.PreviousOffset = max(0, offset-restoreDirectoryPageSize)
	}
	if end < total {
		result.NextOffset = end
	}
	raw, err := json.Marshal(result)
	if err != nil || len(raw) > maxRestoreDirectoryPageBytes {
		return empty, ErrProtocol
	}
	if ctx.Err() != nil {
		return empty, ErrUnavailable
	}
	return result, nil
}
