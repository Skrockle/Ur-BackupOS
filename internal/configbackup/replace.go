package configbackup

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
)

const (
	// The restore has its own request and answer beside those of the backup.
	RestoreRequestFile = "restore-request.json"
	RestoreStatusFile  = "restore-status.json"
	UploadFile         = "restore.age"
	// KeyDirectory lies in memory; the helper deletes the key as it reads it.
	KeyDirectory = "/run/urbackupos-config"
	KeyFile      = "key"
	MaxUpload    = maxTotal + 64<<20

	ActionCheck   = "check"
	ActionApply   = "apply"
	ActionDiscard = "discard"

	// OfferTime is how long a checked file may be applied.
	OfferTime = 30 * time.Minute
)

// RestoreRequest asks the helper for one step. Content names the checked file
// that the administrator saw.
type RestoreRequest struct {
	Action  string    `json:"action"`
	Actor   string    `json:"actor"`
	At      time.Time `json:"at"`
	Content string    `json:"content,omitempty"`
	// Copy names a stored copy to check instead of an uploaded file.
	Copy string `json:"copy,omitempty"`
}

// RestoreStatus is the answer. Reason: space | key | content | newer | witness
// | pool | nopool | copy | busy | start | interrupted | request.
type RestoreStatus struct {
	Action  string    `json:"action"`
	Actor   string    `json:"actor,omitempty"`
	State   string    `json:"state"`
	Reason  string    `json:"reason,omitempty"`
	Asked   time.Time `json:"asked"`
	At      time.Time `json:"at"`
	Content string    `json:"content,omitempty"`
	Summary *Summary  `json:"summary,omitempty"`
}

// Summary is what the administrator sees before anything is replaced.
type Summary struct {
	Info       Info     `json:"info"`
	Pool       bool     `json:"pool"`
	KeepPool   bool     `json:"keep_pool"` // this device already runs that pool
	Computers  int      `json:"computers"`
	Accounts   []string `json:"accounts"`
	LastBackup int64    `json:"last_backup"`
	Address    string   `json:"address"`
	Moved      bool     `json:"moved"` // this device has another address
}

// Replacement swaps parts of the service directory for those of an extracted
// file. Everything lies on one file system, so each step is one rename; the
// journal makes an interrupted swap go back.
type Replacement struct {
	Root string // /srv/ubos
}

// Journal is the record of one swap.
type Journal struct {
	Stamp   string    `json:"stamp"`
	Phase   string    `json:"phase"` // swapping | done
	Items   []Swapped `json:"items"`
	Actor   string    `json:"actor"`
	Content string    `json:"content"`
	Asked   time.Time `json:"asked"`
}

type Swapped struct {
	Path string `json:"path"`
	Had  bool   `json:"had"` // the device had it before
}

const (
	swapping = "swapping"
	swapped  = "done"
)

