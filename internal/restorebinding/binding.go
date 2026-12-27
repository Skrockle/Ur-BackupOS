// Package restorebinding owns immutable private restore destination profiles.
// A binding is neither a network DTO nor authority to start or commit a job.
package restorebinding

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
)

var ErrBinding = errors.New("private restore destination binding rejected")

// ErrRoot is ErrBinding for one reason: the directory at the stored path is not
// the one this profile was created for.
var ErrRoot = fmt.Errorf("%w: another directory", ErrBinding)

type Registration struct{ ID, PolicyID, SourceID, RepositoryID, Root string }
type record struct {
	ID           string `json:"id"`
	PolicyID     string `json:"policy_id"`
	SourceID     string `json:"source_id"`
	RepositoryID string `json:"repository_id"`
	Root         string `json:"root"`
	RootIdentity string `json:"root_identity"`
	// StableIdentity recognizes Root after a restart (format 2). Without it
	// the device number in RootIdentity has to be the same again.
	StableIdentity string `json:"stable_identity,omitempty"`
}

func (r record) pin() privatefs.DirectoryPin {
	return privatefs.DirectoryPin{Root: r.RootIdentity, Stable: r.StableIdentity}
}

type disk struct {
	Format   int      `json:"format"`
	Bindings []record `json:"bindings"`
}
type Registry struct{ bindings []Binding }

// Binding deliberately has no exported fields or JSON constructor. Only an
// opened private registry can mint a nonzero checked value.
type Binding struct {
	record record
	pin    privatefs.DirectoryPin // of the record, completed for format 1
	loaded bool
}

func (b Binding) Valid() bool          { return b.loaded && validRecord(b.record) }
func (b Binding) ID() string           { return b.record.ID }
func (b Binding) PolicyID() string     { return b.record.PolicyID }
func (b Binding) SourceID() string     { return b.record.SourceID }
func (b Binding) RepositoryID() string { return b.record.RepositoryID }
func (b Binding) Fingerprint() string {
	if !b.Valid() {
		return ""
	}
	data, _ := json.Marshal(b.record)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func validRecord(r record) bool {
	for _, id := range []string{r.ID, r.PolicyID, r.SourceID, r.RepositoryID} {
		if !identifiers.Valid(id) {
			return false
		}
	}
	return filepath.IsAbs(r.Root) && filepath.Clean(r.Root) == r.Root && r.Root != string(filepath.Separator) && len(r.Root) <= 4096 && !strings.ContainsAny(r.Root, "\r\n\x00") && r.pin().Valid(r.pin().Format())
}
func contains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// openRoot opens the directory at exactly this path, never through a link.
func openRoot(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == string(filepath.Separator) {
		return nil, ErrBinding
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return nil, ErrBinding
	}
	if _, err := privatefs.Destination(filepath.Join(path, "checked-leaf")); err != nil {
		return nil, ErrBinding
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return nil, ErrBinding
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrBinding
	}
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, ErrBinding
	}
	return f, nil
}
func isolated(root, bundle string, protected []string) bool {
	if len(protected) < 1 || len(protected) > 128 {
		return false
	}
	for _, path := range append(append([]string(nil), protected...), bundle) {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return false
		}
		canonical, err := filepath.EvalSymlinks(path)
		if os.IsNotExist(err) {
			canonical, err = privatefs.Destination(path)
		}
		if err != nil || contains(root, canonical) || contains(canonical, root) {
			return false
		}
	}
	return true
}
func validDisk(d disk) bool {
	if len(d.Bindings) < 1 || len(d.Bindings) > 32 {
		return false
	}
	seen := map[string]bool{}
	roots := map[string]string{}
	identities := map[string]string{}
	format := 1
	for i, r := range d.Bindings {
		format = max(format, r.pin().Format())
		key := r.ID + ":" + r.PolicyID
		if !validRecord(r) || seen[key] || roots[r.ID] != "" && roots[r.ID] != r.Root || identities[r.RootIdentity] != "" && identities[r.RootIdentity] != r.ID || r.StableIdentity != "" && identities[r.StableIdentity] != "" && identities[r.StableIdentity] != r.ID {
			return false
		}
		for _, other := range d.Bindings[:i] {
			if (contains(r.Root, other.Root) || contains(other.Root, r.Root)) && (r.ID != other.ID || r.Root != other.Root || r.pin() != other.pin()) {
				return false
			}
		}
		seen[key] = true
		roots[r.ID] = r.Root
		identities[r.RootIdentity] = r.ID
		if r.StableIdentity != "" {
			identities[r.StableIdentity] = r.ID
		}
	}
	return d.Format == format
}

