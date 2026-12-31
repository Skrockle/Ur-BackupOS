//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ur-backupos/internal/efiboot"
	"ur-backupos/internal/slotswitch"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"

	"golang.org/x/sys/unix"
)

// Both slots share the boot loader on the EFI partition, so a new one is tried
// on its own: written into a folder that is not in use, asked for once through
// BootNext, and only put first after the appliance came up with it. EFI/rocky
// and EFI/BOOT stay as the image made them.

const (
	shimFile  = "shimx64.efi"
	grubFile  = "grubx64.efi"
	entryName = "Ur-BackupOS"
	maxLoader = 16 << 20
	// Free space that must remain on the EFI partition.
	espReserve = 4 << 20
)

var (
	loaderFiles = []string{shimFile, grubFile}
	ownFolders  = []string{"ubos-a", "ubos-b"}
)

type loaderPaths struct {
	source string // files of the running slot
	esp    string // mounted EFI partition
	vars   efiboot.Vars
	// partUUID identifies the mounted EFI partition.
	partUUID func() (string, error)
}

// attempt is the root-owned record of the last try. Entry is only meaningful
// together with Folder.
type attempt struct {
	Version int64  `json:"version"`
	Digest  string `json:"digest"`
	Folder  string `json:"folder"`
	Entry   uint16 `json:"entry"`
	BootID  string `json:"boot_id"`
	State   string `json:"state"`
}

// States of an attempt.
const (
	writing   = "writing"
	tried     = "tried"   // BootNext is set
	arrived   = "arrived" // the kernel started through it
	confirmed = "confirmed"
	refused   = "refused"
)

type loaderError struct {
	reason string
	err    error
}

func (e *loaderError) Error() string { return e.err.Error() }
func (e *loaderError) Unwrap() error { return e.err }

func because(reason string, err error) error {
	if err == nil {
		return nil
	}
	return &loaderError{reason, err}
}

// noteLoader runs early on every boot. A power cut before the server is up must
// not make a loader that works look like one that does not.
func (h *helper) noteLoader() error {
	last, err := h.attempt()
	if err != nil || (last.State != writing && last.State != tried) {
		return err
	}
	number, err := h.boots.vars.Current()
	if err != nil || number != last.Entry {
		return err
	}
	entry, err := h.boots.vars.Entry(number)
	if err != nil || folderOf(entry.Path) != last.Folder {
		return err
	}
	last.State = arrived
	return h.recordAttempt(last)
}

// renewLoader runs after settle on every boot. Nothing it finds may stop the
// appliance: it reports and leaves the working loader alone.
func (h *helper) renewLoader(ctx context.Context) error {
	st := sysupdate.Loader{At: h.now()}
	state, err := h.lookLoader(ctx)
	if state == "" && err == nil {
		return nil // not now, or this version brings no loader
	}
	st.State = state
	if err != nil {
		st.State, st.Reason = sysupdate.LoaderOld, sysupdate.LoaderInternal
		var known *loaderError
		if errors.As(err, &known) {
			st.Reason = known.reason
		}
	}
	return errors.Join(err, spool.Write(filepath.Join(h.spool, sysupdate.LoaderFile), st, 0o644))
}

