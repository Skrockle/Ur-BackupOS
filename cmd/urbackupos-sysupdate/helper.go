//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/slotdisk"
	"ur-backupos/internal/slotimage"
	"ur-backupos/internal/slotswitch"
	"ur-backupos/internal/slotswitch/grubboot"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"

	"golang.org/x/sys/unix"
)

const (
	serverUnit = "urbackupos-server.service"
	engineUnit = "rustfs.service"
	ownUnit    = "urbackupos-sysupdate.service"
)

type slots interface {
	Inactive(slotswitch.Slot) (slotdisk.Slot, error)
	Write(ctx context.Context, s slotdisk.Slot, archive io.Reader, digest string, limit int64, small bool) ([]byte, error)
	CheckBase(ctx context.Context, archive io.Reader, digest string) error
	Verify(ctx context.Context, s slotdisk.Slot, manifest []byte) error
}

type prober interface {
	Probe(ctx context.Context) error
}

type helper struct {
	spool    string // server-owned: package, status
	requests string // server-owned
	own      string // root-owned: trust, prepared slot, journal
	share    string // what this slot is
	plans    string // server-owned: one directory per plan
	bootID   string
	now      func() time.Time
	log      io.Writer
	disk     slots
	// run calls a fixed system program and returns its output.
	run func(ctx context.Context, name string, args ...string) (string, error)
	// state runs one "state" subcommand as the server user.
	state   func(ctx context.Context, args ...string) (string, error)
	health  prober
	machine *slotswitch.Machine
	loader  slotswitch.Boot
	system  sysupdate.System
}

// prepared is the root-owned record of a completely written and checked slot.
type prepared struct {
	Slot    slotswitch.Slot   `json:"slot"`
	Release sysupdate.Release `json:"release"`
	Actor   string            `json:"actor"`
	// Storage tells whether the storage engine ran before the switch.
	Storage bool `json:"storage"`
}

func (h *helper) connect() error {
	if err := os.MkdirAll(filepath.Join(h.own, "journal"), 0o700); err != nil {
		return err
	}
	if h.loader == nil {
		h.loader = &grubboot.Boot{Runner: runner{h.run}, EnvFile: "/boot/efi/EFI/rocky/grubenv", ReadFile: os.ReadFile}
	}
	var err error
	if h.system, err = sysupdate.ReadSystem(h.share); err != nil {
		return err
	}
	h.machine, err = slotswitch.New(filepath.Join(h.own, "journal"), slotswitch.Deps{
		HealthAttempts: 30, HealthWait: 6 * time.Second,
		Gate: gate{h}, Backup: backups{h}, Slots: written{h}, Boot: h.loader, Health: healthy{h}, Reconciler: reconciler{},
	})
	return err
}

type runner struct {
	run func(context.Context, string, ...string) (string, error)
}

func (r runner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := r.run(ctx, name, args...)
	return []byte(out), err
}

func (h *helper) handle(ctx context.Context) error {
	st := sysupdate.Status{BootID: h.bootID, At: h.now()}
	chosen := false
	data, err := spool.Read(filepath.Join(h.requests, sysupdate.RequestFile), 4<<10)
	var req sysupdate.Request
	if err != nil || strictjson.Decode(data, &req) != nil {
		err = errors.New("invalid request")
	} else if err = req.Check(h.bootID, h.now()); err == nil {
		st.Action, st.Actor = req.Action, req.Actor
		fmt.Fprintf(h.log, "request: %s by %s\n", req.Action, req.Actor)
		switch req.Action {
		case sysupdate.ActionCheck:
			err = h.check(ctx, &st)
		case sysupdate.ActionPrepare:
			err = h.prepare(ctx, &st)
		case sysupdate.ActionStart:
			err = h.start(ctx, &st)
		case sysupdate.ActionStable, sysupdate.ActionDev:
			chosen, err = true, h.choose(req)
		}
	}
	if chosen {
		return err // with an answer of its own
	}
	if err != nil {
		st.State, st.Reason, st.At = sysupdate.Failed, sysupdate.Reason(err), h.now()
		return errors.Join(err, h.write(st))
	}
	return nil
}

func (h *helper) write(st sysupdate.Status) error {
	return spool.Write(filepath.Join(h.spool, sysupdate.StatusFile), st, 0o644)
}

func (h *helper) report(st *sysupdate.Status, state string) error {
	st.State, st.At = state, h.now()
	return h.write(*st)
}

