// Package restoretarget owns exclusive destination boxes, not claim, secret,
// process-start or restore-completion authority.
package restoretarget

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/strictjson"
)

var ErrTarget = errors.New("restore target requires reconciliation")

type Request struct {
	JobID        string `json:"job_id"`
	PolicyID     string `json:"policy_id"`
	ExecutionID  string `json:"execution_id"`
	Attempt      int    `json:"attempt"`
	IntentDigest string `json:"intent_digest"`
}
type reservation struct {
	Format            int     `json:"format"`
	Request           Request `json:"request"`
	DestinationDigest string  `json:"destination_digest"`
	// BootID names the start of the machine the box was reserved in (format 2).
	BootID string `json:"boot_id,omitempty"`
}

func reserve(r Request, b restorebinding.Binding, boot string) reservation {
	if boot == "" {
		return reservation{1, r, b.Fingerprint(), ""}
	}
	return reservation{2, r, b.Fingerprint(), boot}
}

func (r reservation) valid(q Request, b restorebinding.Binding) bool {
	return r.Request == q && r.DestinationDigest == b.Fingerprint() && (r.Format == 1 && r.BootID == "" || r.Format == 2 && validBoot(r.BootID))
}

type ready struct {
	Format            int    `json:"format"`
	ReservationDigest string `json:"reservation_digest"`
	RootIdentity      string `json:"root_identity"`
	// StableIdentity recognizes the box after a restart (format 2).
	StableIdentity string `json:"stable_identity,omitempty"`
}
type Box struct {
	mu            sync.Mutex
	parent, root  *os.Root
	binding       restorebinding.Binding
	name          string
	live          string // device and inode while this handle is open
	ready         ready
	fresh, closed bool
	journal       string
	reserved      reservation
	complete      bool
}

func digest(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func hexID(s string, n int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == n && hex.EncodeToString(b) == s
}
func valid(r Request, b restorebinding.Binding) bool {
	return identifiers.Valid(r.JobID) && identifiers.Valid(r.PolicyID) && r.PolicyID == b.PolicyID() && hexID(r.ExecutionID, 16) && r.Attempt >= 1 && r.Attempt <= 3 && hexID(r.IntentDigest, 32) && b.Valid() && b.Check() == nil
}
func contained(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && (rel == "." || rel != ".." && len(rel) > 0 && !startsParent(rel))
}
func startsParent(rel string) bool {
	return len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator)
}
func checkJournal(journal string, parent *os.Root) error {
	canonical, err := privatefs.Destination(journal)
	if err != nil || canonical != journal || contained(parent.Name(), journal) || contained(journal, parent.Name()) {
		return ErrTarget
	}
	return nil
}
func encodeBundle(path, kind, name string, value any) error {
	data, err := json.Marshal(value)
	if err != nil || len(data) > 4096 {
		return ErrTarget
	}
	if privatefs.CreateBundle(path, kind, map[string][]byte{name: data}) != nil {
		return ErrTarget
	}
	return nil
}
func identity(root *os.Root) (string, error) {
	info, err := root.Stat(".")
	if err != nil {
		return "", ErrTarget
	}
	value, err := privatefs.DirectoryIdentity(info)
	if err != nil {
		return "", ErrTarget
	}
	return value, nil
}
func pinRoot(root *os.Root) (privatefs.DirectoryPin, error) {
	f, err := root.Open(".")
	if err != nil {
		return privatefs.DirectoryPin{}, ErrTarget
	}
	defer f.Close()
	return privatefs.PinDirectory(f)
}
func syncRoot(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return ErrTarget
	}
	err = errors.Join(f.Sync(), f.Close())
	if err != nil {
		return ErrTarget
	}
	return nil
}

// Prepare durably reserves before mkdir-exclusively creating a new empty box.
// On every failure existing bytes are retained. No retry/resume is implied.
func Prepare(journal string, b restorebinding.Binding, r Request) (*Box, error) {
	return prepare(journal, b, r, CurrentBoot(), syncRoot)
}
func prepare(journal string, b restorebinding.Binding, r Request, boot string, flush func(*os.Root) error) (box *Box, err error) {
	if !valid(r, b) {
		return nil, ErrTarget
	}
	parent, err := b.OpenParent()
	if err != nil {
		return nil, ErrTarget
	}
	defer func() {
		if err != nil {
			parent.Close()
		}
	}()
	if checkJournal(journal, parent) != nil {
		return nil, ErrTarget
	}
	reservation := reserve(r, b, boot)
	if encodeBundle(journal, "restore-target-reservation-v1", "reservation.json", reservation) != nil {
		return nil, ErrTarget
	}
	name := "restore-" + r.ExecutionID
	if err = parent.Mkdir(name, 0700); err != nil {
		return nil, ErrTarget
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, ErrTarget
	}
	box = &Box{parent: parent, root: root, binding: b, name: name, fresh: true, journal: journal, reserved: reservation}
	defer func() {
		if err != nil {
			root.Close()
		}
	}()
	pin, err := pinRoot(root)
	if err != nil {
		return nil, ErrTarget
	}
	box.live, box.ready = pin.Root, ready{pin.Format(), digest(reservation), pin.Root, pin.Stable}
	if box.check(true) != nil || flush(root) != nil || flush(parent) != nil {
		return nil, ErrTarget
	}
	if encodeBundle(filepath.Join(journal, "ready"), "restore-target-ready-v1", "ready.json", box.ready) != nil {
		return nil, ErrTarget
	}
	box.complete = true
	if box.check(true) != nil {
		return nil, ErrTarget
	}
	return box, nil
}

