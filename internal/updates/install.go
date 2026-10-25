package updates

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"

	"github.com/theupdateframework/go-tuf/v2/metadata/fetcher"
	"ur-backupos/internal/strictjson"
)

var releasePathPattern = regexp.MustCompile(`^releases/[0-9a-f]{64}$`)
var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type installedProgram struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}
type receipt struct {
	Identity Identity           `json:"identity"`
	Programs []installedProgram `json:"programs"`
}
type Result struct {
	Identity       Identity `json:"identity"`
	Changed        bool     `json:"changed"`
	Current        string   `json:"current"`
	CleanupPending bool     `json:"cleanup_pending"`
}
type healthCheck func(string, string, string) error

type installation struct {
	root *os.Root
	path string
	lock *os.File
}

func (i *installation) close() { i.lock.Close(); i.root.Close() }

// Sync applies the complete verified development program set under an exclusive
// native lock. It does not update services, schemas, repositories or host packages.
func Sync(path string, bootstrap []byte, platform string, source fetcher.Fetcher) (Result, error) {
	return syncWithHealth(path, bootstrap, platform, source, checkHealth)
}

func syncWithHealth(path string, bootstrap []byte, platform string, source fetcher.Fetcher, health healthCheck) (Result, error) {
	i, err := openInstallation(path)
	if err != nil {
		return Result{}, err
	}
	defer i.close()
	prepared, err := Prepare(filepath.Join(i.path, "metadata"), bootstrap, platform, source)
	if err != nil {
		return Result{}, err
	}
	r := receipt{Identity: prepared.Identity}
	for _, component := range Components() {
		r.Programs = append(r.Programs, installedProgram{component, prepared.Programs[component].SHA256})
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return Result{}, err
	}
	hash := sha256.Sum256(raw)
	rel := "releases/" + hex.EncodeToString(hash[:])
	current, err := i.pointer("current")
	if err != nil {
		return Result{}, err
	}
	if _, err = i.root.Lstat(rel); os.IsNotExist(err) {
		entries, err := i.entries("releases", 33)
		if err != nil {
			return Result{}, err
		}
		if len(entries) >= 32 {
			return Result{}, errors.New("development version retention limit reached; keep current/previous and review inactive versions")
		}
		stage, err := os.MkdirTemp(filepath.Join(i.path, "releases"), ".stage-")
		if err != nil {
			return Result{}, err
		}
		stageRel := "releases/" + filepath.Base(stage)
		defer i.root.RemoveAll(stageRel) // only this invocation's new private stage
		for _, component := range Components() {
			if err = i.writeNew(stageRel+"/"+component, prepared.Programs[component].Data, 0755); err != nil {
				return Result{}, err
			}
		}
		if err = i.writeNew(stageRel+"/receipt.json", raw, 0600); err != nil {
			return Result{}, err
		}
		if err = syncDir(stage); err != nil {
			return Result{}, err
		}
		if err = i.root.Rename(stageRel, rel); err != nil {
			return Result{}, err
		}
		if err = syncDir(filepath.Join(i.path, "releases")); err != nil {
			return Result{}, err
		}
	} else if err != nil {
		return Result{}, errors.New("inspect prepared release")
	}
	if err = i.verifyRelease(rel, health); err != nil {
		return Result{}, err
	}
	if current == rel {
		return Result{Identity: prepared.Identity, Current: rel, CleanupPending: i.pruneInactive() != nil}, nil
	}
	if current != "" {
		if err = i.verifyRelease(current, health); err != nil {
			return Result{}, errors.New("current release failed verification; reconcile before replacing")
		}
	}
	if err = i.activate(rel); err != nil {
		return Result{}, err
	}
	return Result{Identity: prepared.Identity, Changed: true, Current: rel, CleanupPending: i.pruneInactive() != nil}, nil
}

func Rollback(path string) error { return rollbackWithHealth(path, checkHealth) }

func rollbackWithHealth(path string, health healthCheck) error {
	i, err := openInstallation(path)
	if err != nil {
		return err
	}
	defer i.close()
	previous, err := i.pointer("previous")
	if err != nil {
		return err
	}
	if previous == "" {
		return errors.New("no retained previous release")
	}
	if err = i.verifyRelease(previous, health); err != nil {
		return err
	}
	// Never rewind/remove metadata or the bootstrap binding during local rollback.
	return i.activate(previous)
}

func openInstallation(path string) (*installation, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil, errors.New("native activation is only qualified for Linux and macOS")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = privateDir(abs); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	lock, err := lockInstallation(root)
	if err != nil {
		root.Close()
		return nil, err
	}
	i := &installation{root, abs, lock}
	marker := []byte("urbackupos-development-installation-v1\n")
	_, err = root.Lstat("installation.marker")
	if os.IsNotExist(err) {
		entries, readErr := i.entries(".", 2)
		if readErr != nil {
			i.close()
			return nil, readErr
		}
		for _, entry := range entries {
			if entry.Name() != "update.lock" {
				i.close()
				return nil, errors.New("refusing a nonempty foreign installation directory")
			}
		}
		if err = i.writeNew("installation.marker", marker, 0600); err != nil {
			i.close()
			return nil, err
		}
	} else {
		data, readErr := ReadLocal(filepath.Join(abs, "installation.marker"), 128, true)
		if err != nil || readErr != nil || string(data) != string(marker) {
			i.close()
			return nil, errors.New("invalid development installation marker")
		}
	}
	for _, name := range []string{"metadata", "releases"} {
		if err = privateDir(filepath.Join(abs, name)); err != nil {
			i.close()
			return nil, err
		}
	}
	if err = i.recoverActivation(); err != nil {
		i.close()
		return nil, err
	}
	return i, nil
}

