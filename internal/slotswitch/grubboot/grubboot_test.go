package grubboot

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"ur-backupos/internal/slotswitch"
)

// fakeEnv models grub2-editenv on one file, including the one-shot consumption
// that grub.cfg does at boot.
type fakeEnv struct {
	vars    map[string]string
	calls   [][]string
	failSet bool
	dropSet bool // a write that silently does not land
	bad     string
}

func (f *fakeEnv) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if name != "/usr/bin/grub2-editenv" || args[0] != "/boot/efi/EFI/rocky/grubenv" {
		return nil, errors.New("unexpected command")
	}
	switch args[1] {
	case "list":
		if f.bad != "" {
			return []byte(f.bad), nil
		}
		keys := make([]string, 0, len(f.vars))
		for k := range f.vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString("# GRUB Environment Block\n")
		for _, k := range keys {
			fmt.Fprintf(&b, "%s=%s\n", k, f.vars[k])
		}
		return []byte(b.String()), nil
	case "set":
		if f.failSet {
			return nil, errors.New("read-only")
		}
		if !f.dropSet {
			k, v, _ := strings.Cut(args[2], "=")
			f.vars[k] = v
		}
		return nil, nil
	case "unset":
		if f.failSet {
			return nil, errors.New("read-only")
		}
		if !f.dropSet {
			delete(f.vars, args[2])
		}
		return nil, nil
	}
	return nil, errors.New("unexpected editenv verb")
}

func newBoot(f *fakeEnv, cmdline string) *Boot {
	return &Boot{Runner: f, EnvFile: "/boot/efi/EFI/rocky/grubenv", ReadFile: func(p string) ([]byte, error) {
		switch p {
		case "/boot/efi/EFI/rocky/grubenv":
			return []byte("# GRUB Environment Block\n"), nil
		case "/proc/cmdline":
			return []byte(cmdline), nil
		case "/proc/sys/kernel/random/boot_id":
			return []byte("0a1b2c3d-1111-2222-3333-444455556666\n"), nil
		}
		return nil, errors.New("no such file")
	}}
}

func TestSlotsAndOneShotRoundTrip(t *testing.T) {
	f := &fakeEnv{vars: map[string]string{"ubos_default": "A"}}
	b := newBoot(f, "BOOT_IMAGE=/boot/vmlinuz root=UUID=x ro ubos.slot=A quiet")
	ctx := context.Background()
	if s, err := b.Running(ctx); err != nil || s != slotswitch.SlotA {
		t.Fatal(s, err)
	}
	if s, err := b.Default(ctx); err != nil || s != slotswitch.SlotA {
		t.Fatal(s, err)
	}
	if s, err := b.Pending(ctx); err != nil || s != "" {
		t.Fatal(s, err)
	}
	if err := b.TryOnce(ctx, slotswitch.SlotB); err != nil {
		t.Fatal(err)
	}
	if s, _ := b.Pending(ctx); s != slotswitch.SlotB {
		t.Fatal("armed slot not visible", s)
	}
	if err := b.ClearTry(ctx); err != nil {
		t.Fatal(err)
	}
	if s, _ := b.Pending(ctx); s != "" {
		t.Fatal(s)
	}
	if err := b.SetDefault(ctx, slotswitch.SlotB); err != nil {
		t.Fatal(err)
	}
	if s, _ := b.Default(ctx); s != slotswitch.SlotB {
		t.Fatal(s)
	}
	if id, err := b.BootID(ctx); err != nil || id != "0a1b2c3d-1111-2222-3333-444455556666" {
		t.Fatal(id, err)
	}
}

func TestOnlyTheFixedCommandWithValidatedValues(t *testing.T) {
	f := &fakeEnv{vars: map[string]string{"ubos_default": "A"}}
	b := newBoot(f, "ubos.slot=A")
	ctx := context.Background()
	if b.TryOnce(ctx, "C") == nil || b.SetDefault(ctx, "") == nil || b.TryOnce(ctx, "A\nroot=x") == nil {
		t.Fatal("invalid slot accepted")
	}
	if len(f.calls) != 0 {
		t.Fatal("a rejected slot reached the command", f.calls)
	}
	_ = b.TryOnce(ctx, slotswitch.SlotB)
	for _, c := range f.calls {
		if c[0] != "/usr/bin/grub2-editenv" {
			t.Fatal("other command used", c)
		}
	}
}

