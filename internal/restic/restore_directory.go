package restic

import (
	"context"
	"encoding/json"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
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
	display, err := c.directoryDisplay(ctx)
	if err != nil {
		return RestoreDirectoryPage{}, err
	}
	return display.page(ctx, directory, offset)
}

// directoryDisplay drops all native metadata which the browser does not need.
// The result is detached from the authenticated native catalog.
func (c *restoreCatalog) directoryDisplay(ctx context.Context) (*directoryDisplay, error) {
	if ctx == nil || ctx.Err() != nil || c == nil || c.Entries == nil || len(c.Entries) > maxRestoreEntries || validateDirectoryNode(c.Root) != nil {
		return nil, ErrProtocol
	}
	result := &directoryDisplay{entries: make(map[string]RestoreDirectoryEntry, len(c.Entries))}
	for name, node := range c.Entries {
		if ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		if name == "." || !validCatalogPath(name) || path.Base(name) != node.Name || validateDirectoryNode(node) != nil {
			return nil, ErrProtocol
		}
		entry := RestoreDirectoryEntry{Name: node.Name, Path: name, Type: node.Type, Modified: node.ModTime.UTC()}
		if node.Type == "file" {
			entry.Size = node.Size
		}
		entry.Selectable, entry.SelectionIssue = directorySelection(name)
		result.entries[name] = entry
	}
	if err := result.validate(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *directoryDisplay) page(ctx context.Context, directory string, offset int) (RestoreDirectoryPage, error) {
	empty := RestoreDirectoryPage{}
	if ctx == nil || ctx.Err() != nil || !validCatalogPath(directory) || offset < 0 || offset > maxRestoreEntries {
		return empty, ErrProtocol
	}
	if err := c.validate(ctx); err != nil {
		return empty, err
	}
	if directory != "." {
		node, ok := c.entries[directory]
		if !ok || node.Type != "dir" {
			return empty, ErrUnavailable
		}
	}
	children := make([]RestoreDirectoryEntry, 0)
	for name, entry := range c.entries {
		if ctx.Err() != nil {
			return empty, ErrUnavailable
		}
		if path.Dir(name) == directory {
			children = append(children, entry)
		}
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
