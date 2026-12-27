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
	"syscall"
	"testing"
	"time"

	"filippo.io/age"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/spool"
)

type restoreLab struct {
	*restorer
	t       *testing.T
	key     string
	now     time.Time
	calls   []string
	answer  string
	active  string // a busy unit
	fail    string // a call that fails
	probed  error
	keepOut bool
	copy    string // a stored copy instead of the uploaded file
}

const oldCredentials = "RUSTFS_ACCESS_KEY=old\n"

// newRestoreLab has a device with its own state and an uploaded file of
// another one.
func newRestoreLab(t *testing.T) *restoreLab {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	lab := &restoreLab{t: t, key: id.String(), now: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC), answer: `{"computers":2,"accounts":["justus"],"last_backup":1798000000,"address":"192.0.2.9"}`}
	l := layout{filepath.Join(root, "ubos"), filepath.Join(root, "ubos/config"), filepath.Join(root, "spool"), t.TempDir()}
	source := filepath.Join(root, "source")
	for file, content := range map[string]string{"server/server.json": `{"web_listen":"192.0.2.9:443"}`, "server/vault-key/identity.txt": "v", "rescue/recipient.txt": id.Recipient().String() + "\n", "rescue/ubos-pool-bundle-20261220-120000.age": "b", "snap/state.db": "old", "pool/pool.json": "{}", "keys/ubos-s0.key": "old", "rustfs/credentials.env": oldCredentials, "rustfs-ca.pem": "old", "system/host.json": "old"} {
		write(t, filepath.Join(source, file), content)
	}
	for file, content := range map[string]string{"server/server.json": `{"web_listen":"192.0.2.10:443"}`, "server/state/state.db": "new", "system/host.json": "new", "rescue/recipient.txt": "new", "config/downloaded.json": "{}"} {
		write(t, filepath.Join(l.root, file), content)
	}
	var file bytes.Buffer
	if _, err = configbackup.Create(&file, id.Recipient().String(), source, filepath.Join(source, "snap"), configbackup.Info{Created: lab.now.Add(-time.Hour), Name: "nas", Version: "0.9.0"}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(l.dir, configbackup.UploadFile), file.String())
	write(t, filepath.Join(l.spool, "keep"), "")
	lab.restorer = &restorer{layout: l, key: filepath.Join(root, "run/key"), files: configbackup.Replacement{Root: l.root}, uid: os.Getuid(), gid: os.Getgid(), clock: func() time.Time { return lab.now }, log: io.Discard, pause: time.Millisecond}
	lab.run = func(_ context.Context, _ string, args ...string) (string, error) {
		if args[0] == "is-active" {
			if args[1] == lab.active {
				return "activating\n", nil
			}
			return "inactive\n", errors.New("exit status 3")
		}
		return "", lab.call(strings.Join(args, " "))
	}
	lab.server = func(_ context.Context, args ...string) (string, error) {
		return lab.answer, lab.call(strings.Join(args[:2], " "))
	}
	lab.probe = func(context.Context) error { return lab.probed }
	return lab
}

func (l *restoreLab) call(name string) error {
	l.calls = append(l.calls, name)
	if name == l.fail {
		return errors.New("failed")
	}
	return nil
}

func (l *restoreLab) ask(action, content string) configbackup.RestoreStatus {
	l.t.Helper()
	l.now = l.now.Add(time.Second)
	req := configbackup.RestoreRequest{Action: action, Actor: "admin", At: l.now, Content: content, Copy: l.copy}
	if err := spool.Write(filepath.Join(l.spool, configbackup.RestoreRequestFile), req, 0o600); err != nil {
		l.t.Fatal(err)
	}
	if action == configbackup.ActionCheck {
		write(l.t, l.restorer.key, " "+strings.ToLower(l.key)+"\n")
	}
	err := l.handle(context.Background())
	st := l.status()
	// A refusal that the page explains is no failed unit.
	explained := st.State == configbackup.Failed && slices.Contains([]string{"key", "newer", "pool", "nopool", "copy", "request"}, st.Reason)
	busy := st.State == configbackup.Failed && st.Reason == "busy" // an open restore is a failure, a running task is not
	if !busy && (err == nil) != (st.State == configbackup.Done || explained) || !st.Asked.Equal(req.At) || st.Actor != "admin" {
		l.t.Fatalf("%v %+v", err, st)
	}
	if _, err := os.Lstat(l.restorer.key); !os.IsNotExist(err) {
		l.t.Fatal("key left in memory")
	}
	return st
}

func (l *restoreLab) status() (st configbackup.RestoreStatus) {
	l.t.Helper()
	data, err := os.ReadFile(filepath.Join(l.dir, configbackup.RestoreStatusFile))
	if err != nil || json.Unmarshal(data, &st) != nil {
		l.t.Fatal(err)
	}
	return st
}

func (l *restoreLab) has(name string) string {
	data, err := os.ReadFile(filepath.Join(l.root, name))
	if err != nil {
		return ""
	}
	return string(data)
}

