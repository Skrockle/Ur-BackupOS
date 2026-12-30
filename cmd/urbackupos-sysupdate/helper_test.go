//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/slotdisk"
	"ur-backupos/internal/slotimage"
	"ur-backupos/internal/slotswitch"
	"ur-backupos/internal/state"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/testsupport"
)

const tmpfiles = "--create --prefix=/srv/ubos /usr/lib/tmpfiles.d/urbackupos.conf"

var engine = strings.Repeat("ab", 32)

// lab is an appliance without devices: disks, boot loader, systemd and the
// state commands are fakes that remember what happened.
type lab struct {
	t                         *testing.T
	dir                       string
	running, standard, next   slotswitch.Slot
	boot                      int
	manifest                  []byte
	written, sick, rebootFail bool
	small                     bool  // how the slot was written
	base                      error // what a small package finds in the running slot
	calls                     []string
	trust                     sysupdate.Trust
	version                   map[slotswitch.Slot]numbered // instead of 1.0.1 and 1.0.2
}

type numbered struct {
	name    string
	version int64
}

func (l *lab) Running(context.Context) (slotswitch.Slot, error) { return l.running, nil }
func (l *lab) Default(context.Context) (slotswitch.Slot, error) { return l.standard, nil }
func (l *lab) Pending(context.Context) (slotswitch.Slot, error) { return l.next, nil }
func (l *lab) BootID(context.Context) (string, error)           { return l.id(), nil }
func (l *lab) TryOnce(_ context.Context, s slotswitch.Slot) error {
	l.next = s
	return nil
}
func (l *lab) ClearTry(context.Context) error { l.next = ""; return nil }
func (l *lab) SetDefault(_ context.Context, s slotswitch.Slot) error {
	l.standard = s
	return nil
}
func (l *lab) id() string { return "boot-" + string(rune('a'+l.boot)) }

func (l *lab) Inactive(s slotswitch.Slot) (slotdisk.Slot, error) {
	if s == l.running {
		return slotdisk.Slot{}, errors.New("running slot")
	}
	return slotdisk.Slot{Name: s}, nil
}
func (l *lab) Write(_ context.Context, _ slotdisk.Slot, r io.Reader, digest string, _ int64, small bool) ([]byte, error) {
	l.written, l.small = true, small
	data, err := io.ReadAll(r)
	if err == nil && sum(data) != digest {
		err = errors.New("wrong slot")
	}
	return data, err
}
func (l *lab) CheckBase(_ context.Context, r io.Reader, _ string) error {
	_, err := io.ReadFull(r, make([]byte, 3))
	return errors.Join(err, l.base)
}
func (l *lab) Verify(_ context.Context, _ slotdisk.Slot, manifest []byte) error {
	if !bytes.Equal(manifest, l.manifest) {
		return errors.New("slot differs")
	}
	return nil
}
func (l *lab) Probe(context.Context) error {
	if l.sick {
		return errors.New("no answer")
	}
	return nil
}

func (l *lab) restart() {
	l.boot++
	l.running = l.standard
	if l.next != "" {
		l.running, l.next = l.next, ""
	}
}

func (l *lab) put(name string, v any) {
	l.t.Helper()
	data, ok := v.([]byte)
	if !ok {
		data, _ = json.Marshal(v)
	}
	if err := os.WriteFile(filepath.Join(l.dir, name), data, 0600); err != nil {
		l.t.Fatal(err)
	}
}

// helper is a fresh process in the running slot.
func (l *lab) helper() *helper {
	l.t.Helper()
	version := map[slotswitch.Slot]int64{slotswitch.SlotA: 1, slotswitch.SlotB: 2}[l.running]
	name := "1.0." + string(rune('0'+version))
	if v, ok := l.version[l.running]; ok {
		name, version = v.name, v.version
	}
	l.put("share/release.json", map[string]any{"version": version, "name": name, "minimum_version": 1})
	h := &helper{
		spool: filepath.Join(l.dir, "spool"), requests: filepath.Join(l.dir, "spool"), own: filepath.Join(l.dir, "own"), share: filepath.Join(l.dir, "share"),
		bootID: l.id(), now: time.Now, log: io.Discard, disk: l, loader: l, health: l,
		run: func(_ context.Context, name string, args ...string) (string, error) {
			call := strings.Join(args, " ")
			if args[0] != "is-active" && args[0] != "show" {
				l.calls = append(l.calls, call)
			}
			switch {
			case args[0] == "is-active" && args[1] == serverUnit:
				return "active\n", nil
			case args[0] == "is-active":
				return "inactive\n", errors.New("exit 3")
			case strings.HasSuffix(call, "reboot") && l.rebootFail:
				return "", errors.New("refused")
			}
			return "x\n", nil
		},
		state: func(_ context.Context, args ...string) (string, error) {
			l.calls = append(l.calls, "state "+strings.Join(args, " "))
			if args[0] == "backup" {
				return "snap-1\n", nil
			}
			return "", nil
		},
	}
	if err := h.connect(); err != nil {
		l.t.Fatal(err)
	}
	return h
}