func TestWritesThatDoNotLandAreErrors(t *testing.T) {
	ctx := context.Background()
	f := &fakeEnv{vars: map[string]string{"ubos_default": "A"}, dropSet: true}
	b := newBoot(f, "ubos.slot=A")
	if b.TryOnce(ctx, slotswitch.SlotB) == nil {
		t.Fatal("unconfirmed one-shot accepted")
	}
	if b.SetDefault(ctx, slotswitch.SlotB) == nil {
		t.Fatal("unconfirmed default accepted")
	}
	f = &fakeEnv{vars: map[string]string{"ubos_default": "A", "ubos_next": "B"}, dropSet: true}
	if newBoot(f, "ubos.slot=A").ClearTry(ctx) == nil {
		t.Fatal("clear that left the one-shot armed accepted")
	}
	f = &fakeEnv{vars: map[string]string{"ubos_default": "A"}, failSet: true}
	if newBoot(f, "ubos.slot=A").TryOnce(ctx, slotswitch.SlotB) == nil {
		t.Fatal("failed write accepted")
	}
}

func TestRejectsUnexpectedEnvironmentAndCommandLine(t *testing.T) {
	ctx := context.Background()
	for _, cmd := range []string{"", "root=x", "ubos.slot=C", "ubos.slot=A ubos.slot=B", "ubos.slot="} {
		if _, err := newBoot(&fakeEnv{vars: map[string]string{}}, cmd).Running(ctx); err == nil {
			t.Fatal("bad command line accepted:", cmd)
		}
	}
	for _, vars := range []map[string]string{{}, {"ubos_default": "X"}, {"ubos_default": "a"}} {
		if _, err := newBoot(&fakeEnv{vars: vars}, "ubos.slot=A").Default(ctx); err == nil {
			t.Fatal("bad default accepted:", vars)
		}
	}
	if _, err := newBoot(&fakeEnv{vars: map[string]string{"ubos_default": "A", "ubos_next": "Z"}}, "ubos.slot=A").Pending(ctx); err == nil {
		t.Fatal("bad pending accepted")
	}
	if _, err := newBoot(&fakeEnv{bad: "no equals sign here\n"}, "ubos.slot=A").Default(ctx); err == nil {
		t.Fatal("malformed environment accepted")
	}
	if _, err := (&Boot{}).Running(ctx); err == nil {
		t.Fatal("empty configuration accepted")
	}
	rel := newBoot(&fakeEnv{vars: map[string]string{}}, "ubos.slot=A")
	rel.EnvFile = "grubenv"
	if _, err := rel.Default(ctx); err == nil {
		t.Fatal("relative env path accepted")
	}
}

func TestMissingEnvFileAndForgedInputs(t *testing.T) {
	ctx := context.Background()
	f := &fakeEnv{vars: map[string]string{"ubos_default": "A"}}
	b := newBoot(f, "ubos.slot=A")
	read := b.ReadFile
	b.ReadFile = func(p string) ([]byte, error) {
		if p == b.EnvFile {
			return nil, errors.New("gone")
		}
		return read(p)
	}
	calls := len(f.calls)
	if b.SetDefault(ctx, slotswitch.SlotB) == nil || b.TryOnce(ctx, slotswitch.SlotB) == nil || b.ClearTry(ctx) == nil {
		t.Fatal("missing grubenv accepted")
	}
	if _, err := b.Default(ctx); err == nil {
		t.Fatal("missing grubenv read")
	}
	if len(f.calls) != calls {
		t.Fatal("editenv ran although the file is missing")
	}
	if _, err := newBoot(&fakeEnv{bad: "ubos_default=A\nubos_default=B\n"}, "ubos.slot=A").Default(ctx); err == nil {
		t.Fatal("duplicate key accepted")
	}
	if _, err := newBoot(&fakeEnv{vars: map[string]string{}}, `foo="x ubos.slot=B y" ubos.slot=A`).Running(ctx); err == nil {
		t.Fatal("quoted slot accepted")
	}
	if _, err := newBoot(&fakeEnv{vars: map[string]string{}}, `ro foo="x ubos.slot=B y"`).Running(ctx); err == nil {
		t.Fatal("lone quoted slot accepted")
	}
	if s, err := newBoot(&fakeEnv{vars: map[string]string{}}, `ro foo="x y" ubos.slot=B`).Running(ctx); err != nil || s != slotswitch.SlotB {
		t.Fatal("slot after a closed quote rejected", s, err)
	}
}