func (l *restoreLab) untouched() {
	l.t.Helper()
	if l.has("server/state/state.db") != "new" || l.has("system/host.json") != "new" || l.has("rescue/recipient.txt") != "new" || l.has("pool/pool.json") != "" {
		l.t.Fatal("device changed")
	}
	if _, err := os.Lstat(l.files.Incoming()); !os.IsNotExist(err) {
		l.t.Fatal("unpacked keys left behind")
	}
}

func TestRestoreIsCheckedThenApplied(t *testing.T) {
	l := newRestoreLab(t)
	st := l.ask(configbackup.ActionCheck, "")
	if s := st.Summary; s == nil || s.Info.Name != "nas" || !s.Pool || s.KeepPool || s.Computers != 2 || !s.Moved || s.Address != "192.0.2.9" {
		t.Fatalf("%+v", st)
	}
	if l.has("server/state/state.db") != "new" || !slices.Equal(l.calls, []string{"config-restore check"}) {
		t.Fatal("check changed the device", l.calls)
	}
	if other := l.ask(configbackup.ActionApply, strings.Repeat("0", 64)); other.Reason != "request" {
		t.Fatalf("other file applied: %+v", other)
	}
	l.calls = nil
	if st = l.ask(configbackup.ActionApply, st.Content); st.State != configbackup.Done {
		t.Fatalf("%+v", st)
	}
	want := []string{"stop " + serverUnit, "config-restore finish", "restart urbackupos-host-restore.service", "restart urbackupos-firewall-restore.service", "start " + serverUnit, "--no-block start " + poolUnit}
	if !slices.Equal(l.calls, want) {
		t.Fatal(l.calls)
	}
	if l.has("server/state/state.db") != "old" || l.has("keys/ubos-s0.key") != "old" || l.has("config/downloaded.json") != "" {
		t.Fatal("not replaced")
	}
	if again := l.ask(configbackup.ActionApply, st.Content); again.Reason != "request" {
		t.Fatal("applied twice")
	}
}

func TestRestoreRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		change func(l *restoreLab)
		reason string
	}{
		"key":     {func(l *restoreLab) { id, _ := age.GenerateX25519Identity(); l.key = id.String() }, "key"},
		"damaged": {func(l *restoreLab) { write(l.t, filepath.Join(l.dir, configbackup.UploadFile), "x") }, "content"},
		"linked": {func(l *restoreLab) {
			path := filepath.Join(l.dir, configbackup.UploadFile)
			os.Rename(path, path+".real")
			os.Symlink(path+".real", path)
		}, "content"},
		"newer":      {func(l *restoreLab) { l.answer = `{"reason":"newer"}` }, "newer"},
		"other pool": {func(l *restoreLab) { write(l.t, filepath.Join(l.root, "pool/pool.json"), "") }, "pool"},
		"foreign pool": {func(l *restoreLab) {
			write(l.t, filepath.Join(l.root, "pool/pool.json"), "")
			write(l.t, filepath.Join(l.root, "rustfs/credentials.env"), "RUSTFS_ACCESS_KEY=new\n")
		}, "pool"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newRestoreLab(t)
			c.change(l)
			if st := l.ask(configbackup.ActionCheck, ""); st.Reason != c.reason || st.Summary != nil {
				t.Fatalf("%+v", st)
			}
			l.untouched()
		})
	}
}

func TestRestoreKeepsThePoolItAlreadyRuns(t *testing.T) {
	l := newRestoreLab(t)
	write(t, filepath.Join(l.root, "pool/pool.json"), "running")
	write(t, filepath.Join(l.root, "keys/ubos-s0.key"), "rebuilt")
	write(t, filepath.Join(l.root, "rustfs/credentials.env"), oldCredentials)
	st := l.ask(configbackup.ActionCheck, "")
	if st.Summary == nil || !st.Summary.KeepPool {
		t.Fatalf("%+v", st)
	}
	if st = l.ask(configbackup.ActionApply, st.Content); st.State != configbackup.Done {
		t.Fatalf("%+v", st)
	}
	if l.has("server/state/state.db") != "old" || l.has("pool/pool.json") != "running" || l.has("keys/ubos-s0.key") != "rebuilt" || slices.Contains(l.calls, "--no-block start "+poolUnit) {
		t.Fatal("pool replaced", l.calls)
	}
}