func (i *installation) entries(name string, limit int) ([]os.DirEntry, error) {
	dir, err := i.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(limit)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return entries, nil
}

// pruneInactive only removes recognized program copies inside this dedicated
// installation. Current, previous and one additional copy are always retained.
// Unknown entries, incomplete stages or corrupt receipts require reconciliation.
func (i *installation) pruneInactive() error {
	current, err := i.pointer("current")
	if err != nil {
		return err
	}
	previous, err := i.pointer("previous")
	if err != nil {
		return err
	}
	entries, err := i.entries("releases", 33)
	if err != nil {
		return err
	}
	if len(entries) > 32 {
		return errors.New("too many retained update entries")
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].Name() < entries[b].Name() })
	keep := map[string]bool{current: true, previous: true}
	additional := false
	for _, entry := range entries {
		rel := "releases/" + entry.Name()
		if !releasePathPattern.MatchString(rel) || !entry.IsDir() {
			return errors.New("unknown retained update entry")
		}
		if err = i.safeToRemove(rel); err != nil {
			return err
		}
		if !keep[rel] && !additional {
			keep[rel] = true
			additional = true
		}
	}
	for _, entry := range entries {
		rel := "releases/" + entry.Name()
		if !keep[rel] {
			if err = i.root.RemoveAll(rel); err != nil {
				return errors.New("cleanup inactive development copy")
			}
		}
	}
	return syncDir(filepath.Join(i.path, "releases"))
}

func (i *installation) safeToRemove(rel string) error {
	entries, err := i.entries(rel, len(Components())+2)
	if err != nil || len(entries) != len(Components())+1 {
		return errors.New("unknown content in retained release")
	}
	allowed := map[string]bool{"receipt.json": true}
	for _, component := range Components() {
		allowed[component] = true
	}
	for _, entry := range entries {
		if !allowed[entry.Name()] || !entry.Type().IsRegular() {
			return errors.New("unknown content in retained release")
		}
	}
	return i.verifyRelease(rel, func(string, string, string) error { return nil })
}

func (i *installation) writeNew(path string, data []byte, mode os.FileMode) error {
	f, err := i.root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return errors.New("create staged program")
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if errors.Join(writeErr, syncErr, closeErr) != nil {
		return errors.New("persist staged program")
	}
	return nil
}

func (i *installation) pointer(name string) (string, error) {
	target, err := i.root.Readlink(name)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || !releasePathPattern.MatchString(target) {
		return "", errors.New("invalid local release pointer")
	}
	return target, nil
}

func (i *installation) replaceLink(name, target string) error {
	if !releasePathPattern.MatchString(target) {
		return errors.New("invalid activation target")
	}
	temp := "." + name + "-next"
	if _, err := i.root.Lstat(temp); err == nil {
		old, err := i.root.Readlink(temp)
		if err != nil || !releasePathPattern.MatchString(old) {
			return errors.New("invalid interrupted activation state")
		}
		if err = i.root.Remove(temp); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := i.root.Symlink(target, temp); err != nil {
		return err
	}
	if err := i.root.Rename(temp, name); err != nil {
		return errors.New("atomic release activation failed")
	}
	if err := syncDir(i.path); err != nil {
		return errors.New("activation outcome uncertain; inspect release pointer")
	}
	return nil
}

func (i *installation) verifyRelease(rel string, health healthCheck) error {
	if !releasePathPattern.MatchString(rel) {
		return errors.New("invalid retained release path")
	}
	info, err := i.root.Lstat(rel)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid retained release directory")
	}
	raw, err := ReadLocal(filepath.Join(i.path, rel, "receipt.json"), 16<<10, false)
	if err != nil {
		return err
	}
	var r receipt
	if strictjson.Decode(raw, &r) != nil || !r.Identity.valid() || len(r.Programs) != len(Components()) {
		return errors.New("invalid retained release receipt")
	}
	hash := sha256.Sum256(raw)
	if rel != "releases/"+hex.EncodeToString(hash[:]) {
		return errors.New("retained receipt does not match release identity")
	}
	for index, component := range Components() {
		program := r.Programs[index]
		if program.Name != component || !digestPattern.MatchString(program.SHA256) {
			return errors.New("invalid retained program identity")
		}
		path := filepath.Join(i.path, rel, component)
		data, err := ReadLocal(path, MaxBinaryBytes, false)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(data)
		if hex.EncodeToString(hash[:]) != program.SHA256 {
			return errors.New("retained program integrity failed")
		}
		if err = health(path, component, r.Identity.Commit); err != nil {
			return errors.New("development program health check failed")
		}
	}
	return nil
}
