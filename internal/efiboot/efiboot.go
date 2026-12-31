// Package efiboot reads and changes the UEFI boot entries through efivarfs.
//
// It only knows what the loader update needs: which entry this boot used, one
// entry of its own per folder on the EFI partition, BootNext and BootOrder. It
// never touches an entry it was not asked for by number.
package efiboot

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Directory is where the kernel shows the variables.
const Directory = "/sys/firmware/efi/efivars"

const (
	global = "-8be4df61-93ca-11d2-aa0d-00e098032b8c"
	// Non-volatile, visible before and after the system starts.
	stored  = 7
	active  = 1
	maxSize = 64 << 10
)

// ErrNone means that a variable does not exist.
var ErrNone = errors.New("efiboot: no such variable")

// Vars is the directory with the variables.
type Vars struct {
	Dir string
	// Plain marks an ordinary directory (tests): there a shorter value must cut
	// the old one, which efivarfs does by itself.
	Plain bool
}

// Disk is the partition node of a device path, as the firmware wrote it.
type Disk struct{ node []byte }

// Entry is one boot entry. Path is empty when it names no file, or a form this
// package does not understand.
type Entry struct {
	Number uint16
	Name   string
	Disk   *Disk
	Path   string
}

func (v Vars) file(name string) string { return filepath.Join(v.Dir, name+global) }