func (h *helper) lookLoader(ctx context.Context) (string, error) {
	want, digest, err := readLoader(h.boots.source)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// Only a confirmed version may change what both slots start with.
	j, err := h.machine.Journal()
	if err != nil {
		return "", err
	}
	if j.Step != slotswitch.StepIdle && j.Step != slotswitch.StepDone {
		return "", nil
	}
	running, err := h.loader.Running(ctx)
	if err != nil {
		return "", err
	}
	if usual, err := h.loader.Default(ctx); err != nil || usual != running {
		return "", err
	}
	if !h.active(ctx, serverUnit) {
		return "", nil
	}
	last, err := h.attempt()
	if err != nil {
		return "", err
	}

	vars := h.boots.vars
	number, err := vars.Current()
	if err != nil {
		return h.withoutEntry(digest, because(sysupdate.LoaderNoVariables, err))
	}
	entry, err := vars.Entry(number)
	if err != nil {
		return h.withoutEntry(digest, because(sysupdate.LoaderOtherStart, err))
	}
	folder := folderOf(entry.Path)
	if folder == "" {
		return h.withoutEntry(digest, because(sysupdate.LoaderOtherStart, fmt.Errorf("started through entry %04X", number)))
	}
	part, err := h.boots.partUUID()
	if err != nil {
		return "", err
	}
	if part == "" || entry.Disk.PartUUID() != part {
		return "", because(sysupdate.LoaderOtherStart, errors.New("started from another partition"))
	}

	if last.State == arrived {
		return h.confirmLoader(last, digest)
	}
	if last.State == writing || last.State == tried {
		if last.State == tried && last.BootID == h.bootID {
			if next, err := vars.Next(); err == nil && next == last.Entry {
				return sysupdate.LoaderWaiting, nil
			}
			last.State = writing // someone took BootNext: ask again
		} else if number == last.Entry && folder == last.Folder {
			return h.confirmLoader(last, digest)
		} else if last.State == tried {
			if err = h.dropNext(last.Entry); err != nil {
				return "", err
			}
			last.State = refused
			// Files that did not survive say nothing about the new loader.
			if _, have, err := readLoader(filepath.Join(h.boots.esp, "EFI", last.Folder)); err != nil || have != last.Digest {
				last.State = writing
			}
			if err = h.recordAttempt(last); err != nil {
				return "", err
			}
		}
	}
	if _, have, err := readLoader(filepath.Join(h.boots.esp, "EFI", folder)); err == nil && have == digest {
		return sysupdate.LoaderCurrent, nil
	}
	if last.State == refused && last.Digest == digest {
		return "", because(sysupdate.LoaderRefused, errors.New("the new boot loader did not start"))
	}
	if last.Version > h.system.Version {
		return sysupdate.LoaderCurrent, nil // an older version never puts an older loader back
	}
	return h.offerLoader(want, digest, folder, entry.Disk)
}

// withoutEntry: without knowing the way of this boot nothing is changed. That
// is only worth a word when the loader of the image is not the wanted one.
func (h *helper) withoutEntry(digest string, problem error) (string, error) {
	if _, have, err := readLoader(filepath.Join(h.boots.esp, "EFI", "rocky")); err == nil && have == digest {
		return sysupdate.LoaderCurrent, nil
	}
	return "", problem
}

// confirmLoader: a boot came through the new loader.
func (h *helper) confirmLoader(a attempt, digest string) (string, error) {
	if _, have, err := readLoader(filepath.Join(h.boots.esp, "EFI", a.Folder)); err != nil || have != a.Digest {
		return "", errors.Join(errors.New("the tried boot loader changed"), err)
	}
	if err := h.boots.vars.First(a.Entry); err != nil {
		return "", err
	}
	a.State = confirmed
	if err := h.recordAttempt(a); err != nil {
		return "", err
	}
	if a.Digest != digest {
		return "", nil // a still newer one is offered on the next boot
	}
	return sysupdate.LoaderCurrent, nil
}

func (h *helper) offerLoader(want map[string][]byte, digest, folder string, disk *efiboot.Disk) (string, error) {
	target := ownFolders[0]
	if folder == target {
		target = ownFolders[1]
	}
	vars := h.boots.vars
	a := attempt{Version: h.system.Version, Digest: digest, Folder: target, BootID: h.bootID, State: writing}
	var err error
	if a.Entry, err = vars.Ensure(entryName+" "+target, disk, loaderPath(target)); err != nil {
		return "", because(sysupdate.LoaderNoVariables, err)
	}
	// While its files change, no boot may use this folder.
	if err = errors.Join(h.dropNext(a.Entry), vars.Drop(a.Entry)); err != nil {
		return "", because(sysupdate.LoaderNoVariables, err)
	}
	if err = h.recordAttempt(a); err != nil {
		return "", err
	}
	// A disk that moved to another machine has the files already. They stay as
	// they are: the first machine still starts with them.
	dir := filepath.Join(h.boots.esp, "EFI", target)
	if _, have, err := readLoader(dir); err != nil || have != digest {
		if err = h.writeLoader(dir, want); err != nil {
			if errors.Is(err, unix.ENOSPC) {
				err = because(sysupdate.LoaderNoSpace, err)
			}
			return "", err
		}
		if _, have, err = readLoader(dir); err != nil || have != digest {
			return "", errors.Join(errors.New("the boot loader was not written correctly"), err)
		}
	}
	if err = vars.SetNext(a.Entry); err != nil {
		return "", because(sysupdate.LoaderNoVariables, err)
	}
	// After BootNext: a power cut in between repeats the try instead of taking
	// one that never happened for a failure.
	a.State = tried
	if err = h.recordAttempt(a); err != nil {
		return "", err
	}
	return sysupdate.LoaderWaiting, nil
}

