//go:build linux

package main

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"ur-backupos/internal/efiboot"
	"ur-backupos/internal/slotswitch"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/testsupport"
)

const espPart = "9a10ec1f-8b0f-429f-b189-1696ad96a7c4"

// board is a lab with firmware: variables, an EFI partition and a start that
// follows BootNext and BootOrder like UEFI does.
type board struct {
	*lab
	vars    efiboot.Vars
	esp     string
	source  string
	current uint16
	version int64
}

func (b *board) variable(name string, value []byte) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.vars.Dir, name+"-8be4df61-93ca-11d2-aa0d-00e098032b8c"), append([]byte{7, 0, 0, 0}, value...), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func newBoard(t *testing.T) *board {
	t.Helper()
	b := &board{lab: newLab(t), source: testsupport.TempDir(t), esp: testsupport.TempDir(t), current: 3, version: 1}
	b.vars = efiboot.Vars{Dir: testsupport.TempDir(t), Plain: true}
	// "Rocky" on the EFI partition, and an entry of somebody else.
	id, err := hex.DecodeString("1fec109a0f8b9f42b1891696ad96a7c4")
	if err != nil {
		t.Fatal(err)
	}
	wide := func(s string) (out []byte) {
		for _, c := range append([]byte(s), 0) {
			out = append(out, c, 0)
		}
		return out
	}
	path := wide(loaderPath("rocky"))
	nodes := append([]byte{4, 1, 42, 0, 1, 0, 0, 0, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0, 16, 0, 0, 0, 0, 0}, id...)
	nodes = append(append(nodes, 2, 2, 4, 4, byte(4+len(path)), 0), path...)
	nodes = append(nodes, 0x7f, 0xff, 4, 0)
	entry := append(append([]byte{1, 0, 0, 0, byte(len(nodes)), 0}, wide("Rocky")...), nodes...)
	b.variable("Boot0003", entry)
	b.variable("Boot0007", []byte{1, 0, 0, 0, 4, 0, 'P', 0, 0, 0, 0x7f, 0xff, 4, 0})
	b.variable("BootOrder", []byte{3, 0, 7, 0})
	b.files(filepath.Join(b.esp, "EFI", "rocky"), "old")
	b.files(b.source, "new")
	return b
}

func (b *board) files(dir, what string) {
	b.t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.t.Fatal(err)
	}
	for _, name := range loaderFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(what+" "+name), 0o600); err != nil {
			b.t.Fatal(err)
		}
	}
}

func (b *board) grub(folder string) string {
	data, _ := os.ReadFile(filepath.Join(b.esp, "EFI", folder, grubFile))
	return string(data)
}

// power starts the board; works tells whether the loader in a folder does.
func (b *board) power(works func(folder string) bool) {
	b.t.Helper()
	b.restart()
	order, err := b.vars.Order()
	if err != nil {
		b.t.Fatal(err)
	}
	if next, err := b.vars.Next(); err == nil {
		order = append([]uint16{next}, order...)
		if err = b.vars.ClearNext(); err != nil {
			b.t.Fatal(err)
		}
	}
	for _, n := range order {
		if e, err := b.vars.Entry(n); err == nil && folderOf(e.Path) != "" && works(folderOf(e.Path)) {
			b.current = n
			return
		}
	}
	b.t.Fatal("the appliance does not start any more")
}

func all(string) bool { return true }

func (b *board) process() *helper {
	b.t.Helper()
	b.variable("BootCurrent", binary.LittleEndian.AppendUint16(nil, b.current))
	h := b.helper()
	h.system.Version = b.version
	h.boots = loaderPaths{source: b.source, esp: b.esp, vars: b.vars, partUUID: func() (string, error) { return espPart, nil }}
	return h
}

// early is what happens on every boot before the server starts.
func (b *board) early() {
	b.t.Helper()
	if err := b.process().noteLoader(); err != nil {
		b.t.Fatal(err)
	}
}

func (b *board) look() (sysupdate.Loader, error) {
	b.t.Helper()
	h := b.process()
	_ = os.Remove(filepath.Join(b.dir, "spool/loader.json"))
	err := h.renewLoader(b.t.Context())
	var st sysupdate.Loader
	if data, readErr := os.ReadFile(filepath.Join(b.dir, "spool/loader.json")); readErr == nil {
		if json.Unmarshal(data, &st) != nil {
			b.t.Fatal(string(data))
		}
	}
	return st, err
}

func (b *board) want(state, reason string) {
	b.t.Helper()
	st, err := b.look()
	if st.State != state || st.Reason != reason || (err != nil) != (reason != "") {
		b.t.Fatalf("got %+v %v, want %s %s", st, err, state, reason)
	}
}

func (b *board) order() []uint16 {
	b.t.Helper()
	order, err := b.vars.Order()
	if err != nil {
		b.t.Fatal(err)
	}
	return order
}

