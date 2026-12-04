// Package sourcemanifest owns the structural expected-contents manifest that
// the pinned source launcher records before the engine reads a source. The
// completion owner compares a backup point against it exactly. A manifest is
// expected-state evidence against silent failures, not backup success and not
// proof against a compromised client.
package sourcemanifest

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/strictjson"
)

// Format is the structural manifest format: path, kind, size and link target.
// The content-digest selection of the lab profile remains a separate format.
const Format = 2

// Limits bound one manifest. They are fixed so that a refused manifest never
// silently becomes a partial comparison.
const (
	MaxEntries     = 1 << 20
	MaxLineBytes   = 9 << 10
	MaxPathBytes   = 4096
	MaxHeaderBytes = 1 << 10
)

var ErrManifest = errors.New("source manifest rejected")

// Binding ties a manifest to one execution. All values come from the launcher's
// private start plan; none is learned from the backup point.
type Binding struct {
	Format             int    `json:"format"`
	Instance           string `json:"instance"`
	JobID              string `json:"job_id"`
	ExecutionID        string `json:"execution_id"`
	PolicyID           string `json:"policy_id"`
	SourceID           string `json:"source_id"`
	RepositoryID       string `json:"repository_id"`
	NativeRepositoryID string `json:"native_repository_id"`
	Entries            uint64 `json:"entries"`
}

// Entry names one root-relative node. Parents are listed explicitly; the root
// itself is not an entry.
type Entry struct {
	Path       string `json:"path"`
	Kind       string `json:"kind"`
	Size       uint64 `json:"size"`
	LinkTarget string `json:"link_target,omitempty"`
}

func hexID(value string, size int) bool {
	raw, err := hex.DecodeString(value)
	return err == nil && len(raw) == size && hex.EncodeToString(raw) == value
}

func (b Binding) valid() bool {
	return b.Format == Format && hexID(b.Instance, 16) && identifiers.Valid(b.JobID) && hexID(b.ExecutionID, 16) && identifiers.Valid(b.PolicyID) && identifiers.Valid(b.SourceID) && identifiers.Valid(b.RepositoryID) && hexID(b.NativeRepositoryID, 32) && b.Entries <= MaxEntries
}

func validPath(name string) bool {
	if name == "" || name == "." || len(name) > MaxPathBytes || !utf8.ValidString(name) {
		return false
	}
	canonical, err := literalpaths.CanonicalPaths([]string{name})
	return err == nil && len(canonical) == 1 && canonical[0] == name
}

func (e Entry) valid() bool {
	if !validPath(e.Path) {
		return false
	}
	switch e.Kind {
	case "file":
		return e.LinkTarget == ""
	case "dir":
		return e.Size == 0 && e.LinkTarget == ""
	case "symlink":
		return e.Size == 0 && e.LinkTarget != "" && len(e.LinkTarget) <= MaxPathBytes && utf8.ValidString(e.LinkTarget) && !strings.ContainsRune(e.LinkTarget, 0)
	default:
		return false
	}
}

// Build walks a whole source tree without following links and returns its
// sorted entries. It is BuildSelection with the root as the only path.
func Build(fsys fs.FS) ([]Entry, error) {
	return BuildSelection(fsys, []string{"."}, nil)
}

// excluded reports whether name is a literal exclude or lies below one.
func excluded(name string, excludes map[string]bool) bool {
	for current := name; current != "."; current = path.Dir(current) {
		if excludes[current] {
			return true
		}
	}
	return false
}

