//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
)

const (
	systemctl      = "/usr/bin/systemctl"
	serverProgram  = "/usr/libexec/urbackupos/urbackupos-server"
	serverUnit     = "urbackupos-server.service"
	poolUnit       = "urbackupos-pool-open.service"
	ownRestoreUnit = "urbackupos-config-restore.service"
	restoreStart   = 3 * time.Minute
)

// restorer puts a configuration backup back
// (docs/architecture/2026-12-27-config-restore.md). It never formats, opens or
// closes a disk: it only replaces files below /srv/ubos and starts the units
// that every boot starts.
type restorer struct {
	layout
	key    string
	files  configbackup.Replacement
	uid    int
	gid    int
	clock  func() time.Time
	log    io.Writer
	run    func(ctx context.Context, name string, args ...string) (string, error)
	server func(ctx context.Context, args ...string) (string, error) // as the server user
	probe  func(ctx context.Context) error
	pause  time.Duration
	start  time.Duration // how long the console may take
}

// refusal carries the reason that the page explains.
type refusal string

func (r refusal) Error() string { return "refused: " + string(r) }

// checked is the root-owned record of the file the administrator saw.
type checked struct {
	Content string                `json:"content"`
	At      time.Time             `json:"at"`
	Summary *configbackup.Summary `json:"summary"`
}

// saved is the answer of "urbackupos-server config-restore check".
type saved struct {
	Reason     string   `json:"reason,omitempty"`
	Computers  int      `json:"computers"`
	Accounts   []string `json:"accounts"`
	LastBackup int64    `json:"last_backup"`
	Address    string   `json:"address"`
}

