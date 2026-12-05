// Package grubboot implements slotswitch.Boot on top of the GRUB environment
// block. grub.cfg reads two variables before choosing the entry:
//
//	ubos_default  A|B  the slot a normal boot starts
//	ubos_next     A|B  one-shot request; grub.cfg boots it and clears the
//	                   variable with save_env BEFORE the kernel starts
//
// Because GRUB itself consumes ubos_next, a slot that fails to start falls back
// to ubos_default on the following boot without any help from the new slot. The
// running slot is read from the kernel command line (ubos.slot=A|B, set by the
// menu entry), the boot id from the kernel. Every write goes through one fixed
// command, grub2-editenv, with values restricted to A, B or unset.
package grubboot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"ur-backupos/internal/slotswitch"
)

// Runner executes one fixed command and returns its standard output.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// Boot is the GRUB-environment based slotswitch.Boot.
type Boot struct {
	Runner Runner
	// EnvFile is the absolute path of the grubenv file, e.g.
	// /boot/efi/EFI/rocky/grubenv.
	EnvFile string
	// ReadFile reads small kernel files; os.ReadFile in production.
	ReadFile func(string) ([]byte, error)
}

var _ slotswitch.Boot = (*Boot)(nil)

const editenv = "/usr/bin/grub2-editenv"

func (b *Boot) check() error {
	if b.Runner == nil || b.ReadFile == nil || !filepath.IsAbs(b.EnvFile) || filepath.Clean(b.EnvFile) != b.EnvFile {
		return errors.New("grubboot: incomplete configuration")
	}
	return nil
}

func parseSlot(v string) (slotswitch.Slot, error) {
	switch v {
	case "":
		return "", nil
	case "A":
		return slotswitch.SlotA, nil
	case "B":
		return slotswitch.SlotB, nil
	}
	return "", fmt.Errorf("grubboot: unexpected slot value %q", v)
}

// present insists that the environment file already exists: grub2-editenv
// creates a missing file silently, and a file GRUB never reads would make a
// write look confirmed.
func (b *Boot) present() error {
	if _, err := b.ReadFile(b.EnvFile); err != nil {
		return errors.New("grubboot: boot environment file missing")
	}
	return nil
}

func (b *Boot) env(ctx context.Context) (map[string]string, error) {
	if err := b.check(); err != nil {
		return nil, err
	}
	if err := b.present(); err != nil {
		return nil, err
	}
	out, err := b.Runner.Run(ctx, editenv, b.EnvFile, "list")
	if err != nil {
		return nil, errors.New("grubboot: reading the boot environment failed")
	}
	if len(out) > 64<<10 {
		return nil, errors.New("grubboot: boot environment too large")
	}
	vars := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, errors.New("grubboot: malformed boot environment line")
		}
		if _, dup := vars[k]; dup {
			// A multi-line value would otherwise forge a later key.
			return nil, errors.New("grubboot: duplicate key in boot environment")
		}
		vars[k] = v
	}
	return vars, nil
}

// Running reads ubos.slot= from the kernel command line.
func (b *Boot) Running(context.Context) (slotswitch.Slot, error) {
	if err := b.check(); err != nil {
		return "", err
	}
	data, err := b.ReadFile("/proc/cmdline")
	if err != nil || len(data) > 8192 {
		return "", errors.New("grubboot: kernel command line unavailable")
	}
	var found slotswitch.Slot
	n := 0
	quoted := false
	for _, field := range strings.Fields(string(data)) {
		wasQuoted := quoted
		if strings.Count(field, `"`)%2 == 1 {
			quoted = !quoted
		}
		if wasQuoted {
			continue // inside a quoted value: not a separate parameter
		}
		if v, ok := strings.CutPrefix(field, "ubos.slot="); ok {
			n++
			s, perr := parseSlot(v)
			if perr != nil || s == "" || found != "" {
				return "", errors.New("grubboot: ambiguous or invalid ubos.slot")
			}
			found = s
		}
	}
	// An occurrence hidden inside a quoted value is not a separate field.
	if strings.Count(string(data), "ubos.slot=") != n {
		return "", errors.New("grubboot: ambiguous or invalid ubos.slot")
	}
	if found == "" {
		return "", errors.New("grubboot: kernel command line names no slot")
	}
	return found, nil
}

func (b *Boot) Default(ctx context.Context) (slotswitch.Slot, error) {
	vars, err := b.env(ctx)
	if err != nil {
		return "", err
	}
	s, err := parseSlot(vars["ubos_default"])
	if err != nil || s == "" {
		return "", errors.New("grubboot: no valid default slot in the boot environment")
	}
	return s, nil
}

func (b *Boot) Pending(ctx context.Context) (slotswitch.Slot, error) {
	vars, err := b.env(ctx)
	if err != nil {
		return "", err
	}
	return parseSlot(vars["ubos_next"])
}

// BootID is the kernel's per-boot random id.
func (b *Boot) BootID(context.Context) (string, error) {
	if err := b.check(); err != nil {
		return "", err
	}
	data, err := b.ReadFile("/proc/sys/kernel/random/boot_id")
	id := strings.TrimSpace(string(data))
	if err != nil || len(id) < 8 || len(id) > 64 {
		return "", errors.New("grubboot: boot id unavailable")
	}
	return id, nil
}

func (b *Boot) set(ctx context.Context, name string, slot slotswitch.Slot) error {
	if err := b.check(); err != nil {
		return err
	}
	if slot != slotswitch.SlotA && slot != slotswitch.SlotB {
		return errors.New("grubboot: invalid slot")
	}
	if err := b.present(); err != nil {
		return err
	}
	if _, err := b.Runner.Run(ctx, editenv, b.EnvFile, "set", name+"="+string(slot)); err != nil {
		return errors.New("grubboot: writing the boot environment failed")
	}
	return nil
}

func (b *Boot) TryOnce(ctx context.Context, slot slotswitch.Slot) error {
	if err := b.set(ctx, "ubos_next", slot); err != nil {
		return err
	}
	// Read back: a write that did not land must not look like an armed attempt.
	got, err := b.Pending(ctx)
	if err != nil || got != slot {
		return errors.New("grubboot: one-shot boot not confirmed")
	}
	return nil
}

func (b *Boot) ClearTry(ctx context.Context) error {
	if err := b.check(); err != nil {
		return err
	}
	if err := b.present(); err != nil {
		return err
	}
	if _, err := b.Runner.Run(ctx, editenv, b.EnvFile, "unset", "ubos_next"); err != nil {
		return errors.New("grubboot: clearing the one-shot boot failed")
	}
	got, err := b.Pending(ctx)
	if err != nil || got != "" {
		return errors.New("grubboot: one-shot boot still armed")
	}
	return nil
}

func (b *Boot) SetDefault(ctx context.Context, slot slotswitch.Slot) error {
	if err := b.set(ctx, "ubos_default", slot); err != nil {
		return err
	}
	got, err := b.Default(ctx)
	if err != nil || got != slot {
		return errors.New("grubboot: default slot not confirmed")
	}
	return nil
}
