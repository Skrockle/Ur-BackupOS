package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/slotimage"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/testsupport"
)

func TestSmallPackageOfAPublishedVersion(t *testing.T) {
	dir := testsupport.TempDir(t)
	p := func(name string) string { return filepath.Join(dir, name) }
	call := func(args ...string) error { return run(t.Context(), args, io.Discard) }
	if err := os.WriteFile(p("pass"), []byte("a long test passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := call("init", "--out", p("keys"), "--passphrase-file", p("pass")); err != nil {
		t.Fatal(err)
	}
	d := strings.Repeat("ab", 32)
	complete := func(name string, version, minimum int64, tool string) {
		t.Helper()
		slot := p("slot-" + name)
		for _, sub := range []string{"usr", "etc"} {
			if err := os.MkdirAll(filepath.Join(slot, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for file, data := range map[string]string{"etc/fstab": "", "etc/machine-id": "", "usr/kept": strings.Repeat("kept ", 1000), "usr/tool": tool} {
			if err := os.WriteFile(filepath.Join(slot, file), []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Mkdir(p(name), 0o700); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(p(name + "/slot.tar.gz"))
		if err != nil {
			t.Fatal(err)
		}
		digest, size, err := slotimage.Pack(t.Context(), slot, f)
		if err != nil || f.Close() != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(sysupdate.Release{Schema: 1, Product: "urbackupos-appliance", Version: version, Name: name, Commit: d[:40], MinimumVersion: minimum, StateSchema: 9, Restic: d, RustFS: d, Manifest: digest, Unpacked: size})
		if err = os.WriteFile(p(name+"/release.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	complete("1.0.1", 1, 1, "old")
	complete("1.0.2", 2, 1, "new")
	complete("1.0.3", 3, 2, "newer")
	sign := func(release, out string) {
		t.Helper()
		if err := call("sign", "--keys", p("keys"), "--release", p(release), "--out", p(out), "--passphrase-file", p("pass")); err != nil {
			t.Fatal(err)
		}
	}
	sign("1.0.1", "old.ubos")
	delta := func(release, pkg, out string) error {
		return call("delta", "--root", p("keys/appliance-root.json"), "--package", p(pkg), "--release", p(release), "--out", p(out))
	}
	if err := delta("1.0.2", "old.ubos", "small"); err != nil {
		t.Fatal(err)
	}
	sign("small", "small.ubos")
	if err := call("verify", "--root", p("keys/appliance-root.json"), "--package", p("small.ubos"), "--out", p("parts")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p("parts/ur-backupos-1.0.2-from-1.0.1.parts.json")); err != nil {
		t.Fatal(err)
	}
	root, _ := os.ReadFile(p("keys/appliance-root.json"))
	f, err := os.Open(p("small.ubos"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pkg, err := sysupdate.Open(f, root, time.Now())
	if err != nil || pkg.Release.Base == nil || pkg.Release.Base.Name != "1.0.1" {
		t.Fatal(err)
	}
	target := p("target")
	if err = os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err = slotimage.Unpack(t.Context(), pkg.Slot(), target, p("slot-1.0.1"), pkg.Release.Manifest, pkg.Release.Unpacked); err != nil {
		t.Fatal(err)
	}
	if err = pkg.Finish(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(target, "usr/tool")); string(got) != "new" {
		t.Fatal(string(got))
	}
	for out, args := range map[string][2]string{"too old": {"1.0.3", "old.ubos"}, "same": {"1.0.1", "old.ubos"}, "on a small one": {"1.0.3", "small.ubos"}, "small twice": {"small", "old.ubos"}} {
		if delta(args[0], args[1], out) == nil {
			t.Error("accepted", out)
		}
	}

	// Development builds have their own key and may build on anything; a stable
	// version never builds on them.
	complete("0.9.2", 20000, 1, "stable")
	complete("0.9.3-dev.1", 20001, 1, "first build")
	complete("0.9.3-dev.2", 20002, 1, "second build")
	complete("0.9.3", 30000, 1, "next")
	if err := call("init", "--out", p("dev-keys"), "--passphrase-file", p("pass")); err != nil {
		t.Fatal(err)
	}
	devSign := func(release, out string, more ...string) error {
		return call(append([]string{"sign", "--keys", p("dev-keys"), "--release", p(release), "--out", p(out), "--passphrase-file", p("pass")}, more...)...)
	}
	devDelta := func(release, out string) error {
		return call("delta", "--root", p("keys/appliance-root.json"), "--dev-root", p("dev-keys/appliance-root.json"), "--package", p("dev1.ubos"), "--release", p(release), "--out", p(out))
	}
	if devSign("0.9.3-dev.1", "wrong") == nil || devSign("0.9.3", "wrong", "--dev") == nil {
		t.Fatal("signed for the other channel")
	}
	if err := devSign("0.9.3-dev.1", "dev1.ubos", "--dev"); err != nil {
		t.Fatal(err)
	}
	if call("verify", "--root", p("dev-keys/appliance-root.json"), "--package", p("dev1.ubos")) == nil {
		t.Fatal("verified as stable")
	}
	if err := call("verify", "--dev", "--root", p("dev-keys/appliance-root.json"), "--package", p("dev1.ubos")); err != nil {
		t.Fatal(err)
	}
	if delta("0.9.3-dev.2", "dev1.ubos", "untrusted") == nil {
		t.Fatal("base of the other channel without its root")
	}
	if err := devDelta("0.9.3-dev.2", "dev-small"); err != nil {
		t.Fatal(err)
	}
	if err := devSign("dev-small", "dev2.ubos", "--dev"); err != nil {
		t.Fatal(err)
	}
	if err := devDelta("0.9.3", "stable-small"); err == nil || !strings.Contains(err.Error(), "never builds on a development build") {
		t.Fatal("stable on a development build", err)
	}
	sign("0.9.2", "stable.ubos")
	if err := delta("0.9.3-dev.1", "stable.ubos", "dev-on-stable"); err != nil {
		t.Fatal(err)
	}
	if err := call("number", "--release", "../../deploy/appliance/release.json", "--build", "3", "--out", p("numbered.json")); err != nil {
		t.Fatal(err)
	}
	if call("number", "--release", p("numbered.json"), "--build", "3", "--out", p("twice.json")) == nil {
		t.Fatal("a build of a build")
	}
}