func (l *lab) ask(action string) (sysupdate.Status, error) {
	l.t.Helper()
	h := l.helper()
	l.put("spool/request.json", sysupdate.Request{Action: action, Actor: "admin", BootID: l.id(), At: time.Now()})
	err := h.handle(l.t.Context())
	return l.status(), err
}

func (l *lab) status() (st sysupdate.Status) {
	data, err := os.ReadFile(filepath.Join(l.dir, "spool/status.json"))
	if err != nil || json.Unmarshal(data, &st) != nil {
		l.t.Fatal("no status", err)
	}
	return st
}

func (l *lab) pack(r sysupdate.Release, t sysupdate.Trust) {
	l.t.Helper()
	var out bytes.Buffer
	if err := sysupdate.Build(&out, [][]byte{t.Root}, t.ReleaseKey, r, bytes.NewReader(l.manifest), time.Now()); err != nil {
		l.t.Fatal(err)
	}
	l.put("spool/package.ubos", out.Bytes())
}

func (l *lab) release() sysupdate.Release {
	return sysupdate.Release{Schema: 1, Product: "urbackupos-appliance", Version: 2, Name: "1.0.2", Commit: engine[:40], MinimumVersion: 1, StateSchema: state.SchemaVersion, Restic: engine, RustFS: engine, Manifest: sum(l.manifest), Unpacked: 100}
}