// open verifies the package up to its slot archive and whether it fits here.
func (h *helper) open(f *os.File, st *sysupdate.Status) (*sysupdate.Package, error) {
	shipped, err := os.ReadFile(filepath.Join(h.share, "update-root.json"))
	if err != nil {
		return nil, sysupdate.ErrNoTrust
	}
	stored, err := os.ReadFile(filepath.Join(h.own, "root.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	trusted, err := sysupdate.NewestRoot(shipped, stored)
	if err != nil {
		return nil, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	p, err := sysupdate.Open(f, trusted, h.now())
	if err != nil {
		return nil, err
	}
	st.Release = &p.Release
	return p, h.accept(p.Release)
}

// accept asks whether the release fits this system, its channel and its plans as
// they are now. The key says nothing about the channel.
func (h *helper) accept(r sysupdate.Release) error {
	have := h.system.Installed(state.SchemaVersion)
	have.Channel = h.channel()
	if p, err := h.prepared(); err == nil && p.Release.Version == h.system.Version && p.Release.Commit == h.system.Commit {
		have.Manifest = p.Release.Manifest
	}
	var err error
	if have.Engines, err = sysupdate.EnginesInUse(h.plans); err != nil {
		return err
	}
	return r.Accept(have)
}

func (h *helper) file() (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(h.spool, sysupdate.PackageFile), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, sysupdate.ErrPackage
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > sysupdate.MaxPackage {
		f.Close()
		return nil, sysupdate.ErrPackage
	}
	return f, nil
}

func (h *helper) check(ctx context.Context, st *sysupdate.Status) error {
	if err := h.report(st, sysupdate.Working); err != nil {
		return err
	}
	f, err := h.file()
	if err != nil {
		return err
	}
	defer f.Close()
	if err = h.verify(ctx, f, st); err != nil {
		return err
	}
	return h.report(st, sysupdate.Checked)
}

func (h *helper) verify(ctx context.Context, f *os.File, st *sysupdate.Status) error {
	p, err := h.open(f, st)
	if err != nil {
		return err
	}
	if p.Release.Base != nil {
		if err = h.disk.CheckBase(ctx, p.Slot(), p.Release.Manifest); err != nil {
			return baseReason(err)
		}
	}
	if err = p.Finish(); err != nil {
		return err
	}
	return replace(filepath.Join(h.own, "root.json"), p.Root)
}

func (h *helper) prepare(ctx context.Context, st *sysupdate.Status) error {
	j, err := h.machine.Journal()
	if err != nil {
		return err
	}
	if j.Step != slotswitch.StepIdle && j.Step != slotswitch.StepDone {
		return sysupdate.ErrBusy
	}
	if err = h.report(st, sysupdate.Working); err != nil {
		return err
	}
	f, err := h.file()
	if err != nil {
		return err
	}
	defer f.Close()
	// The whole package first: a damaged one must not cost the old version in
	// the other slot.
	if err = h.verify(ctx, f, st); err != nil {
		return err
	}
	running, err := h.loader.Running(ctx)
	if err != nil {
		return err
	}
	usual, err := h.loader.Default(ctx)
	if err != nil {
		return err
	}
	if running != usual {
		return errors.New("running slot is not the confirmed one")
	}
	target, err := h.disk.Inactive(running.Other())
	if err != nil {
		return err
	}
	if err = remove(filepath.Join(h.own, "prepared.json")); err != nil {
		return err
	}
	// The console could have changed the file since: verify again while writing.
	p, err := h.open(f, st)
	if err != nil {
		return err
	}
	manifest, err := h.disk.Write(ctx, target, p.Slot(), p.Release.Manifest, p.Release.Unpacked, p.Release.Base != nil)
	if err != nil {
		return baseReason(err)
	}
	if err = p.Finish(); err != nil {
		return err
	}
	if err = h.disk.Verify(ctx, target, manifest); err != nil {
		return err
	}
	if err = replace(filepath.Join(h.own, "manifest.json"), manifest); err != nil {
		return err
	}
	if err = h.record(prepared{Slot: target.Name, Release: p.Release, Actor: st.Actor}); err != nil {
		return err
	}
	return h.report(st, sysupdate.Prepared)
}

// baseReason tells the console that the complete package would still work.
func baseReason(err error) error {
	if errors.Is(err, slotimage.ErrBase) {
		return errors.Join(sysupdate.ErrBase, err)
	}
	return err
}

func (h *helper) record(p prepared) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return replace(filepath.Join(h.own, "prepared.json"), data)
}

func (h *helper) prepared() (prepared, error) {
	var p prepared
	data, err := os.ReadFile(filepath.Join(h.own, "prepared.json"))
	if err != nil || strictjson.Decode(data, &p) != nil {
		return prepared{}, errors.New("no version is prepared")
	}
	return p, nil
}

func (h *helper) start(ctx context.Context, st *sysupdate.Status) error {
	p, err := h.prepared()
	if err != nil {
		return err
	}
	st.Release = &p.Release
	if err = h.accept(p.Release); err != nil {
		return err
	}
	running, err := h.loader.Running(ctx)
	if err != nil || p.Slot != running.Other() {
		return errors.New("the prepared version is not in the other slot")
	}
	for _, unit := range hostpower.BusyUnits {
		if unit == ownUnit {
			continue
		}
		// Prints the state and fails when it is not "active".
		answer, _ := h.run(ctx, systemctl, "is-active", unit)
		if s := strings.TrimSpace(answer); s != "inactive" && s != "failed" {
			return sysupdate.ErrBusy
		}
	}
	p.Actor, p.Storage = st.Actor, h.active(ctx, engineUnit)
	if err = h.record(p); err != nil {
		return err
	}
	if err = h.report(st, sysupdate.Working); err != nil {
		return err
	}
	err = h.machine.Begin(ctx, p.Release.Name, "sha256:"+p.Release.Manifest)
	if err != nil {
		// Whatever went wrong, the console must come back.
		_, again := h.run(context.WithoutCancel(ctx), systemctl, "start", serverUnit)
		return errors.Join(err, again)
	}
	if err = h.report(st, sysupdate.Trying); err == nil {
		_, err = h.run(ctx, systemctl, "--no-block", "reboot")
	}
	if err == nil {
		return nil
	}
	// No restart: take the attempt back and let the console return.
	ctx = context.WithoutCancel(ctx)
	back := h.loader.ClearTry(ctx)
	if back == nil {
		_, back = h.machine.Resume(ctx)
	}
	_, again := h.run(ctx, systemctl, "start", serverUnit)
	return errors.Join(err, back, again)
}

func (h *helper) active(ctx context.Context, unit string) bool {
	out, _ := h.run(ctx, systemctl, "is-active", unit)
	return strings.TrimSpace(out) == "active"
}

// boot runs before the server. In the new slot it only lifts the state schema;
// the decision needs the running server. In the old slot it finishes a failed
// attempt, because the state must be put back while nobody uses it.
func (h *helper) boot(ctx context.Context) error {
	j, err := h.machine.Journal()
	if err != nil {
		return err
	}
	if j.Step == slotswitch.StepIdle || j.Step == slotswitch.StepDone {
		return h.settled(j)
	}
	running, err := h.loader.Running(ctx)
	if err != nil {
		return err
	}
	if running == j.New && j.Step == slotswitch.StepTrying {
		// The new version may bring directories on the services partition;
		// at boot they are created before that partition is mounted.
		_, made := h.run(ctx, "/usr/bin/systemd-tmpfiles", "--create", "--prefix=/srv/ubos", "/usr/lib/tmpfiles.d/urbackupos.conf")
		_, err = h.state(ctx, "migrate")
		return errors.Join(made, err)
	}
	if running == j.New && j.Step == slotswitch.StepRollback {
		return nil // settle restarts into the old slot
	}
	return h.resume(ctx)
}

// settled corrects a status that a power cut left behind: without an open
// switch nothing is in progress, and the console must not wait or stay locked.
func (h *helper) settled(j slotswitch.Journal) error {
	var st sysupdate.Status
	data, err := spool.Read(filepath.Join(h.spool, sysupdate.StatusFile), 8<<10)
	if err != nil || strictjson.Decode(data, &st) != nil || (st.State != sysupdate.Working && st.State != sysupdate.Trying) {
		return nil
	}
	switch {
	case st.State == sysupdate.Trying && j.Outcome == slotswitch.OutcomeConfirmed:
		return h.report(&st, sysupdate.Done)
	case st.State == sysupdate.Trying && j.Step == slotswitch.StepDone:
		return h.report(&st, sysupdate.Returned)
	}
	st.Reason = sysupdate.Reason(nil)
	return h.report(&st, sysupdate.Failed)
}

// settle runs after the server started. Its unit restarts the system when it
// fails, and the boot loader then starts the old slot by itself.
func (h *helper) settle(ctx context.Context) error {
	j, err := h.machine.Journal()
	if err != nil || j.Step == slotswitch.StepIdle || j.Step == slotswitch.StepDone {
		return nil
	}
	running, err := h.loader.Running(ctx)
	if err != nil {
		return err
	}
	if running == j.Old {
		return nil // boot has tried; jobs stay closed and the console shows it
	}
	return h.resume(ctx)
}

func (h *helper) resume(ctx context.Context) error {
	j, err := h.machine.Resume(ctx)
	if err != nil {
		return err
	}
	st := sysupdate.Status{Action: sysupdate.ActionStart, BootID: h.bootID}
	if j.Step == slotswitch.StepDone {
		// The package has served its purpose and takes up half a gigabyte.
		_ = os.Remove(filepath.Join(h.spool, sysupdate.PackageFile))
	}
	if p, err := h.prepared(); err == nil {
		st.Actor, st.Release = p.Actor, &p.Release
	}
	switch {
	case j.Step == slotswitch.StepRollback:
		_, err = h.run(ctx, systemctl, "--no-block", "reboot")
		return err
	case j.Step != slotswitch.StepDone:
		return nil
	case j.Outcome == slotswitch.OutcomeConfirmed:
		return h.report(&st, sysupdate.Done)
	default:
		return h.report(&st, sysupdate.Returned)
	}
}

// The switch machine's view of this appliance.

type gate struct{ h *helper }

func (g gate) Close(ctx context.Context) error { _, err := g.h.state(ctx, "close"); return err }
func (g gate) Open(ctx context.Context) error  { _, err := g.h.state(ctx, "open"); return err }

// Drained stops the server; the console drained the jobs before it asked. With
// the server gone nothing can start, so one look at the state is enough.
func (g gate) Drained(ctx context.Context) error {
	if _, err := g.h.run(ctx, systemctl, "stop", serverUnit); err != nil {
		return err
	}
	if _, err := g.h.state(ctx, "idle"); err != nil {
		return sysupdate.ErrBusy
	}
	return nil
}

type backups struct{ h *helper }

func (b backups) Backup(ctx context.Context) (string, error) {
	out, err := b.h.state(ctx, "backup")
	return strings.TrimSpace(out), err
}
func (b backups) Verify(ctx context.Context, ref string) error {
	_, err := b.h.state(ctx, "verify", ref)
	return err
}
func (b backups) Restore(ctx context.Context, ref string) error {
	_, err := b.h.state(ctx, "restore", ref)
	return err
}

// written hands the already prepared slot to the machine and reads it once more.
type written struct{ h *helper }

func (w written) SyncInactive(_ context.Context, slot slotswitch.Slot, version string) error {
	p, err := w.h.prepared()
	if err != nil || p.Slot != slot || p.Release.Name != version {
		return errors.New("another version is prepared")
	}
	return nil
}

func (w written) Verify(ctx context.Context, slot slotswitch.Slot, digest string) error {
	manifest, err := os.ReadFile(filepath.Join(w.h.own, "manifest.json"))
	if err != nil {
		return err
	}
	if "sha256:"+sum(manifest) != digest {
		return errors.New("manifest does not belong to the release")
	}
	target, err := w.h.disk.Inactive(slot)
	if err != nil {
		return err
	}
	return w.h.disk.Verify(ctx, target, manifest)
}

// healthy: the server answers twice without a restart in between, and the
// storage engine runs if it did before. A disk that was missing already before
// the update is no reason to go back.
type healthy struct{ h *helper }

func (c healthy) Check(ctx context.Context) error {
	before, err := c.look(ctx)
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(settleTime):
	}
	after, err := c.look(ctx)
	if err == nil && before != after {
		err = errors.New("server restarted")
	}
	return err
}

var settleTime = 20 * time.Second

func (c healthy) look(ctx context.Context) (string, error) {
	if !c.h.active(ctx, serverUnit) {
		return "", errors.New("server does not run")
	}
	p, err := c.h.prepared()
	if err != nil {
		return "", err
	}
	if p.Release.Version != c.h.system.Version || p.Release.Commit != c.h.system.Commit {
		return "", errors.New("another version runs")
	}
	if p.Storage && !c.h.active(ctx, engineUnit) {
		return "", errors.New("storage engine does not run")
	}
	if err = c.h.health.Probe(ctx); err != nil {
		return "", err
	}
	return c.h.run(ctx, systemctl, "show", "-P", "InvocationID", serverUnit)
}

// The server takes the native inventory itself at every start, before its first
// job, and an update moves no repository. Nothing is left to do here.
type reconciler struct{}

func (reconciler) Reconcile(context.Context) error { return nil }