var stampName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z$`)

func (r Replacement) work() string        { return filepath.Join(r.Root, "restore") }
func (r Replacement) Incoming() string    { return filepath.Join(r.work(), "incoming") }
func (r Replacement) journalFile() string { return filepath.Join(r.work(), "journal.json") }
func (r Replacement) old(stamp string) string {
	return filepath.Join(r.Root, "replaced", stamp)
}

// Prepare makes the work directory. Others may pass through it, because the
// server user has to reach its own part; the parts are closed themselves.
func (r Replacement) Prepare() error {
	if err := os.Mkdir(r.work(), 0o711); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(r.work())
	if err != nil || !info.IsDir() {
		return errors.New("work directory unusable")
	}
	return os.Chmod(r.work(), 0o711)
}

// Discard removes an extracted file that was not applied.
func (r Replacement) Discard() error { return os.RemoveAll(r.Incoming()) }

// Journal returns the last swap, or nil.
func (r Replacement) Journal() (*Journal, error) {
	data, err := spool.Read(r.journalFile(), 64<<10)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var j Journal
	if err != nil || strictjson.Decode(data, &j) != nil || !stampName.MatchString(j.Stamp) || j.Phase != swapping && j.Phase != swapped {
		return nil, errors.New("journal of the restore is unreadable")
	}
	for _, i := range j.Items {
		if !replaceable(i.Path) {
			return nil, errors.New("journal of the restore is unreadable")
		}
	}
	return &j, nil
}

// Open tells whether a swap has neither finished nor gone back.
func (j *Journal) Open() bool { return j != nil && j.Phase == swapping }

// replaceable are the only places a swap ever touches.
func replaceable(path string) bool {
	return slices.Contains([]string{"server", "system/host.json", "system/firewall.json", "pool", "keys", "rescue", "rustfs", "rustfs-ca.pem"}, path)
}

// Items lists what a file replaces here. The address of the device always
// stays: with the old one it might be unreachable. The firewall belongs to an
// address, so it comes along only without a move. Pool, disk keys and access
// to the storage service stay as they are when this device already runs that
// pool, because they may be newer than the file.
func Items(s Summary) []string {
	items := []string{"server", "system/host.json"}
	if !s.Moved {
		items = append(items, "system/firewall.json")
	}
	if s.Pool && !s.KeepPool {
		items = append(items, "pool", "keys", "rescue", "rustfs", "rustfs-ca.pem")
	} else if !s.Pool {
		// The recovery key on paper belongs to the vault of the file.
		items = append(items, "rescue")
	}
	return items
}

// Swap puts the extracted parts in place and keeps the old ones. A part that
// the file does not have stays as it is on the device. Without error the
// journal stays open until Finish or Undo.
func (r Replacement) Swap(items []string, now time.Time, actor, content string, asked time.Time) error {
	if j, err := r.Journal(); err != nil || j.Open() {
		return errors.New("an earlier restore is still open")
	}
	j := Journal{Stamp: now.UTC().Format("20060102T150405Z"), Phase: swapping, Actor: actor, Content: content, Asked: asked}
	for _, path := range items {
		if !replaceable(path) {
			return errors.New("not replaceable")
		}
		if !exists(filepath.Join(r.Incoming(), path)) {
			continue
		}
		j.Items = append(j.Items, Swapped{Path: path, Had: exists(filepath.Join(r.Root, path))})
	}
	if len(j.Items) == 0 {
		return errors.New("nothing to put back")
	}
	if err := errors.Join(mkdir(filepath.Join(r.Root, "replaced")), os.Mkdir(r.old(j.Stamp), 0o700)); err != nil {
		return err
	}
	if err := r.write(j); err != nil {
		return err
	}
	for _, i := range j.Items {
		if i.Had {
			if err := move(filepath.Join(r.Root, i.Path), filepath.Join(r.old(j.Stamp), i.Path)); err != nil {
				return err
			}
		}
		if err := move(filepath.Join(r.Incoming(), i.Path), filepath.Join(r.Root, i.Path)); err != nil {
			return err
		}
	}
	return nil
}

// Undo brings the earlier state back, from any point of an open swap. It can
// be repeated.
func (r Replacement) Undo() error {
	j, err := r.Journal()
	if err != nil || !j.Open() {
		return err
	}
	for _, i := range slices.Backward(j.Items) {
		here, before := filepath.Join(r.Root, i.Path), filepath.Join(r.old(j.Stamp), i.Path)
		waits := filepath.Join(r.Incoming(), i.Path)
		if i.Had && !exists(before) {
			continue // not replaced yet, or already back
		}
		if exists(here) && !exists(waits) {
			if err := move(here, waits); err != nil {
				return err
			}
		} else if exists(here) && i.Had {
			// Something made a new directory in the gap. Keep it aside.
			if err := move(here, filepath.Join(r.old(j.Stamp), "between", i.Path)); err != nil {
				return err
			}
		}
		if i.Had {
			if err := move(before, here); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(r.journalFile()); err != nil {
		return err
	}
	return syncDir(r.work())
}

// Finish is the point of no return: the new state runs.
func (r Replacement) Finish() error {
	j, err := r.Journal()
	if err != nil || !j.Open() {
		return errors.Join(err, errors.New("no open restore"))
	}
	j.Phase = swapped
	return r.write(*j)
}

func (r Replacement) write(j Journal) error {
	if _, err := json.Marshal(j); err != nil {
		return err
	}
	return spool.Write(r.journalFile(), j, 0o600)
}

var rename = os.Rename // replaced by the tests of an interruption

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func mkdir(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

func move(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	if exists(to) {
		return errors.New("target of a move exists")
	}
	if err := rename(from, to); err != nil {
		return err
	}
	return errors.Join(syncDir(filepath.Dir(from)), syncDir(filepath.Dir(to)))
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