// Open validates a complete historical box. It never grants freshness, creates
// a target or continues an incomplete reservation, even when the box is empty.
func Open(journal string, b restorebinding.Binding, r Request) (box *Box, err error) {
	if !valid(r, b) {
		return nil, ErrTarget
	}
	parent, err := b.OpenParent()
	if err != nil {
		return nil, ErrTarget
	}
	defer func() {
		if err != nil {
			parent.Close()
		}
	}()
	if checkJournal(journal, parent) != nil {
		return nil, ErrTarget
	}
	files, err := privatefs.ReadBoundedBundle(journal, "restore-target-reservation-v1", []string{"reservation.json"}, 4096)
	if err != nil {
		return nil, ErrTarget
	}
	var record reservation
	if strictjson.Decode(files["reservation.json"], &record) != nil || !record.valid(r, b) {
		return nil, ErrTarget
	}
	files, err = privatefs.ReadBoundedBundle(filepath.Join(journal, "ready"), "restore-target-ready-v1", []string{"ready.json"}, 4096)
	if err != nil {
		return nil, ErrTarget
	}
	var ready ready
	pin := func() privatefs.DirectoryPin {
		return privatefs.DirectoryPin{Root: ready.RootIdentity, Stable: ready.StableIdentity}
	}
	if strictjson.Decode(files["ready.json"], &ready) != nil || ready.ReservationDigest != digest(record) || !pin().Valid(ready.Format) {
		return nil, ErrTarget
	}
	name := "restore-" + r.ExecutionID
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrTarget
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, ErrTarget
	}
	defer func() {
		if err != nil {
			root.Close()
		}
	}()
	opened, err := root.Open(".")
	if err != nil {
		return nil, ErrTarget
	}
	defer opened.Close()
	known, err := pin().Adopt(filepath.Join(journal, "ready"), files["ready.json"], opened)
	if err != nil || !known.Matches(opened) {
		return nil, ErrTarget
	}
	live, err := identity(root)
	if err != nil {
		return nil, ErrTarget
	}
	box = &Box{parent: parent, root: root, binding: b, name: name, live: live, ready: ready, journal: journal, reserved: record, complete: true}
	if box.check(false) != nil {
		return nil, ErrTarget
	}
	return box, nil
}
func (b *Box) check(empty bool) error {
	if b == nil || b.closed || b.root == nil || b.binding.Check() != nil {
		return ErrTarget
	}
	if b.complete && !b.journalValid() {
		return ErrTarget
	}
	actual, err := identity(b.root)
	if err != nil || actual != b.live {
		return ErrTarget
	}
	info, err := b.parent.Lstat(b.name)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return ErrTarget
	}
	named, err := privatefs.DirectoryIdentity(info)
	if err != nil || named != b.live {
		return ErrTarget
	}
	if empty {
		info, err := b.root.Stat(".")
		if err != nil || !privatefs.PrivateOwned(info) {
			return ErrTarget
		}
		f, err := b.root.Open(".")
		if err != nil {
			return ErrTarget
		}
		entries, readErr := f.ReadDir(1)
		f.Close()
		if len(entries) != 0 || readErr != nil && !errors.Is(readErr, io.EOF) {
			return ErrTarget
		}
	}
	return nil
}
func (b *Box) CheckFresh() error {
	if b == nil {
		return ErrTarget
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.fresh {
		return ErrTarget
	}
	return b.check(true)
}

// TakeFresh provides the actual launch descriptor at most once in this live
// handle. The caller still owns claim/point/guard/process-start qualification.
func (b *Box) TakeFresh() (*os.File, error) {
	if b == nil {
		return nil, ErrTarget
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.fresh || b.check(true) != nil {
		return nil, ErrTarget
	}
	f, err := b.root.Open(".")
	if err != nil {
		return nil, ErrTarget
	}
	b.fresh = false
	return f, nil
}

// Identity is the name the box got when it was created. Records of the same
// execution hold it. It is no live observation; every other method checks that.
func (b *Box) Identity() string {
	if b == nil {
		return ""
	}
	return b.ready.RootIdentity
}

// RestartedSince reports that the machine has started again after the box was
// reserved, so that no process which ever got the box is alive. boot is the
// current start. A box without a recorded start is never reported.
func (b *Box) RestartedSince(boot string) bool {
	return b != nil && b.reserved.Format == 2 && validBoot(boot) && b.reserved.BootID != boot
}

// RecordsStart reports that the reservation names the start of the machine it
// was made in. Older reservations do not.
func (b *Box) RecordsStart() bool { return b != nil && b.reserved.Format == 2 }

// Root is for trusted inspection; never hand the parent root to a worker.
func (b *Box) Root() (*os.Root, error) {
	if b == nil {
		return nil, ErrTarget
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.check(false) != nil {
		return nil, ErrTarget
	}
	return b.root, nil
}
func (b *Box) Close() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	b.fresh = false
	var err error
	if b.root != nil {
		err = errors.Join(err, b.root.Close())
	}
	if b.parent != nil {
		err = errors.Join(err, b.parent.Close())
	}
	return err
}

func (b *Box) journalValid() bool {
	files, err := privatefs.ReadBoundedBundle(b.journal, "restore-target-reservation-v1", []string{"reservation.json"}, 4096)
	if err != nil {
		return false
	}
	var r reservation
	if strictjson.Decode(files["reservation.json"], &r) != nil || r != b.reserved {
		return false
	}
	files, err = privatefs.ReadBoundedBundle(filepath.Join(b.journal, "ready"), "restore-target-ready-v1", []string{"ready.json"}, 4096)
	if err != nil {
		return false
	}
	var got ready
	return strictjson.Decode(files["ready.json"], &got) == nil && got == b.ready && got.ReservationDigest == digest(b.reserved)
}
