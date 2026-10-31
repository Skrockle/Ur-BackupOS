// Package literalpaths shares literal restore selection rules without importing
// controller state, secrets or the native engine.
package literalpaths

import (
	"encoding/json"
	"errors"
	"io/fs"
	"sort"
	"strings"
)

var ErrSelection = errors.New("restore selection rejected")

// CanonicalPaths returns a defensive minimal sorted union of relative POSIX
// paths. They are literal names, never engine glob patterns or host paths.
// Backslash requires a separately qualified cross-platform mapping profile.
func CanonicalPaths(paths []string) ([]string, error) {
	if len(paths) < 1 || len(paths) > 32 {
		return nil, ErrSelection
	}
	bytes := 0
	whole := false
	for _, name := range paths {
		bytes += len(name)
		if len(name) > 4096 || bytes > 16<<10 || !fs.ValidPath(name) || strings.ContainsRune(name, '\\') {
			return nil, ErrSelection
		}
		for _, r := range name {
			if r < 32 || r == 127 {
				return nil, ErrSelection
			}
		}
		whole = whole || name == "."
	}
	if whole {
		return []string{"."}, nil
	}
	ordered := append([]string(nil), paths...)
	sort.Strings(ordered)
	out := make([]string, 0, len(ordered))
	for _, name := range ordered {
		covered := false
		for _, parent := range out {
			if parent == "." || parent == name || strings.HasPrefix(name, parent+"/") {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, name)
		}
	}
	encoded, _ := json.Marshal(out)
	if len(encoded) > 24<<10 {
		return nil, ErrSelection
	}
	return out, nil
}

// LiteralPattern escapes the metacharacters of a native restic selector.
// Callers must first validate canonical paths and fix the snapshot/root/command;
// this function is not a parser, permission or general command constructor.
func LiteralPattern(value string) string {
	return strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[", "]", "\\]").Replace(value)
}
