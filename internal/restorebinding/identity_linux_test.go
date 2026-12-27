package restorebinding

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"ur-backupos/internal/testsupport"
)

// deviceIdentity is what a directory gets when the kernel numbers its disk
// differently: same inode, other device number.
func deviceIdentity(t *testing.T, path string, shift uint64) string {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	sum := sha256.Sum256([]byte(fmt.Sprintf("linux:%d:%d", stat.Dev+shift, stat.Ino)))
	return hex.EncodeToString(sum[:])
}

type identityFixture struct {
	profile, root, state string
}

func (f identityFixture) open() (Binding, error) {
	registry, err := Open(f.profile, []string{f.state})
	if err != nil {
		return Binding{}, err
	}
	return registry.Lookup("volume", "daily")
}

// rewrite changes the stored record like an earlier start would have written it.
func (f identityFixture) rewrite(t *testing.T, change func(*disk)) {
	t.Helper()
	path := filepath.Join(f.profile, "bindings.json")
	data, err := os.ReadFile(path)
	var d disk
	if err != nil || json.Unmarshal(data, &d) != nil {
		t.Fatal("fixture", err)
	}
	change(&d)
	if data, err = json.Marshal(d); err != nil || os.WriteFile(path, data, 0o600) != nil {
		t.Fatal("fixture", err)
	}
}

func newIdentityFixture(t *testing.T) identityFixture {
	t.Helper()
	base := testsupport.TempDir(t)
	f := identityFixture{filepath.Join(base, "profile"), filepath.Join(base, "root"), filepath.Join(base, "state")}
	if os.Mkdir(f.root, 0o700) != nil || Initialize(f.profile, []Registration{{ID: "volume", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: f.root}}, []string{f.state}) != nil {
		t.Fatal("fixture")
	}
	return f
}

// The device number depends on the order of the disks. A start without one
// disk must not lose the restore directory.
func TestRestoreRootSurvivesAnotherDeviceNumber(t *testing.T) {
	f := newIdentityFixture(t)
	other := deviceIdentity(t, f.root, 16)
	f.rewrite(t, func(d *disk) { d.Bindings[0].RootIdentity = other })
	b, err := f.open()
	if err != nil {
		t.Fatal("restore directory lost after the disks were numbered differently: ", err)
	}
	parent, err := b.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	parent.Close()
}

// Records of format 1 hold only the device number.
func TestOldRestoreProfileIsCompletedOnlyWhileItMatches(t *testing.T) {
	old := func(root string) func(*disk) {
		return func(d *disk) {
			d.Format, d.Bindings[0].StableIdentity = 1, ""
			if root != "" {
				d.Bindings[0].RootIdentity = root
			}
		}
	}
	adopted := func(f identityFixture) []string {
		files, _ := filepath.Glob(filepath.Join(f.profile, "directory-identity-*.json"))
		return files
	}

	// The number changed before the update: not guessed, and not repaired.
	f := newIdentityFixture(t)
	f.rewrite(t, old(deviceIdentity(t, f.root, 16)))
	if _, err := f.open(); !errors.Is(err, ErrRoot) || len(adopted(f)) != 0 {
		t.Fatal("old profile with another device number accepted", err)
	}

	// Still the same number: completed, and the fingerprint others hold stays.
	f = newIdentityFixture(t)
	f.rewrite(t, old(""))
	first, err := f.open()
	if err != nil || len(adopted(f)) != 1 {
		t.Fatal("old profile not completed", err, adopted(f))
	}
	second, err := f.open()
	if err != nil || first.Fingerprint() != second.Fingerprint() || first.Fingerprint() != (Binding{record: second.record, loaded: true}).Fingerprint() {
		t.Fatal("completed profile changed", err)
	}
	// From now on another directory is refused even with a fitting old number.
	if err := errors.Join(os.Rename(f.root, f.root+"-old"), os.Mkdir(f.root, 0o700)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.open(); !errors.Is(err, ErrRoot) {
		t.Fatal("replaced directory accepted", err)
	}

	for name, damage := range map[string]func(string) error{
		"damaged":  func(p string) error { return os.WriteFile(p, []byte("{}"), 0o600) },
		"readable": func(p string) error { return os.Chmod(p, 0o644) },
		"link": func(p string) error {
			return errors.Join(os.Rename(p, p+"-real"), os.Symlink(p+"-real", p))
		},
		"other profile": func(p string) error {
			data, err := os.ReadFile(p)
			var pin map[string]any
			if err = errors.Join(err, json.Unmarshal(data, &pin)); err != nil {
				return err
			}
			pin["record_digest"] = hex.EncodeToString(make([]byte, 32))
			if data, err = json.Marshal(pin); err != nil {
				return err
			}
			return os.WriteFile(p, data, 0o600)
		},
	} {
		f := newIdentityFixture(t)
		f.rewrite(t, old(""))
		if _, err := f.open(); err != nil {
			t.Fatal(err)
		}
		if err := damage(adopted(f)[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := f.open(); err == nil {
			t.Error("accepted with a completion that is ", name)
		}
	}
}

func TestAnotherRestoreRootIsRefused(t *testing.T) {
	for name, change := range map[string]func(identityFixture) error{
		"replaced": func(f identityFixture) error {
			return errors.Join(os.Rename(f.root, f.root+"-old"), os.Mkdir(f.root, 0o700))
		},
		"link to the right one": func(f identityFixture) error {
			return errors.Join(os.Rename(f.root, f.root+"-old"), os.Symlink(f.root+"-old", f.root))
		},
		"missing": func(f identityFixture) error { return os.Remove(f.root) },
	} {
		f := newIdentityFixture(t)
		live, err := f.open()
		if err != nil {
			t.Fatal(err)
		}
		if err := change(f); err != nil {
			t.Fatal(err)
		}
		if _, err := f.open(); err == nil || live.Check() == nil {
			t.Error("accepted:", name)
		}
	}
	// Another file system with the same device and inode number.
	f := newIdentityFixture(t)
	f.rewrite(t, func(d *disk) { d.Bindings[0].StableIdentity = hex.EncodeToString(make([]byte, 32)) })
	if _, err := f.open(); !errors.Is(err, ErrRoot) {
		t.Error("other file system accepted", err)
	}
	for name, change := range map[string]func(*disk){
		"format 1 with a stable identity":    func(d *disk) { d.Format = 1 },
		"format 2 without a stable identity": func(d *disk) { d.Bindings[0].StableIdentity = "" },
		"unknown format":                     func(d *disk) { d.Format = 3 },
	} {
		f := newIdentityFixture(t)
		f.rewrite(t, change)
		if _, err := f.open(); err == nil {
			t.Error("accepted:", name)
		}
	}
}
