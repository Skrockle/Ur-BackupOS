package restic

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/strictjson"
)

// directoryDisplay is private, sanitized display data. It never qualifies a
// native point, restores contents, or authorizes reading a persisted result.
type directoryDisplay struct {
	entries map[string]RestoreDirectoryEntry
}

func directorySelection(name string) (bool, string) {
	_, err := literalpaths.CanonicalPaths([]string{name})
	if err != nil {
		return false, "unsupported-literal-path"
	}
	return true, ""
}
func validDisplayEntry(e RestoreDirectoryEntry) bool {
	if e.Path == "." || !utf8.ValidString(e.Path) || !validCatalogPath(e.Path) || strings.Count(e.Path, "/") > 64 || e.Name != path.Base(e.Path) || e.Modified.IsZero() || e.Modified.Year() < 1 || e.Modified.Year() > 9999 {
		return false
	}
	_, offset := e.Modified.Zone()
	if offset != 0 {
		return false
	}
	switch e.Type {
	case "file":
		if e.Size > maxRestoreBytes {
			return false
		}
	case "dir", "symlink":
		if e.Size != 0 {
			return false
		}
	default:
		return false
	}
	selectable, issue := directorySelection(e.Path)
	return selectable == e.Selectable && issue == e.SelectionIssue
}
func (c *directoryDisplay) validate(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || c == nil || c.entries == nil || len(c.entries) > maxRestoreEntries {
		return ErrProtocol
	}
	var total uint64
	for name, e := range c.entries {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		if name != e.Path || !validDisplayEntry(e) || e.Size > maxRestoreBytes-total {
			return ErrProtocol
		}
		total += e.Size
		if parent := path.Dir(name); parent != "." {
			p, ok := c.entries[parent]
			if !ok || p.Type != "dir" {
				return ErrProtocol
			}
		}
	}
	return nil
}

// encodeDirectoryDisplay enforces the total byte budget while assembling
// individual bounded entries. It does not marshal an entire unbounded array.
func encodeDirectoryDisplay(ctx context.Context, c *directoryDisplay) ([]byte, error) {
	if err := c.validate(ctx); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(c.entries))
	for name := range c.entries {
		names = append(names, name)
	}
	sort.Strings(names)
	var output bytes.Buffer
	output.WriteString(`{"format":1,"entries":[`)
	for i, name := range names {
		if ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		entry := c.entries[name]
		entry.Modified = entry.Modified.UTC()
		raw, err := json.Marshal(entry)
		extra := len(raw) + 2 // final array/object delimiters
		if i > 0 {
			extra++
		}
		if err != nil || extra > maxRestoreMetadata-output.Len() {
			return nil, ErrProtocol
		}
		if i > 0 {
			output.WriteByte(',')
		}
		output.Write(raw)
	}
	output.WriteString("]}")
	return output.Bytes(), nil
}

// decodeDirectoryDisplay is a format validator, not proof of native provenance.
// The surrounding result owner must bind the bytes to authenticated evidence.
func decodeDirectoryDisplay(ctx context.Context, raw []byte) (*directoryDisplay, error) {
	if ctx == nil || ctx.Err() != nil || len(raw) == 0 || len(raw) > maxRestoreMetadata {
		return nil, ErrProtocol
	}
	var envelope struct {
		Format  int             `json:"format"`
		Entries json.RawMessage `json:"entries"`
	}
	if strictjson.Decode(raw, &envelope) != nil || envelope.Format != 1 || len(envelope.Entries) == 0 {
		return nil, ErrProtocol
	}
	decoder := json.NewDecoder(bytes.NewReader(envelope.Entries))
	decoder.DisallowUnknownFields()
	token, err := decoder.Token()
	if err != nil || token != json.Delim('[') {
		return nil, ErrProtocol
	}
	result := &directoryDisplay{entries: map[string]RestoreDirectoryEntry{}}
	previous := ""
	for decoder.More() {
		if ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		if len(result.entries) >= maxRestoreEntries {
			return nil, ErrProtocol
		}
		var entry RestoreDirectoryEntry
		if decoder.Decode(&entry) != nil || !validDisplayEntry(entry) || entry.Path <= previous {
			return nil, ErrProtocol
		}
		entry.Modified = entry.Modified.UTC()
		result.entries[entry.Path] = entry
		previous = entry.Path
	}
	token, err = decoder.Token()
	if err != nil || token != json.Delim(']') {
		return nil, ErrProtocol
	}
	var tail any
	if decoder.Decode(&tail) != io.EOF {
		return nil, ErrProtocol
	}
	if err := result.validate(ctx); err != nil {
		return nil, err
	}
	canonical, err := encodeDirectoryDisplay(ctx, result)
	if err != nil || !bytes.Equal(raw, canonical) {
		return nil, ErrProtocol
	}
	return result, nil
}
