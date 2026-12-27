package sourceprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
)

type diskProfile struct {
	Profile      Profile `json:"profile"`
	RootIdentity string  `json:"root_identity"`
	// StableIdentity recognizes the root after a restart. Its presence is
	// format 2; without it RootIdentity alone decides.
	StableIdentity string `json:"stable_identity,omitempty"`
}

func (d diskProfile) pin() privatefs.DirectoryPin {
	return privatefs.DirectoryPin{Root: d.RootIdentity, Stable: d.StableIdentity}
}

// Description is immutable private metadata, never a live source capability.
type Description struct {
	stored    diskProfile
	record    []byte
	digest    [32]byte
	directory string
	binding   agentwire.Binding
	protected []string
}

func Describe(directory string, binding agentwire.Binding, protected []string) (*Description, error) {
	files, e := privatefs.ReadBoundedBundle(directory, "agent-source-profile-v1", []string{"profile.json"}, 64<<10)
	if e != nil {
		return nil, ErrProfile
	}
	var stored diskProfile
	if strictjson.Decode(files["profile.json"], &stored) != nil || stored.Profile.Validate(binding) != nil || !isolated(stored.Profile, directory, protected) {
		return nil, ErrProfile
	}
	if !stored.pin().Valid(stored.pin().Format()) {
		return nil, ErrProfile
	}
	binding.PolicyIDs = append([]string(nil), binding.PolicyIDs...)
	return &Description{stored, files["profile.json"], sha256.Sum256(files["profile.json"]), directory, binding, append([]string(nil), protected...)}, nil
}
func (d *Description) Profile() Profile {
	if d == nil {
		return Profile{}
	}
	p := d.stored.Profile
	p.Paths = append([]string(nil), p.Paths...)
	p.ExcludePaths = append([]string(nil), p.ExcludePaths...)
	return p
}

// Fingerprint binds the exact private description bytes read by this owner.
// It grants no live source authority.
func (d *Description) Fingerprint() string {
	if d == nil {
		return ""
	}
	return hex.EncodeToString(d.digest[:])
}
func (d *Description) Open() (*Handle, error) {
	if d == nil || d.directory == "" {
		return nil, ErrProfile
	}
	current, e := Describe(d.directory, d.binding, d.protected)
	if e != nil || current.digest != d.digest {
		return nil, ErrProfile
	}
	handle, e := openProfile(current.stored.Profile)
	if e != nil {
		return nil, e
	}
	root, e := handle.root.Open(".")
	if e != nil {
		handle.Close()
		return nil, ErrProfile
	}
	defer root.Close()
	// Opening the profile compared the held root with the path already.
	pin, e := current.stored.pin().Adopt(d.directory, current.record, root)
	if e != nil || !pin.Matches(root) {
		handle.Close()
		return nil, ErrProfile
	}
	return handle, nil
}

type Handle struct {
	mu       sync.Mutex
	profile  Profile
	root     *os.Root
	identity os.FileInfo
	closed   bool
}

func contains(parent, child string) bool {
	rel, e := filepath.Rel(parent, child)
	return e == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func isolated(p Profile, bundle string, protected []string) bool {
	if len(protected) < 1 || len(protected) > 32 {
		return false
	}
	for _, path := range append(append([]string(nil), protected...), bundle) {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return false
		}
		canonical, e := filepath.EvalSymlinks(path)
		if os.IsNotExist(e) {
			canonical, e = privatefs.Destination(path)
		}
		if e != nil || contains(p.Root, canonical) || contains(canonical, p.Root) {
			return false
		}
	}
	return true
}

