package efiboot

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"testing"

	"ur-backupos/internal/testsupport"
)

const part = "9a10ec1f-8b0f-429f-b189-1696ad96a7c4"

func disk() *Disk {
	node := []byte{4, 1, 42, 0, 1, 0, 0, 0}
	node = binary.LittleEndian.AppendUint64(node, 2048)
	node = binary.LittleEndian.AppendUint64(node, 1048576)
	id, _ := hex.DecodeString("1fec109a0f8b9f42b1891696ad96a7c4")
	return &Disk{node: append(append(node, id...), 2, 2)}
}

func vars(t *testing.T) Vars {
	t.Helper()
	v := Vars{Dir: testsupport.TempDir(t), Plain: true}
	put(t, v, "BootOrder", []byte{3, 0, 0, 0})
	put(t, v, "Boot0003", option("Rocky", disk(), `\EFI\rocky\shimx64.efi`))
	put(t, v, "Boot0000", append([]byte{1, 0, 0, 0, 4, 0, 'P', 0, 0, 0}, 0x7f, 0xff, 4, 0))
	return v
}

func put(t *testing.T, v Vars, name string, value []byte) {
	t.Helper()
	if err := os.WriteFile(v.file(name), append([]byte{7, 0, 0, 0}, value...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEntry(t *testing.T) {
	v := vars(t)
	e, err := v.Entry(3)
	if err != nil || e.Name != "Rocky" || e.Path != `\EFI\rocky\shimx64.efi` || e.Disk.PartUUID() != part {
		t.Fatalf("%+v %v %s", e, err, e.Disk.PartUUID())
	}
	if e, err = v.Entry(0); err != nil || e.Path != "" || e.Disk.PartUUID() != "" {
		t.Fatal(e, err)
	}
	if _, err = v.Entry(9); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
}

// What firmware wrote is no more trusted than any other file.
func TestDamagedEntries(t *testing.T) {
	good := option("Rocky", disk(), `\EFI\rocky\shimx64.efi`)
	for i := range good {
		if _, err := parse(1, good[:i]); err == nil {
			t.Fatal("accepted a cut entry", i)
		}
		broken := slices.Clone(good)
		broken[i] ^= 0xff
		_, _ = parse(1, broken) // must not panic
	}
}

func TestEnsure(t *testing.T) {
	v := vars(t)
	put(t, v, "BootOrder", []byte{3, 0, 1, 0}) // names 1, which has no entry
	n, err := v.Ensure("Ur-BackupOS ubos-a", disk(), `\EFI\ubos-a\shimx64.efi`)
	if err != nil || n != 2 {
		t.Fatal("must take the first number nobody names", n, err)
	}
	if order, _ := v.Order(); slices.Contains(order, 2) {
		t.Fatal("entered the order", order)
	}
	if again, err := v.Ensure("Ur-BackupOS ubos-a", disk(), `\EFI\ubos-a\shimx64.efi`); err != nil || again != n {
		t.Fatal(again, err)
	}
	if e, err := v.Entry(n); err != nil || e.Path != `\EFI\ubos-a\shimx64.efi` || e.Disk.PartUUID() != part {
		t.Fatal(e, err)
	}
}

func TestOrder(t *testing.T) {
	v := vars(t)
	for _, step := range []struct {
		do   func(uint16) error
		n    uint16
		want []uint16
	}{{v.First, 5, []uint16{5, 3, 0}}, {v.First, 3, []uint16{3, 5, 0}}, {v.Drop, 5, []uint16{3, 0}}, {v.Drop, 5, []uint16{3, 0}}, {v.Drop, 0, []uint16{3}}} {
		if err := step.do(step.n); err != nil {
			t.Fatal(err)
		}
		if order, err := v.Order(); err != nil || !slices.Equal(order, step.want) {
			t.Fatal(order, step.want, err)
		}
	}
	if v.Drop(3) == nil {
		t.Fatal("emptied the order")
	}
}

func TestNext(t *testing.T) {
	v := vars(t)
	if _, err := v.Next(); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
	if err := v.SetNext(7); err != nil {
		t.Fatal(err)
	}
	if n, err := v.Next(); err != nil || n != 7 {
		t.Fatal(n, err)
	}
	if err := errors.Join(v.ClearNext(), v.ClearNext()); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Next(); !errors.Is(err, ErrNone) {
		t.Fatal(err)
	}
}