func appliance(l layout, clock func() time.Time, log io.Writer) (*restorer, error) {
	u, err := user.Lookup("urbackupos")
	if err != nil {
		return nil, err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err1 != nil || err2 != nil || uid <= 0 || gid <= 0 {
		return nil, errors.New("server user is unusable")
	}
	r := &restorer{layout: l, key: filepath.Join(configbackup.KeyDirectory, configbackup.KeyFile), files: configbackup.Replacement{Root: l.root}, uid: uid, gid: gid, clock: clock, log: log, pause: 3 * time.Second, start: restoreStart}
	r.run = func(ctx context.Context, name string, args ...string) (string, error) {
		return execute(exec.CommandContext(ctx, name, args...))
	}
	r.server = func(ctx context.Context, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, serverProgram, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
		return execute(cmd)
	}
	r.probe = sysupdate.Console{Config: filepath.Join(l.root, "server/server.json")}.Probe
	return r, nil
}

func execute(cmd *exec.Cmd) (string, error) {
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.WaitDelay = 5 * time.Second
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	if err != nil {
		err = fmt.Errorf("%s: %w: %.300s", filepath.Base(cmd.Path), err, problem.String())
	}
	return out.String(), err
}

func (r *restorer) report(st *configbackup.RestoreStatus) error {
	st.At = r.clock()
	// The server reads the answer; everything else stays with root.
	defer syscall.Umask(syscall.Umask(0o022))
	return spool.Write(filepath.Join(r.dir, configbackup.RestoreStatusFile), *st, 0o644)
}

func (r *restorer) work(name string) string { return filepath.Join(r.root, "restore", name) }

// handle answers one request.
func (r *restorer) handle(ctx context.Context) error {
	// The key leaves memory whatever happens next.
	key, keyErr := spool.Read(r.key, 1<<10)
	defer clear(key)
	if err := os.Remove(r.key); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	st := configbackup.RestoreStatus{State: configbackup.Failed, Reason: "request"}
	var req configbackup.RestoreRequest
	data, err := spool.Read(filepath.Join(r.spool, configbackup.RestoreRequestFile), 4<<10)
	if err == nil {
		err = strictjson.Decode(data, &req)
	}
	now := r.clock()
	if err != nil || !identifiers.Valid(req.Actor) || req.At.After(now.Add(time.Minute)) || req.At.Before(now.Add(-requestAge)) {
		return errors.Join(errors.New("invalid or old request"), r.report(&st))
	}
	st.Action, st.Actor, st.Asked = req.Action, req.Actor, req.At
	if j, err := r.files.Journal(); err != nil || j.Open() {
		st.Reason = "busy"
		return errors.Join(errors.New("an earlier restore is still open"), err, r.report(&st))
	}
	st.State, st.Reason = configbackup.Working, ""
	if err = r.report(&st); err != nil {
		return err
	}
	switch req.Action {
	case configbackup.ActionCheck:
		if err = keyErr; err != nil {
			err = refusal("key")
			break
		}
		if req.Copy != "" {
			if err = r.fetch(ctx, req.Copy); err != nil {
				break
			}
		}
		err = r.check(ctx, &st, string(key))
	case configbackup.ActionApply:
		err = r.apply(ctx, &st, req.Content)
	case configbackup.ActionDiscard:
		err = r.discard()
	default:
		err = refusal("request")
	}
	st.State = configbackup.Done
	if err != nil {
		st.State, st.Reason = configbackup.Failed, "content"
		var why refusal
		if errors.As(err, &why) {
			st.Reason = string(why)
		} else if errors.Is(err, syscall.ENOSPC) {
			st.Reason = "space"
		}
	}
	if why := refusal(""); errors.As(err, &why) && why != "start" {
		// The page explains it; to systemd this is no failure of the device.
		fmt.Fprintln(r.log, err)
		err = nil
	}
	return errors.Join(err, r.report(&st))
}

func (r *restorer) discard() error {
	err := r.files.Discard()
	for _, name := range []string{r.work("checked.json"), filepath.Join(r.dir, configbackup.UploadFile)} {
		if e := os.Remove(name); e != nil && !errors.Is(e, fs.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// check unpacks the file beside the running state and lets the server user
// look at it. Nothing on the device changes.
func (r *restorer) check(ctx context.Context, st *configbackup.RestoreStatus, key string) (err error) {
	upload := filepath.Join(r.dir, configbackup.UploadFile)
	f, err := os.OpenFile(upload, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > configbackup.MaxUpload {
		return errors.New("no usable file")
	}
	if err = errors.Join(r.files.Prepare(), r.files.Discard()); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, r.discard())
		}
	}()
	in, sum := r.files.Incoming(), sha256.New()
	m, err := configbackup.Extract(io.TeeReader(f, sum), strings.ToUpper(strings.Join(strings.Fields(key), "")), in)
	if errors.Is(err, configbackup.ErrIdentity) {
		return refusal("key")
	}
	if err != nil {
		return err
	}
	keep, err := r.keepPool(m.Pool)
	if err != nil {
		return err
	}
	if m.Info.Copy && m.Pool && !keep {
		// Its rescue bundle is missing; the file from outside has to come first.
		return refusal("nopool")
	}
	// The state joins the server directory; both belong to the server user.
	if err = os.Rename(filepath.Join(in, "state"), filepath.Join(in, "server/state")); err != nil {
		return err
	}
	if err = errors.Join(r.own(filepath.Join(in, "server")), os.Chmod(in, 0o711)); err != nil {
		return err
	}
	out, err := r.server(ctx, "config-restore", "check", "--dir", filepath.Join(in, "server"))
	if err != nil {
		return err
	}
	var answer saved
	if json.Unmarshal([]byte(out), &answer) != nil {
		return errors.New("server gave no answer")
	}
	if answer.Reason != "" {
		return refusal(answer.Reason)
	}
	st.Content = hex.EncodeToString(sum.Sum(nil))
	st.Summary = &configbackup.Summary{Info: m.Info, Pool: m.Pool, KeepPool: keep, Computers: answer.Computers, Accounts: answer.Accounts, LastBackup: answer.LastBackup, Address: answer.Address, Moved: answer.Address != r.address()}
	if err = spool.Write(r.work("checked.json"), checked{st.Content, r.clock(), st.Summary}, 0o600); err != nil {
		return err
	}
	return os.Remove(upload)
}

// keepPool compares the pool of this device with that of the file. Another
// pool is never replaced: its keys exist only here.
func (r *restorer) keepPool(inFile bool) (bool, error) {
	if _, err := os.Lstat(filepath.Join(r.root, "pool/pool.json")); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	here, err := os.ReadFile(filepath.Join(r.root, "rustfs/credentials.env"))
	if err != nil || !inFile {
		return false, refusal("pool")
	}
	there, err := os.ReadFile(filepath.Join(r.files.Incoming(), "rustfs/credentials.env"))
	if err != nil || !bytes.Equal(here, there) {
		return false, refusal("pool")
	}
	return true, nil
}

// own hands a freshly extracted tree to the server user. The tree was made by
// this program in a directory of root, so it holds no links.
func (r *restorer) own(dir string) error {
	return filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(path, r.uid, r.gid)
	})
}

// address is where this device can be reached now.
func (r *restorer) address() string {
	data, err := spool.Read(filepath.Join(r.root, "server/server.json"), 256<<10)
	var cfg struct {
		Web string `json:"web_listen"`
	}
	if err != nil || json.Unmarshal(data, &cfg) != nil {
		return ""
	}
	addr, err := netip.ParseAddrPort(cfg.Web)
	if err != nil {
		return ""
	}
	return addr.Addr().String()
}

func (r *restorer) busy(ctx context.Context) bool {
	for _, unit := range append([]string{"urbackupos-config.service", "urbackupos-config-copy.service"}, hostpower.BusyUnits...) {
		if unit == ownRestoreUnit {
			continue
		}
		answer, _ := r.run(ctx, systemctl, "is-active", unit)
		if s := strings.TrimSpace(answer); s != "inactive" && s != "failed" {
			return true
		}
	}
	return false
}