func newLab(t *testing.T) *lab {
	t.Helper()
	old := settleTime
	settleTime = 0
	t.Cleanup(func() { settleTime = old })
	l := &lab{t: t, dir: testsupport.TempDir(t), running: slotswitch.SlotA, standard: slotswitch.SlotA, manifest: []byte("the new system")}
	for _, d := range []string{"spool", "own", "share"} {
		if err := os.Mkdir(filepath.Join(l.dir, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	l.put("share/payload.json", map[string]any{"format": 1, "source_commit": engine[:40], "files": []map[string]any{{"kind": "engine", "name": "restic", "sha256": engine}, {"kind": "engine", "name": "rustfs", "sha256": engine}}})
	var err error
	if l.trust, err = sysupdate.NewTrust(time.Now()); err != nil {
		t.Fatal(err)
	}
	l.put("share/update-root.json", l.trust.Root)
	l.pack(l.release(), l.trust)
	return l
}

func (l *lab) switchOver() {
	l.t.Helper()
	for _, step := range []struct{ action, state string }{{sysupdate.ActionCheck, sysupdate.Checked}, {sysupdate.ActionPrepare, sysupdate.Prepared}, {sysupdate.ActionStart, sysupdate.Trying}} {
		if st, err := l.ask(step.action); err != nil || st.State != step.state || st.Release == nil || st.Actor != "admin" {
			l.t.Fatal(step.action, st, err)
		}
	}
}

func TestUpdate(t *testing.T) {
	l := newLab(t)
	l.switchOver()
	want := []string{"state close", "stop " + serverUnit, "state idle", "state backup", "state verify snap-1", "--no-block reboot"}
	if !slices.Equal(l.calls, want) || l.next != slotswitch.SlotB || l.standard != slotswitch.SlotA {
		t.Fatal(l.calls, l.next)
	}
	l.calls = nil
	l.restart()
	if err := l.helper().boot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := l.helper().settle(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want = []string{tmpfiles, "state migrate", "state close", "state open"}; !slices.Equal(l.calls, want) || l.standard != slotswitch.SlotB || l.status().State != sysupdate.Done {
		t.Fatal(l.calls, l.standard, l.status())
	}
	if _, err := os.Stat(filepath.Join(l.dir, "spool/package.ubos")); err == nil {
		t.Fatal("the used package stays")
	}
	l.pack(l.release(), l.trust)
	if st, err := l.ask(sysupdate.ActionPrepare); err == nil || st.Reason != "not-newer" {
		t.Fatal("same version again:", st, err)
	}
	if st, err := l.ask(sysupdate.ActionStart); err == nil || st.State != sysupdate.Failed {
		t.Fatal("start without a prepared version:", st)
	}
}

func TestSickVersionReturns(t *testing.T) {
	l := newLab(t)
	l.switchOver()
	l.restart()
	l.sick, l.calls = true, nil
	h := l.helper()
	h.machine, _ = slotswitch.New(filepath.Join(h.own, "journal"), slotswitch.Deps{HealthAttempts: 1, Gate: gate{h}, Backup: backups{h}, Slots: written{h}, Boot: l, Health: healthy{h}, Reconciler: reconciler{}})
	if err := errors.Join(h.boot(t.Context()), h.settle(t.Context())); err != nil {
		t.Fatal(err)
	}
	if want := []string{tmpfiles, "state migrate", "--no-block reboot"}; !slices.Equal(l.calls, want) || l.standard != slotswitch.SlotA {
		t.Fatal(l.calls, l.standard)
	}
	l.calls = nil
	l.restart()
	if err := l.helper().boot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"state restore snap-1", "state close", "state open"}; !slices.Equal(l.calls, want) || l.running != slotswitch.SlotA || l.status().State != sysupdate.Returned {
		t.Fatal(l.calls, l.status())
	}
	if err := l.helper().settle(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The same version may be tried again.
	if st, err := l.ask(sysupdate.ActionStart); err != nil || st.State != sysupdate.Trying {
		t.Fatal(st, err)
	}
}

// The new slot never came up: the boot loader is back in the old one.
func TestDeadVersionReturns(t *testing.T) {
	l := newLab(t)
	l.switchOver()
	l.next = ""
	l.restart()
	l.calls = nil
	if err := l.helper().boot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"state restore snap-1", "state close", "state open"}; !slices.Equal(l.calls, want) || l.status().State != sysupdate.Returned {
		t.Fatal(l.calls, l.status())
	}
}

func TestRefusalsKeepTheOtherSlot(t *testing.T) {
	other, err := sysupdate.NewTrust(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for reason, change := range map[string]func(*lab){
		"signature": func(l *lab) { l.pack(l.release(), other) },
		"no-trust":  func(l *lab) { os.Remove(filepath.Join(l.dir, "share/update-root.json")) },
		"restic": func(l *lab) {
			r := l.release()
			r.Restic = strings.Repeat("0", 64)
			l.pack(r, l.trust)
		},
		"rustfs": func(l *lab) {
			r := l.release()
			r.RustFS = strings.Repeat("0", 64)
			l.pack(r, l.trust)
		},
		"package": func(l *lab) {
			p := filepath.Join(l.dir, "spool/package.ubos")
			data, _ := os.ReadFile(p)
			l.put("spool/package.ubos", bytes.Replace(data, l.manifest, []byte("the new sYstem"), 1))
		},
	} {
		t.Run(reason, func(t *testing.T) {
			l := newLab(t)
			change(l)
			st, err := l.ask(sysupdate.ActionPrepare)
			if err == nil || st.State != sysupdate.Failed || st.Reason != reason || l.written {
				t.Fatal(st, err, l.written)
			}
		})
	}
}

func TestSmallPackage(t *testing.T) {
	l := newLab(t)
	base := sysupdate.Base{Version: 1, Name: "1.0.1", Commit: engine[:40], Manifest: strings.Repeat("12", 32)}
	small := func(b sysupdate.Base) {
		r := l.release()
		r.Base = &b
		l.pack(r, l.trust)
	}
	other := base
	other.Commit = strings.Repeat("0", 40)
	small(other)
	if st, err := l.ask(sysupdate.ActionPrepare); err == nil || st.Reason != "base" || l.written {
		t.Fatal("for another version:", st, err)
	}
	small(base)
	l.base = slotimage.ErrBase
	for _, action := range []string{sysupdate.ActionCheck, sysupdate.ActionPrepare} {
		if st, err := l.ask(action); err == nil || st.Reason != "base" || st.Release == nil || l.written {
			t.Fatal("changed system:", st, err)
		}
	}
	l.base = nil
	l.switchOver()
	if !l.small {
		t.Fatal("written like a complete package")
	}
	// The slot that runs now was written by an update: its manifest counts too.
	l.restart()
	if err := errors.Join(l.helper().boot(t.Context()), l.helper().settle(t.Context())); err != nil {
		t.Fatal(err)
	}
	r := l.release()
	r.Version, r.Name = 3, "1.0.3"
	r.Base = &sysupdate.Base{Version: 2, Name: "1.0.2", Commit: r.Commit, Manifest: base.Manifest}
	l.pack(r, l.trust)
	if st, err := l.ask(sysupdate.ActionCheck); err == nil || st.Reason != "base" {
		t.Fatal("another slot of the same version:", st, err)
	}
	r.Base.Manifest = r.Manifest
	l.pack(r, l.trust)
	if st, err := l.ask(sysupdate.ActionCheck); err != nil {
		t.Fatal(st, err)
	}
}

func TestLinkInsteadOfPackage(t *testing.T) {
	l := newLab(t)
	p := filepath.Join(l.dir, "spool/package.ubos")
	if err := errors.Join(os.Rename(p, p+"2"), os.Symlink(p+"2", p)); err != nil {
		t.Fatal(err)
	}
	if st, err := l.ask(sysupdate.ActionCheck); err == nil || st.Reason != "package" {
		t.Fatal(st, err)
	}
}

func TestOldRequestIsIgnored(t *testing.T) {
	l := newLab(t)
	h := l.helper()
	l.put("spool/request.json", sysupdate.Request{Action: sysupdate.ActionCheck, Actor: "admin", BootID: "earlier", At: time.Now()})
	if h.handle(t.Context()) == nil || l.status().State != sysupdate.Failed {
		t.Fatal(l.status())
	}
}

// A power cut between two steps must not leave the console waiting.
func TestStatusAfterPowerCut(t *testing.T) {
	l := newLab(t)
	for _, state := range []string{sysupdate.Working, sysupdate.Trying} {
		l.put("spool/status.json", sysupdate.Status{Action: sysupdate.ActionStart, Actor: "admin", State: state, BootID: "earlier", At: time.Now()})
		l.restart()
		if err := l.helper().boot(t.Context()); err != nil || l.status().State != sysupdate.Failed || l.status().Actor != "admin" {
			t.Fatal(state, l.status(), err)
		}
	}
	l.switchOver()
	trying := l.status()
	l.restart()
	if err := errors.Join(l.helper().boot(t.Context()), l.helper().settle(t.Context())); err != nil {
		t.Fatal(err)
	}
	l.put("spool/status.json", trying) // the last write was lost
	l.restart()
	if err := l.helper().boot(t.Context()); err != nil || l.status().State != sysupdate.Done {
		t.Fatal(l.status(), err)
	}
}

func TestRestartRefused(t *testing.T) {
	l := newLab(t)
	l.rebootFail = true
	for _, a := range []string{sysupdate.ActionPrepare, sysupdate.ActionStart} {
		l.ask(a)
	}
	if st := l.status(); st.State != sysupdate.Failed || l.next != "" || l.calls[len(l.calls)-1] != "start "+serverUnit || !slices.Contains(l.calls, "state open") {
		t.Fatal(st, l.next, l.calls)
	}
	l.rebootFail = false
	if st, err := l.ask(sysupdate.ActionStart); err != nil || st.State != sysupdate.Trying {
		t.Fatal(st, err)
	}
}

// A small update reads the running system: its service must see all of /usr.
func TestServiceSeesTheWholeRunningSystem(t *testing.T) {
	unit, err := os.ReadFile("../../deploy/appliance/systemd/urbackupos-sysupdate.service")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(unit), "\n") {
		name, _, _ := strings.Cut(line, "=")
		if slices.Contains([]string{"ProtectKernelModules", "InaccessiblePaths", "TemporaryFileSystem", "RootDirectory", "RootImage"}, name) {
			t.Fatal(line)
		}
	}
	if !strings.Contains(string(unit), "\nCapabilityBoundingSet=~CAP_SYS_MODULE\n") || !strings.Contains(string(unit), "\nSystemCallFilter=~@module\n") {
		t.Fatal("the service may load kernel modules")
	}
}