func TestLoaderRenewed(t *testing.T) {
	b := newBoard(t)
	b.want(sysupdate.LoaderWaiting, "")
	b.want(sysupdate.LoaderWaiting, "") // a second look in the same boot
	if !slices.Equal(b.order(), []uint16{3, 7}) || b.grub("rocky") != "old "+grubFile {
		t.Fatal("changed the working way", b.order(), b.grub("rocky"))
	}
	b.power(all)
	b.want(sysupdate.LoaderCurrent, "")
	if !slices.Equal(b.order(), []uint16{0, 3, 7}) {
		t.Fatal(b.order())
	}
	b.power(all)
	b.want(sysupdate.LoaderCurrent, "")

	// The next one goes into the other folder; the one in use stays.
	b.files(b.source, "newer")
	b.version = 2
	b.want(sysupdate.LoaderWaiting, "")
	if b.grub("ubos-a") != "new "+grubFile || b.grub("ubos-b") != "newer "+grubFile {
		t.Fatal(b.grub("ubos-a"), b.grub("ubos-b"))
	}
	b.power(all)
	b.want(sysupdate.LoaderCurrent, "")
	if !slices.Equal(b.order(), []uint16{1, 0, 3, 7}) {
		t.Fatal(b.order())
	}
	// And back into the first, which leaves the order while it changes.
	b.files(b.source, "newest")
	b.version = 3
	b.want(sysupdate.LoaderWaiting, "")
	if !slices.Equal(b.order(), []uint16{1, 3, 7}) || b.grub("rocky") != "old "+grubFile {
		t.Fatal(b.order(), b.grub("rocky"))
	}
}

func TestLoaderThatDoesNotStart(t *testing.T) {
	b := newBoard(t)
	b.want(sysupdate.LoaderWaiting, "")
	b.power(func(folder string) bool { return folder == "rocky" })
	b.want(sysupdate.LoaderOld, sysupdate.LoaderRefused)
	if !slices.Equal(b.order(), []uint16{3, 7}) {
		t.Fatal(b.order())
	}
	b.power(all)
	b.want(sysupdate.LoaderOld, sysupdate.LoaderRefused) // the same files are not tried again
	if _, err := b.vars.Next(); !errors.Is(err, efiboot.ErrNone) {
		t.Fatal("asked for it again")
	}
	b.files(b.source, "repaired")
	b.want(sysupdate.LoaderWaiting, "")
	b.power(all)
	b.want(sysupdate.LoaderCurrent, "")
}

// Every state a power cut can leave, each followed by a start of the board.
func TestLoaderPowerCut(t *testing.T) {
	for name, cut := range map[string]func(*board, attempt){
		"entry only":       func(b *board, _ attempt) { os.Remove(filepath.Join(b.dir, "own/loader.json")) },
		"before the files": func(b *board, _ attempt) { os.RemoveAll(filepath.Join(b.esp, "EFI/ubos-a")) },
		"half a file": func(b *board, _ attempt) {
			os.Remove(filepath.Join(b.esp, "EFI/ubos-a", grubFile))
			os.WriteFile(filepath.Join(b.esp, "EFI/ubos-a/.new-1"), []byte("ne"), 0o600)
		},
		"before BootNext": func(*board, attempt) {},
	} {
		b := newBoard(t)
		b.want(sysupdate.LoaderWaiting, "")
		h := b.helper()
		a, err := h.attempt()
		if err != nil {
			t.Fatal(err)
		}
		a.State = writing
		if err = errors.Join(h.recordAttempt(a), b.vars.ClearNext()); err != nil {
			t.Fatal(err)
		}
		cut(b, a)
		b.power(all)
		if b.current != 3 {
			t.Fatal(name, "started an unfinished loader")
		}
		b.want(sysupdate.LoaderWaiting, "")
		if left, _ := filepath.Glob(filepath.Join(b.esp, "EFI/ubos-a/.new-*")); len(left) != 0 {
			t.Fatal(name, left)
		}
		b.power(all)
		b.want(sysupdate.LoaderCurrent, "")
	}

	// BootNext was set, its record not: the start decides.
	for _, works := range []bool{true, false} {
		b := newBoard(t)
		b.want(sysupdate.LoaderWaiting, "")
		h := b.helper()
		a, _ := h.attempt()
		a.State = writing
		if err := h.recordAttempt(a); err != nil {
			t.Fatal(err)
		}
		b.power(func(folder string) bool { return works || folder == "rocky" })
		if works {
			b.want(sysupdate.LoaderCurrent, "")
			continue
		}
		b.want(sysupdate.LoaderWaiting, "") // once more, then it counts
		b.power(func(folder string) bool { return folder == "rocky" })
		b.want(sysupdate.LoaderOld, sysupdate.LoaderRefused)
	}

	// The file system lost the file after all: that is no verdict on the loader.
	{
		b := newBoard(t)
		b.want(sysupdate.LoaderWaiting, "")
		if err := os.Truncate(filepath.Join(b.esp, "EFI/ubos-a", grubFile), 0); err != nil {
			t.Fatal(err)
		}
		b.power(func(folder string) bool { return folder == "rocky" })
		b.want(sysupdate.LoaderWaiting, "")
		b.power(all)
		b.want(sysupdate.LoaderCurrent, "")
	}

	// The new loader runs, but the order was not written yet.
	b := newBoard(t)
	b.want(sysupdate.LoaderWaiting, "")
	b.power(all)
	b.early()
	b.power(all) // cut before the helper ran: back on the old way
	if b.current != 3 {
		t.Fatal(b.current)
	}
	b.want(sysupdate.LoaderCurrent, "")
	b.power(all)
	if b.want(sysupdate.LoaderCurrent, ""); b.current == 3 {
		t.Fatal("forgot the new loader")
	}
}