// Initialize writes a new immutable private profile bundle. It never overwrites
// an existing profile and performs no source contents read or native operation.
func Initialize(destination string, p Profile, binding agentwire.Binding, protected []string) error {
	if p.Validate(binding) != nil || !isolated(p, destination, protected) {
		return ErrProfile
	}
	handle, e := openProfile(p)
	if e != nil {
		return e
	}
	defer handle.Close()
	root, e := handle.root.Open(".")
	if e != nil {
		return ErrProfile
	}
	pin, e := privatefs.PinDirectory(root)
	root.Close()
	if e != nil {
		return ErrProfile
	}
	data, e := json.Marshal(diskProfile{Profile: p, RootIdentity: pin.Root, StableIdentity: pin.Stable})
	if e != nil || len(data) > 64<<10 {
		return ErrProfile
	}
	if privatefs.CreateBundle(destination, "agent-source-profile-v1", map[string][]byte{"profile.json": data}) != nil {
		return ErrProfile
	}
	return nil
}
func Open(directory string, binding agentwire.Binding, protected []string) (*Handle, error) {
	description, e := Describe(directory, binding, protected)
	if e != nil {
		return nil, e
	}
	return description.Open()
}
func openProfile(p Profile) (*Handle, error) {
	canonical, e := filepath.EvalSymlinks(p.Root)
	if e != nil || canonical != p.Root {
		return nil, ErrProfile
	}
	if _, e = privatefs.Destination(filepath.Join(p.Root, "checked-leaf")); e != nil {
		return nil, ErrProfile
	}
	identity, e := os.Lstat(p.Root)
	if e != nil || !identity.IsDir() {
		return nil, ErrProfile
	}
	root, e := os.OpenRoot(p.Root)
	if e != nil {
		return nil, ErrProfile
	}
	handle := &Handle{profile: p, root: root, identity: identity}
	handle.profile.Paths = append([]string(nil), p.Paths...)
	handle.profile.ExcludePaths = append([]string(nil), p.ExcludePaths...)
	if handle.Check() != nil {
		root.Close()
		return nil, ErrProfile
	}
	return handle, nil
}

// Check verifies the held directory and current pathname still identify the
// same source. Native launch must additionally use a qualified FD-bound path;
// this check alone does not eliminate a later pathname race.
func (h *Handle) Check() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.checkLocked()
}

// DuplicateRootForExec hands a trusted native owner a separately owned read-only
// descriptor after current profile checks. It grants no dispatch/secret/helper
// permission. The owner must close it after confirmed process quiescence and
// apply a qualified process boundary, never reopen the source by pathname.
func (h *Handle) DuplicateRootForExec() (*os.File, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.checkLocked() != nil {
		return nil, ErrProfile
	}
	file, e := h.root.Open(".")
	if e != nil {
		return nil, ErrProfile
	}
	actual, e := file.Stat()
	if e != nil || !os.SameFile(actual, h.identity) {
		file.Close()
		return nil, ErrProfile
	}
	return file, nil
}

func (h *Handle) checkLocked() error {
	if h.closed {
		return ErrProfile
	}
	canonical, e := filepath.EvalSymlinks(h.profile.Root)
	if e != nil || canonical != h.profile.Root {
		return ErrProfile
	}
	current, e := os.Lstat(h.profile.Root)
	if e != nil || !os.SameFile(current, h.identity) {
		return ErrProfile
	}
	file, e := h.root.Open(".")
	if e != nil {
		return ErrProfile
	}
	actual, e := file.Stat()
	file.Close()
	if e != nil || !os.SameFile(actual, h.identity) {
		return ErrProfile
	}
	for _, name := range h.profile.Paths {
		if _, e = h.root.Lstat(filepath.FromSlash(name)); e != nil {
			return ErrProfile
		}
	}
	return nil
}
func (h *Handle) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	h.closed = true
	return h.root.Close()
}

// Profile returns a checked immutable copy, not filesystem or launch authority.
func (h *Handle) Profile() (Profile, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.checkLocked() != nil {
		return Profile{}, ErrProfile
	}
	p := h.profile
	p.Paths = append([]string(nil), p.Paths...)
	p.ExcludePaths = append([]string(nil), p.ExcludePaths...)
	return p, nil
}