func TestFailedRestoreGoesBack(t *testing.T) {
	for name, c := range map[string]struct {
		change func(l *restoreLab)
		reason string
	}{
		"busy":      {func(l *restoreLab) { l.active = "urbackupos-pool.service" }, "busy"},
		"stop":      {func(l *restoreLab) { l.fail = "stop " + serverUnit }, "content"},
		"plans":     {func(l *restoreLab) { l.fail = "config-restore finish" }, "start"},
		"no answer": {func(l *restoreLab) { l.probed = errors.New("refused") }, "start"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newRestoreLab(t)
			st := l.ask(configbackup.ActionCheck, "")
			c.change(l)
			l.start = 20 * time.Millisecond
			l.calls = nil
			if st = l.ask(configbackup.ActionApply, st.Content); st.Reason != c.reason {
				t.Fatalf("%+v", st)
			}
			if l.has("server/state/state.db") != "new" || l.has("pool/pool.json") != "" {
				t.Fatal("not back")
			}
			if c.reason == "start" && l.calls[len(l.calls)-1] != "start "+serverUnit {
				t.Fatal("server not started again", l.calls)
			}
		})
	}
}

func TestSettleAfterPowerCut(t *testing.T) {
	l := newRestoreLab(t)
	if err := l.settle(); err != nil {
		t.Fatal("ordinary boot:", err)
	}
	st := l.ask(configbackup.ActionCheck, "")
	asked := l.now.Add(time.Second)
	if err := l.files.Swap(configbackup.Items(*st.Summary), l.now, "admin", st.Content, asked); err != nil {
		t.Fatal(err)
	}
	if busy := l.ask(configbackup.ActionDiscard, ""); busy.Reason != "busy" {
		t.Fatalf("%+v", busy)
	}
	if err := l.settle(); err != nil {
		t.Fatal(err)
	}
	l.untouched()
	if st = l.status(); st.State != configbackup.Failed || st.Reason != "interrupted" || st.Action != configbackup.ActionApply || !st.Asked.Equal(asked) {
		t.Fatalf("%+v", st)
	}
}

func TestSettleKeepsAFinishedRestore(t *testing.T) {
	l := newRestoreLab(t)
	st := l.ask(configbackup.ActionCheck, "")
	asked := l.now
	if err := errors.Join(l.files.Swap(configbackup.Items(*st.Summary), l.now, "admin", st.Content, asked), l.files.Finish()); err != nil {
		t.Fatal(err)
	}
	if err := l.report(&configbackup.RestoreStatus{Action: configbackup.ActionApply, Actor: "admin", State: configbackup.Working, Asked: asked}); err != nil {
		t.Fatal(err)
	}
	if err := l.settle(); err != nil || l.status().State != configbackup.Done || l.has("server/state/state.db") != "old" {
		t.Fatal(err, l.status())
	}
}

func TestAnswerIsReadableUnderAPrivateUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	l := newRestoreLab(t)
	l.ask(configbackup.ActionCheck, "")
	info, err := os.Stat(filepath.Join(l.dir, configbackup.RestoreStatusFile))
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatal(info.Mode(), err)
	}
	if info, err = os.Stat(l.work("checked.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode(), err)
	}
}

func TestDiscard(t *testing.T) {
	l := newRestoreLab(t)
	st := l.ask(configbackup.ActionCheck, "")
	l.ask(configbackup.ActionDiscard, "")
	l.untouched()
	if late := l.ask(configbackup.ActionApply, st.Content); late.Reason != "request" {
		t.Fatalf("%+v", late)
	}
}

// Renaming works only inside one mount, so the unit gets the service area as a
// whole; and a boot must go back before anything reads the state.
func TestUnits(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile("../../deploy/appliance/systemd/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if s := read("urbackupos-config-restore.path"); !strings.Contains(s, "PathChanged="+configbackup.Spool+"/"+configbackup.RestoreRequestFile+"\n") {
		t.Error("request not watched")
	}
	if s := read("urbackupos-config-copy.path"); !strings.Contains(s, "PathChanged="+configbackup.Spool+"/"+configbackup.CopyRequestFile+"\n") {
		t.Error("copy request not watched")
	}
	if s := read("urbackupos-config-copy.service"); !strings.Contains(s, " copy\n") || !strings.Contains(s, "\nReadWritePaths="+configbackup.Directory+"\n") || !strings.Contains(s, "\nIPAddressDeny=any\nIPAddressAllow=127.0.0.1\n") {
		t.Error("copy unit")
	}
	if s := read(ownRestoreUnit); !strings.Contains(s, "\nReadWritePaths=/srv/ubos "+configbackup.KeyDirectory+"\n") || !strings.Contains(s, " restore\n") {
		t.Error("restore unit")
	}
	settle := read("urbackupos-config-settle.service")
	for _, unit := range []string{serverUnit, poolUnit, "rustfs.service", "urbackupos-setup.service", "urbackupos-sysupdate-boot.service", "urbackupos-directories.service", "urbackupos-host-restore.service", "urbackupos-firewall-restore.service", "urbackupos-network-restore.service"} {
		if !strings.Contains(settle, " "+unit) {
			t.Error("settle does not run before", unit)
		}
	}
	image, err := os.ReadFile("../../scripts/image/build-image.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range []string{"urbackupos-config-copy.path", "urbackupos-config-restore.path", "urbackupos-config-settle.service"} {
		if !strings.Contains(string(image), " "+unit+" ") {
			t.Error("not enabled:", unit)
		}
	}
}