func TestLoaderLeftAlone(t *testing.T) {
	untouched := func(b *board, state, reason string) {
		t.Helper()
		b.want(state, reason)
		if _, err := os.Stat(filepath.Join(b.esp, "EFI/ubos-a")); err == nil {
			t.Fatal("wrote a loader")
		}
		if order, err := b.vars.Order(); err == nil && !slices.Equal(order, []uint16{3, 7}) {
			t.Fatal(order)
		}
	}
	b := newBoard(t) // the stick in another computer, started through EFI/BOOT
	b.current = 7
	untouched(b, sysupdate.LoaderOld, sysupdate.LoaderOtherStart)
	b.files(b.source, "old") // nothing to renew, so nothing to complain about
	untouched(b, sysupdate.LoaderCurrent, "")

	b = newBoard(t) // no UEFI
	b.vars.Dir = filepath.Join(b.vars.Dir, "missing")
	h := b.helper()
	h.boots = loaderPaths{source: b.source, esp: b.esp, vars: b.vars, partUUID: func() (string, error) { return espPart, nil }}
	var why *loaderError
	if err := h.renewLoader(t.Context()); !errors.As(err, &why) || why.reason != sysupdate.LoaderNoVariables {
		t.Fatal(err)
	}

	b = newBoard(t) // variables can be read but not written
	b.variable("BootCurrent", []byte{3, 0})
	if err := os.Chmod(b.vars.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	h = b.helper()
	h.boots = loaderPaths{source: b.source, esp: b.esp, vars: b.vars, partUUID: func() (string, error) { return espPart, nil }}
	err := h.renewLoader(t.Context())
	_ = os.Chmod(b.vars.Dir, 0o700)
	if os.Geteuid() != 0 && (!errors.As(err, &why) || why.reason != sysupdate.LoaderNoVariables) {
		t.Fatal(err)
	}

	b = newBoard(t) // a version on trial, and one that is not the default
	b.standard = slotswitch.SlotB
	untouched(b, "", "")
	b = newBoard(t) // this version brings no loader
	if err := os.Remove(filepath.Join(b.source, shimFile)); err != nil {
		t.Fatal(err)
	}
	untouched(b, "", "")

	b = newBoard(t) // another disk
	b.variable("BootCurrent", []byte{3, 0})
	h = b.helper()
	h.boots = loaderPaths{source: b.source, esp: b.esp, vars: b.vars, partUUID: func() (string, error) { return "other", nil }}
	if err = h.renewLoader(t.Context()); !errors.As(err, &why) || why.reason != sysupdate.LoaderOtherStart {
		t.Fatal(err)
	}
}

// A disk that moved starts through the entry the fallback of shim made. The
// first machine still uses the same files, so they are not written again.
func TestLoaderOnAnotherMachine(t *testing.T) {
	b := newBoard(t)
	b.want(sysupdate.LoaderWaiting, "")
	b.power(all)
	b.want(sysupdate.LoaderCurrent, "")
	path := filepath.Join(b.esp, "EFI/ubos-a", grubFile)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(os.Remove(filepath.Join(b.vars.Dir, "Boot0000-8be4df61-93ca-11d2-aa0d-00e098032b8c")), b.vars.Drop(0)); err != nil {
		t.Fatal(err)
	}
	b.current = 3
	b.want(sysupdate.LoaderWaiting, "")
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatal("wrote the files again", err)
	}
	b.power(all)
	if b.want(sysupdate.LoaderCurrent, ""); b.current == 3 {
		t.Fatal("not renewed on the second machine")
	}
}

func TestLoaderNeverGoesBack(t *testing.T) {
	b := newBoard(t)
	b.version = 5
	b.want(sysupdate.LoaderWaiting, "")
	b.power(all)
	b.want(sysupdate.LoaderCurrent, "")
	b.files(b.source, "older")
	b.version = 4
	b.want(sysupdate.LoaderCurrent, "")
	if b.grub("ubos-b") != "" {
		t.Fatal("put an older loader back")
	}
}
