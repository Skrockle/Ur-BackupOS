// Package restorebinding owns immutable private restore destination profiles.
// A binding is neither a network DTO nor authority to start or commit a job.
package restorebinding

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
)

var ErrBinding = errors.New("private restore destination binding rejected")

type Registration struct{ ID, PolicyID, SourceID, RepositoryID, Root string }
type record struct {
	ID           string `json:"id"`
	PolicyID     string `json:"policy_id"`
	SourceID     string `json:"source_id"`
	RepositoryID string `json:"repository_id"`
	Root         string `json:"root"`
	RootIdentity string `json:"root_identity"`
}
type disk struct {
	Format   int      `json:"format"`
	Bindings []record `json:"bindings"`
}
type Registry struct{ bindings []record }

// Binding deliberately has no exported fields or JSON constructor. Only an
// opened private registry can mint a nonzero checked value.
type Binding struct {
	record record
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
func digest(value string) bool {
	data, err := hex.DecodeString(value)
	return err == nil && len(data) == 32 && hex.EncodeToString(data) == value
}
func validRecord(r record) bool {
	for _, id := range []string{r.ID, r.PolicyID, r.SourceID, r.RepositoryID} {
		if !identifiers.Valid(id) {
			return false
		}
	}
	return filepath.IsAbs(r.Root) && filepath.Clean(r.Root) == r.Root && r.Root != string(filepath.Separator) && len(r.Root) <= 4096 && !strings.ContainsAny(r.Root, "\r\n\x00") && digest(r.RootIdentity)
}
func contains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func identity(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == string(filepath.Separator) {
		return "", ErrBinding
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return "", ErrBinding
	}
	if _, err := privatefs.Destination(filepath.Join(path, "checked-leaf")); err != nil {
		return "", ErrBinding
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return "", ErrBinding
	}
	value, err := privatefs.DirectoryIdentity(info)
	if err != nil {
		return "", ErrBinding
	}
	return value, nil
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
	if d.Format != 1 || len(d.Bindings) < 1 || len(d.Bindings) > 32 {
		return false
	}
	seen := map[string]bool{}
	roots := map[string]string{}
	identities := map[string]string{}
	for i, r := range d.Bindings {
		key := r.ID + ":" + r.PolicyID
		if !validRecord(r) || seen[key] || roots[r.ID] != "" && roots[r.ID] != r.Root || identities[r.RootIdentity] != "" && identities[r.RootIdentity] != r.ID {
			return false
		}
		for _, other := range d.Bindings[:i] {
			if (contains(r.Root, other.Root) || contains(other.Root, r.Root)) && (r.ID != other.ID || r.Root != other.Root || r.RootIdentity != other.RootIdentity) {
				return false
			}
		}
		seen[key] = true
		roots[r.ID] = r.Root
		identities[r.RootIdentity] = r.ID
	}
	return true
}

// Initialize provisions metadata only. It never creates a restore target,
// overwrites a profile, reads backup contents or releases a secret.
func Initialize(destination string, registrations []Registration, protected []string) error {
	if len(registrations) < 1 || len(registrations) > 32 {
		return ErrBinding
	}
	d := disk{Format: 1}
	for _, registration := range registrations {
		value, err := identity(registration.Root)
		if err != nil || !isolated(registration.Root, destination, protected) {
			return ErrBinding
		}
		d.Bindings = append(d.Bindings, record{registration.ID, registration.PolicyID, registration.SourceID, registration.RepositoryID, registration.Root, value})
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
	for _, r := range d.Bindings {
		current, err := identity(r.Root)
		if err != nil || current != r.RootIdentity || !isolated(r.Root, directory, protected) {
			return nil, ErrBinding
		}
	}
	return &Registry{bindings: d.Bindings}, nil
}
func (r *Registry) Lookup(destination, policy string) (Binding, error) {
	if r != nil {
		for _, entry := range r.bindings {
			if entry.ID == destination && entry.PolicyID == policy {
				return Binding{record: entry, loaded: true}, nil
			}
		}
	}
	return Binding{}, ErrBinding
}
func (b Binding) Check() error {
	if !b.Valid() {
		return ErrBinding
	}
	current, err := identity(b.record.Root)
	if err != nil || current != b.record.RootIdentity {
		return ErrBinding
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
	info, err := file.Stat()
	file.Close()
	if err != nil {
		root.Close()
		return nil, ErrBinding
	}
	current, err := privatefs.DirectoryIdentity(info)
	if err != nil || current != b.record.RootIdentity || !privatefs.PrivateOwned(info) || b.Check() != nil {
		root.Close()
		return nil, ErrBinding
	}
	return root, nil
}