// BuildSelection records exactly what the launcher's engine call is asked to
// read: every selected path with its subtree, the parent directories that lead
// to it, minus literal excluded subtrees. Links are never followed. Special
// files, an excluded selection or a missing selected path yield no manifest
// instead of a weaker one.
func BuildSelection(fsys fs.FS, paths, excludes []string) ([]Entry, error) {
	links, ok := fsys.(fs.ReadLinkFS)
	if !ok || len(paths) < 1 {
		return nil, ErrManifest
	}
	skip := make(map[string]bool, len(excludes))
	for _, name := range excludes {
		if !validPath(name) {
			return nil, ErrManifest
		}
		skip[name] = true
	}
	found := map[string]Entry{}
	add := func(e Entry) error {
		if !e.valid() {
			return ErrManifest
		}
		if previous, seen := found[e.Path]; seen {
			if previous != e {
				return ErrManifest
			}
			return nil
		}
		if len(found) >= MaxEntries {
			return ErrManifest
		}
		found[e.Path] = e
		return nil
	}
	visit := func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return ErrManifest
		}
		if name == "." {
			if !d.IsDir() {
				return ErrManifest
			}
			return nil
		}
		if excluded(name, skip) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		var e Entry
		switch mode := d.Type(); {
		case mode.IsDir():
			e = Entry{Path: name, Kind: "dir"}
		case mode&fs.ModeSymlink != 0:
			target, err := links.ReadLink(name)
			if err != nil {
				return ErrManifest
			}
			e = Entry{Path: name, Kind: "symlink", LinkTarget: target}
		case mode.IsRegular():
			info, err := d.Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() < 0 {
				return ErrManifest
			}
			e = Entry{Path: name, Kind: "file", Size: uint64(info.Size())}
		default:
			return ErrManifest
		}
		return add(e)
	}
	for _, selected := range paths {
		if selected != "." && (!validPath(selected) || excluded(selected, skip)) {
			return nil, ErrManifest
		}
		// Parent directories of a selected path are part of the native tree.
		if selected != "." {
			for parent := path.Dir(selected); parent != "."; parent = path.Dir(parent) {
				info, err := fs.Lstat(fsys, parent)
				if err != nil || !info.IsDir() {
					return nil, ErrManifest
				}
				if err := add(Entry{Path: parent, Kind: "dir"}); err != nil {
					return nil, ErrManifest
				}
			}
			info, err := fs.Lstat(fsys, selected)
			if err != nil {
				return nil, ErrManifest
			}
			if !info.IsDir() {
				// A selected non-directory is one node; WalkDir would follow
				// nothing here, but its entry must come from the same rules.
				if err := visit(selected, fs.FileInfoToDirEntry(info), nil); err != nil {
					return nil, ErrManifest
				}
				continue
			}
		}
		if err := fs.WalkDir(fsys, selected, visit); err != nil {
			return nil, ErrManifest
		}
	}
	entries := make([]Entry, 0, len(found))
	for _, e := range found {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// Write encodes the canonical manifest: one header line, then one line per
// entry in strictly increasing path order.
func Write(w io.Writer, b Binding, entries []Entry) error {
	b.Format = Format
	b.Entries = uint64(len(entries))
	if !b.valid() {
		return ErrManifest
	}
	out := bufio.NewWriter(w)
	header, err := json.Marshal(b)
	if err != nil || len(header) > MaxHeaderBytes {
		return ErrManifest
	}
	if _, err = out.Write(append(header, '\n')); err != nil {
		return ErrManifest
	}
	previous := ""
	for _, e := range entries {
		if !e.valid() || (previous != "" && e.Path <= previous) {
			return ErrManifest
		}
		previous = e.Path
		line, err := json.Marshal(e)
		if err != nil || len(line) > MaxLineBytes {
			return ErrManifest
		}
		if _, err = out.Write(append(line, '\n')); err != nil {
			return ErrManifest
		}
	}
	if out.Flush() != nil {
		return ErrManifest
	}
	return nil
}

// Read decodes and fully validates a manifest stream: canonical lines, strict
// fields, sorted unique paths, declared count and explicit parent directories.
// Any deviation rejects the whole manifest.
func Read(r io.Reader) (Binding, []Entry, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 4096), MaxLineBytes+1)
	if !scanner.Scan() {
		return Binding{}, nil, ErrManifest
	}
	var b Binding
	header := scanner.Bytes()
	if len(header) > MaxHeaderBytes || strictjson.Decode(header, &b) != nil || !b.valid() || !canonical(header, b) {
		return Binding{}, nil, ErrManifest
	}
	kinds := make(map[string]string)
	entries := make([]Entry, 0, int(min(b.Entries, 4096)))
	previous := ""
	for scanner.Scan() {
		line := scanner.Bytes()
		var e Entry
		if uint64(len(entries)) >= b.Entries || len(line) > MaxLineBytes || strictjson.Decode(line, &e) != nil || !e.valid() || !canonical(line, e) || (previous != "" && e.Path <= previous) {
			return Binding{}, nil, ErrManifest
		}
		previous = e.Path
		kinds[e.Path] = e.Kind
		entries = append(entries, e)
	}
	if scanner.Err() != nil || uint64(len(entries)) != b.Entries {
		return Binding{}, nil, ErrManifest
	}
	for _, e := range entries {
		if parent := path.Dir(e.Path); parent != "." && kinds[parent] != "dir" {
			return Binding{}, nil, ErrManifest
		}
	}
	return b, entries, nil
}

func canonical(line []byte, value any) bool {
	encoded, err := json.Marshal(value)
	return err == nil && bytes.Equal(encoded, line)
}

// ErrMismatch reports that a point differs from its manifest. It is never a
// reason to retry, repair or accept a subset.
var ErrMismatch = errors.New("backup point differs from source manifest")

// Compare checks that the actual point lists exactly the expected entries:
// same path set, kind, regular file size and link target. Order of actual is
// irrelevant; duplicates in actual are a mismatch.
func Compare(expected []Entry, actual []Entry) error {
	if len(expected) != len(actual) {
		return ErrMismatch
	}
	want := make(map[string]Entry, len(expected))
	for _, e := range expected {
		if _, dup := want[e.Path]; dup {
			return ErrMismatch
		}
		want[e.Path] = e
	}
	for _, a := range actual {
		e, ok := want[a.Path]
		if !ok || e != a {
			return ErrMismatch
		}
		delete(want, a.Path)
	}
	if len(want) != 0 {
		return ErrMismatch
	}
	return nil
}