func (v Vars) read(name string) ([]byte, error) {
	info, err := os.Lstat(v.file(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNone
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxSize {
		return nil, fmt.Errorf("efiboot: %s is unusable", name)
	}
	data, err := os.ReadFile(v.file(name))
	if err != nil {
		return nil, err
	}
	if len(data) < 4 {
		return nil, ErrNone // efivarfs shows a removed variable as empty for a moment
	}
	return data[4:], nil
}

// write stores the value in one system call, as efivarfs demands, and reads it
// back: firmware may refuse silently.
func (v Vars) write(name string, value []byte) error {
	if have, err := v.read(name); err == nil && bytes.Equal(have, value) {
		return nil // spares the flash memory
	}
	flags := os.O_WRONLY | os.O_CREATE
	if v.Plain {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(v.file(name), flags, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(binary.LittleEndian.AppendUint32(nil, stored), value...))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	have, err := v.read(name)
	if err == nil && !bytes.Equal(have, value) {
		err = fmt.Errorf("efiboot: the firmware did not keep %s", name)
	}
	return err
}

func (v Vars) number(name string) (uint16, error) {
	data, err := v.read(name)
	if err != nil {
		return 0, err
	}
	if len(data) != 2 {
		return 0, fmt.Errorf("efiboot: %s is damaged", name)
	}
	return binary.LittleEndian.Uint16(data), nil
}

// Current is the entry the firmware used for this boot.
func (v Vars) Current() (uint16, error) { return v.number("BootCurrent") }

// Next is the entry asked for once, or ErrNone.
func (v Vars) Next() (uint16, error) { return v.number("BootNext") }

// SetNext makes the firmware use the entry for the following boot only.
func (v Vars) SetNext(n uint16) error {
	return v.write("BootNext", binary.LittleEndian.AppendUint16(nil, n))
}

// ClearNext takes the request back.
func (v Vars) ClearNext() error {
	err := os.Remove(v.file("BootNext"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Order lists the entries of a normal boot.
func (v Vars) Order() ([]uint16, error) {
	data, err := v.read("BootOrder")
	if err != nil {
		return nil, err
	}
	if len(data)%2 != 0 {
		return nil, errors.New("efiboot: BootOrder is damaged")
	}
	out := make([]uint16, 0, len(data)/2)
	for ; len(data) > 0; data = data[2:] {
		out = append(out, binary.LittleEndian.Uint16(data))
	}
	return out, nil
}

func (v Vars) setOrder(order []uint16) error {
	var data []byte
	for _, n := range order {
		data = binary.LittleEndian.AppendUint16(data, n)
	}
	return v.write("BootOrder", data)
}

// First puts the entry in front; all others keep their order.
func (v Vars) First(n uint16) error {
	order, err := v.Order()
	if err != nil {
		return err
	}
	return v.setOrder(append([]uint16{n}, slices.DeleteFunc(order, func(o uint16) bool { return o == n })...))
}

// Drop takes the entry out of the order. It never leaves the order empty.
func (v Vars) Drop(n uint16) error {
	order, err := v.Order()
	if err != nil {
		return err
	}
	rest := slices.DeleteFunc(slices.Clone(order), func(o uint16) bool { return o == n })
	if len(rest) == len(order) {
		return nil
	}
	if len(rest) == 0 {
		return errors.New("efiboot: the only boot entry stays")
	}
	return v.setOrder(rest)
}

// Entry reads one boot entry.
func (v Vars) Entry(n uint16) (Entry, error) {
	data, err := v.read(fmt.Sprintf("Boot%04X", n))
	if err != nil {
		return Entry{}, err
	}
	return parse(n, data)
}

func parse(n uint16, data []byte) (Entry, error) {
	bad := fmt.Errorf("efiboot: entry %04X is damaged", n)
	if len(data) < 8 {
		return Entry{}, bad
	}
	length := int(binary.LittleEndian.Uint16(data[4:]))
	name, rest, ok := text(data[6:])
	if !ok || len(rest) < length {
		return Entry{}, bad
	}
	e := Entry{Number: n, Name: name}
	var path strings.Builder
	for nodes := rest[:length]; ; {
		if len(nodes) < 4 {
			return Entry{}, bad
		}
		size := int(binary.LittleEndian.Uint16(nodes[2:]))
		if size < 4 || size > len(nodes) {
			return Entry{}, bad
		}
		node := nodes[:size]
		nodes = nodes[size:]
		switch {
		case node[0] == 0x7f:
			e.Path = path.String()
			return e, nil
		case node[0] == 4 && node[1] == 1 && size == 42:
			e.Disk = &Disk{node: slices.Clone(node)}
		case node[0] == 4 && node[1] == 4 && e.Disk != nil:
			part, _, ok := text(node[4:])
			if !ok {
				return Entry{}, bad
			}
			path.WriteString(part)
		}
	}
}

// text reads UTF-16 up to its zero.
func text(data []byte) (string, []byte, bool) {
	var units []uint16
	for ; len(data) >= 2; data = data[2:] {
		u := binary.LittleEndian.Uint16(data)
		if u == 0 {
			return string(utf16.Decode(units)), data[2:], true
		}
		units = append(units, u)
	}
	return "", nil, false
}

func encode(s string) []byte {
	var out []byte
	for _, u := range append(utf16.Encode([]rune(s)), 0) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

// PartUUID is the GPT identity of the partition, in the kernel's spelling, or
// "" for other partition tables.
func (d *Disk) PartUUID() string {
	if d == nil || d.node[40] != 2 || d.node[41] != 2 {
		return ""
	}
	g := d.node[24:40]
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x", binary.LittleEndian.Uint32(g), binary.LittleEndian.Uint16(g[4:]), binary.LittleEndian.Uint16(g[6:]), g[8:10], g[10:])
}

func option(name string, d *Disk, path string) []byte {
	file := encode(path)
	nodes := slices.Clone(d.node)
	nodes = append(nodes, 4, 4)
	nodes = binary.LittleEndian.AppendUint16(nodes, uint16(4+len(file)))
	nodes = append(append(nodes, file...), 0x7f, 0xff, 4, 0)
	out := binary.LittleEndian.AppendUint32(nil, active)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(nodes)))
	return append(append(out, encode(name)...), nodes...)
}

var entryName = regexp.MustCompile(`^Boot([0-9A-F]{4})` + global + `$`)

// Ensure returns the entry with this name that starts path on the partition. It
// takes an existing one or a free number, and does not enter it into the order.
func (v Vars) Ensure(name string, d *Disk, path string) (uint16, error) {
	files, err := os.ReadDir(v.Dir)
	if err != nil {
		return 0, err
	}
	want := option(name, d, path)
	used := map[uint16]bool{}
	for _, f := range files {
		m := entryName.FindStringSubmatch(f.Name())
		if m == nil {
			continue
		}
		n, _ := strconv.ParseUint(m[1], 16, 16)
		used[uint16(n)] = true
		if have, err := v.read("Boot" + m[1]); err == nil && bytes.Equal(have, want) {
			return uint16(n), nil
		}
	}
	// An order may name a number whose entry is gone; reusing it would put the
	// new entry into the order at once.
	order, err := v.Order()
	if err != nil {
		return 0, err
	}
	for _, n := range order {
		used[n] = true
	}
	for n := uint16(0); n < 0x1000; n++ {
		if !used[n] {
			return n, v.write(fmt.Sprintf("Boot%04X", n), want)
		}
	}
	return 0, errors.New("efiboot: no free boot entry")
}