func (r *restorer) apply(ctx context.Context, st *configbackup.RestoreStatus, content string) error {
	var c checked
	data, err := spool.Read(r.work("checked.json"), 64<<10)
	if err != nil || strictjson.Decode(data, &c) != nil || c.Summary == nil || c.Content != content || r.clock().Sub(c.At) > configbackup.OfferTime {
		return refusal("request")
	}
	if r.busy(ctx) {
		return refusal("busy")
	}
	st.Content, st.Summary = c.Content, c.Summary
	// One file is applied once: from here on it changes.
	if err = os.Remove(r.work("checked.json")); err != nil {
		return err
	}
	if _, err = r.run(ctx, systemctl, "stop", serverUnit); err != nil {
		return err
	}
	// A stopped helper must still bring the device back.
	back := context.WithoutCancel(ctx)
	err = r.files.Swap(configbackup.Items(*c.Summary), r.clock(), st.Actor, c.Content, st.Asked)
	if err == nil {
		var out string
		out, err = r.server(ctx, "config-restore", "finish", "--config", filepath.Join(r.root, "server/server.json"), "--actor", st.Actor, "--content", c.Content, "--name", c.Summary.Info.Name, "--created", c.Summary.Info.Created.Format(time.RFC3339))
		fmt.Fprint(r.log, out)
	}
	if err == nil {
		r.settings(ctx)
		if _, err = r.run(ctx, systemctl, "start", serverUnit); err == nil {
			err = r.answers(ctx)
		}
	}
	if err == nil {
		err = r.files.Finish()
	}
	if err != nil {
		fmt.Fprintln(r.log, "error:", err)
		return errors.Join(refusal("start"), r.undo(back))
	}
	// The disks open like at every boot; a missing one does not undo this.
	if c.Summary.Pool && !c.Summary.KeepPool {
		if _, e := r.run(back, systemctl, "--no-block", "start", poolUnit); e != nil {
			fmt.Fprintln(r.log, "error:", e)
		}
	}
	r.forget()
	return nil
}

// forget drops what describes the state before. The overview then asks for a
// new download, because this device differs from the one in the file.
func (r *restorer) forget() {
	_ = r.files.Discard()
	for _, name := range []string{"downloaded.json", "asked.json", configbackup.StatusFile, configbackup.PackageFile} {
		_ = os.Remove(filepath.Join(r.dir, name))
	}
}

// settings lets the boot units take over name, time and firewall.
func (r *restorer) settings(ctx context.Context) {
	for _, unit := range []string{"urbackupos-host-restore.service", "urbackupos-firewall-restore.service"} {
		if _, err := r.run(ctx, systemctl, "restart", unit); err != nil {
			fmt.Fprintln(r.log, "error:", err)
		}
	}
}

// answers waits until the console works with the new state.
func (r *restorer) answers(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, r.start)
	defer cancel()
	for {
		err := r.probe(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("server does not answer: %w", err)
		case <-time.After(r.pause):
		}
	}
}

func (r *restorer) undo(ctx context.Context) error {
	_, stopErr := r.run(ctx, systemctl, "stop", serverUnit)
	err := errors.Join(stopErr, r.files.Undo())
	if err == nil {
		err = r.files.Discard()
	}
	r.settings(ctx)
	_, startErr := r.run(ctx, systemctl, "start", serverUnit)
	return errors.Join(err, startErr)
}

// settle runs at boot before anything uses /srv/ubos: a power cut in the
// middle of a restore brings the earlier state back.
func (r *restorer) settle() error {
	j, err := r.files.Journal()
	if err != nil {
		return err
	}
	var st configbackup.RestoreStatus
	data, readErr := spool.Read(filepath.Join(r.dir, configbackup.RestoreStatusFile), 64<<10)
	known := readErr == nil && strictjson.Decode(data, &st) == nil && st.State == configbackup.Working
	if j.Open() {
		if err = r.files.Undo(); err != nil {
			return err
		}
		st, known = configbackup.RestoreStatus{Action: configbackup.ActionApply, Actor: j.Actor, Asked: j.Asked, Content: j.Content}, true
	} else if known && st.Action == configbackup.ActionApply && j != nil && j.Asked.Equal(st.Asked) {
		st.State = configbackup.Done
		r.forget()
		return r.report(&st)
	}
	// An unpacked file holds every key; it does not outlive a restart.
	err = r.files.Discard()
	if e := os.Remove(r.work("checked.json")); e != nil && !errors.Is(e, fs.ErrNotExist) {
		err = errors.Join(err, e)
	}
	if known {
		st.State, st.Reason, st.Summary = configbackup.Failed, "interrupted", nil
		err = errors.Join(err, r.report(&st))
	}
	return err
}