func (h *helper) dropNext(entry uint16) error {
	next, err := h.boots.vars.Next()
	if errors.Is(err, efiboot.ErrNone) || (err == nil && next != entry) {
		return nil
	}
	if err != nil {
		return err
	}
	return h.boots.vars.ClearNext()
}

func (h *helper) writeLoader(dir string, want map[string][]byte) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	// What an interrupted try left behind.
	old, err := filepath.Glob(filepath.Join(dir, ".new-*"))
	if err != nil {
		return err
	}
	for _, name := range old {
		if err = os.Remove(name); err != nil {
			return err
		}
	}
	need := uint64(espReserve)
	for _, data := range want {
		need += uint64(len(data))
	}
	var fs unix.Statfs_t
	if err = unix.Statfs(dir, &fs); err != nil {
		return err
	}
	if fs.Bavail*uint64(fs.Bsize) < need {
		return unix.ENOSPC
	}
	for _, name := range loaderFiles {
		if err = replace(filepath.Join(dir, name), want[name]); err != nil {
			return err
		}
	}
	return syncDir(filepath.Dir(dir))
}

// readLoader returns both files and one digest over them.
func readLoader(dir string) (map[string][]byte, string, error) {
	out := map[string][]byte{}
	var all strings.Builder
	for _, name := range loaderFiles {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, "", err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxLoader {
			return nil, "", fmt.Errorf("%s is no boot loader", name)
		}
		if out[name], err = os.ReadFile(path); err != nil {
			return nil, "", err
		}
		fmt.Fprintf(&all, "%s %s\n", sum(out[name]), name)
	}
	return out, sum([]byte(all.String())), nil
}

func loaderPath(folder string) string { return `\EFI\` + folder + `\` + shimFile }

// folderOf names the folder of a loader this appliance knows, or "". FAT does
// not tell upper from lower case.
func folderOf(path string) string {
	for _, f := range append(slices.Clone(ownFolders), "rocky") {
		if strings.EqualFold(path, loaderPath(f)) {
			return f
		}
	}
	return ""
}

func (h *helper) attempt() (attempt, error) {
	var a attempt
	data, err := os.ReadFile(filepath.Join(h.own, "loader.json"))
	if errors.Is(err, os.ErrNotExist) {
		return a, nil
	}
	if err == nil {
		err = strictjson.Decode(bytes.TrimSpace(data), &a)
	}
	return a, err
}

func (h *helper) recordAttempt(a attempt) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return replace(filepath.Join(h.own, "loader.json"), data)
}

// espUUID finds the GPT identity of the partition mounted at dir.
func espUUID(dir string) (string, error) {
	var st unix.Stat_t
	if err := unix.Stat(dir, &st); err != nil {
		return "", err
	}
	data, err := os.ReadFile(fmt.Sprintf("/sys/dev/block/%d:%d/uevent", unix.Major(uint64(st.Dev)), unix.Minor(uint64(st.Dev))))
	if err != nil {
		return "", errors.New("the EFI partition is not mounted")
	}
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "PARTUUID="); ok {
			return strings.ToLower(v), nil
		}
	}
	return "", nil
}