// Initialize provisions metadata only. It never creates a restore target,
// overwrites a profile, reads backup contents or releases a secret.
func Initialize(destination string, registrations []Registration, protected []string) error {
	if len(registrations) < 1 || len(registrations) > 32 {
		return ErrBinding
	}
	d := disk{Format: 1}
	for _, registration := range registrations {
		root, err := openRoot(registration.Root)
		if err != nil {
			return ErrBinding
		}
		pin, err := privatefs.PinDirectory(root)
		root.Close()
		if err != nil || !isolated(registration.Root, destination, protected) {
			return ErrBinding
		}
		d.Bindings = append(d.Bindings, record{registration.ID, registration.PolicyID, registration.SourceID, registration.RepositoryID, registration.Root, pin.Root, pin.Stable})
		d.Format = max(d.Format, pin.Format())
	}
	if !validDisk(d) {
		return ErrBinding
	}
	data, err := json.Marshal(d)
	if err != nil || len(data) > 64<<10 {
		return ErrBinding
	}
	if privatefs.CreateBundle(destination, "restore-destinations-v1", map[string][]byte{"bindings.json": data}) != nil {
		return ErrBinding
	}
	return nil
}
func Open(directory string, protected []string) (*Registry, error) {
	files, err := privatefs.ReadBundle(directory, "restore-destinations-v1", []string{"bindings.json"})
	if err != nil {
		return nil, ErrBinding
	}
	var d disk
	if len(files["bindings.json"]) > 64<<10 || strictjson.Decode(files["bindings.json"], &d) != nil || !validDisk(d) {
		return nil, ErrBinding
	}
	registry := &Registry{}
	for _, r := range d.Bindings {
		if !isolated(r.Root, directory, protected) {
			return nil, ErrBinding
		}
		root, err := openRoot(r.Root)
		if err != nil {
			return nil, err
		}
		pin, err := r.pin().Adopt(directory, files["bindings.json"], root)
		same := err == nil && pin.Matches(root)
		root.Close()
		if err != nil {
			return nil, ErrBinding
		}
		if !same {
			return nil, ErrRoot
		}
		registry.bindings = append(registry.bindings, Binding{record: r, pin: pin, loaded: true})
	}
	return registry, nil
}
func (r *Registry) Lookup(destination, policy string) (Binding, error) {
	if r != nil {
		for _, entry := range r.bindings {
			if entry.ID() == destination && entry.PolicyID() == policy {
				return entry, nil
			}
		}
	}
	return Binding{}, ErrBinding
}
func (b Binding) Check() error {
	if !b.Valid() {
		return ErrBinding
	}
	root, err := openRoot(b.record.Root)
	if err != nil {
		return ErrBinding
	}
	defer root.Close()
	if !b.pin.Matches(root) {
		return ErrRoot
	}
	return nil
}

// OpenParent hands the trusted destination owner a held capability. The owner
// must still create a fresh exclusive box under current claim/admission and pin
// that box independently. Never pass the whole parent root to a restore worker.
// FreeSpace returns the available bytes on the filesystem holding the
// destination root. The binding path stays private; only the measurement is
// exposed, so the restore flow can refuse a critically full target.
func (b Binding) FreeSpace() (uint64, error) {
	if b.Check() != nil {
		return 0, ErrBinding
	}
	return platformFreeSpace(b.record.Root)
}

func (b Binding) OpenParent() (*os.Root, error) {
	if b.Check() != nil {
		return nil, ErrBinding
	}
	root, err := os.OpenRoot(b.record.Root)
	if err != nil {
		return nil, ErrBinding
	}
	file, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, ErrBinding
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !b.pin.Matches(file) || !privatefs.PrivateOwned(info) || b.Check() != nil {
		root.Close()
		return nil, ErrBinding
	}
	return root, nil
}
