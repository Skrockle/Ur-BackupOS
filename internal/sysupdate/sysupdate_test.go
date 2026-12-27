package sysupdate

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	now  = time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	slot = bytes.Repeat([]byte("slot archive "), 5000)
)

func release() Release {
	d := strings.Repeat("ab", 32)
	return Release{Schema: 1, Product: product, Version: 5, Name: "1.0.5", Commit: strings.Repeat("c", 40), MinimumVersion: 3, StateSchema: 23, Restic: d, RustFS: d, Manifest: d, Unpacked: 1000}
}

func trust(t *testing.T) Trust {
	t.Helper()
	out, err := NewTrust(now)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func build(t *testing.T, roots [][]byte, tr Trust) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := Build(&out, roots, tr.ReleaseKey, release(), bytes.NewReader(slot), now); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestPackage(t *testing.T) {
	tr := trust(t)
	p, err := Open(bytes.NewReader(build(t, [][]byte{tr.Root}, tr)), tr.Root, now.Add(100*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(p.Slot())
	if err != nil || !bytes.Equal(got, slot) || !reflect.DeepEqual(p.Release, release()) || !bytes.Equal(p.Root, tr.Root) {
		t.Fatal(err, p.Release)
	}
	if err = p.Finish(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRefuses(t *testing.T) {
	tr, other := trust(t), trust(t)
	good := build(t, [][]byte{tr.Root}, tr)
	open := func(data, root []byte, at time.Time) error {
		p, err := Open(bytes.NewReader(data), root, at)
		if err == nil {
			err = p.Finish()
		}
		return err
	}
	if err := open(good, other.Root, now); !errors.Is(err, ErrSignature) {
		t.Error("foreign key:", err)
	}
	if err := open(good, nil, now); !errors.Is(err, ErrNoTrust) {
		t.Error("no trust:", err)
	}
	if err := open(good, tr.Root, now.Add(packageLifetime+time.Hour)); !errors.Is(err, ErrExpired) {
		t.Error("expired:", err)
	}
	damaged := bytes.Replace(good, []byte("slot archive slot"), []byte("slot archive sloT"), 1)
	if err := open(damaged, tr.Root, now); !errors.Is(err, ErrPackage) {
		t.Error("damaged slot:", err)
	}
	if err := open(bytes.Replace(good, []byte(`"version":5,"name"`), []byte(`"version":9,"name"`), 1), tr.Root, now); err == nil {
		t.Error("changed release accepted")
	}
	for _, n := range []int{0, 100, 3000, len(good) / 2} {
		if open(good[:n], tr.Root, now) == nil {
			t.Error("truncated package accepted", n)
		}
	}
}

func TestReplacedReleaseKey(t *testing.T) {
	old := trust(t)
	next, err := ReplaceReleaseKey(old.Root, old.RootKey, now)
	if err != nil {
		t.Fatal(err)
	}
	chain := [][]byte{old.Root, next.Root}
	p, err := Open(bytes.NewReader(build(t, chain, next)), old.Root, now)
	if err != nil {
		t.Fatal("system with the old root:", err)
	}
	stored, err := NewestRoot(old.Root, p.Root)
	if err != nil || !bytes.Equal(stored, next.Root) {
		t.Fatal("new root not kept", err)
	}
	if _, err = Open(bytes.NewReader(build(t, [][]byte{old.Root}, old)), stored, now); !errors.Is(err, ErrSignature) {
		t.Fatal("package of the replaced key:", err)
	}
	// Two steps at once need the whole chain.
	third, err := ReplaceReleaseKey(next.Root, old.RootKey, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Open(bytes.NewReader(build(t, [][]byte{old.Root, third.Root}, third)), old.Root, now); !errors.Is(err, ErrSignature) {
		t.Fatal("gap in the chain:", err)
	}
	if _, err = Open(bytes.NewReader(build(t, append(chain, third.Root), third)), old.Root, now); err != nil {
		t.Fatal(err)
	}
	if _, err = ReplaceReleaseKey(old.Root, old.ReleaseKey, now); err == nil {
		t.Fatal("release key replaced itself")
	}
	if Build(io.Discard, chain, old.ReleaseKey, release(), bytes.NewReader(slot), now) == nil {
		t.Fatal("signed with the replaced key")
	}
	if _, err = NewestRoot(nil, next.Root); !errors.Is(err, ErrNoTrust) {
		t.Fatal("system without a shipped root:", err)
	}
}

func TestAccept(t *testing.T) {
	r := release()
	fits := Installed{Version: 4, StateSchema: 22, Restic: r.Restic, RustFS: r.RustFS, Engines: []string{r.Restic}}
	if err := r.Accept(fits); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[error]func(*Installed){
		ErrNotNewer: func(i *Installed) { i.Version = 5 },
		ErrTooOld:   func(i *Installed) { i.Version = 2 },
		ErrSchema:   func(i *Installed) { i.StateSchema = 24 },
		ErrRestic:   func(i *Installed) { i.Restic = strings.Repeat("0", 64) },
		ErrRustFS:   func(i *Installed) { i.RustFS = strings.Repeat("0", 64) },
	} {
		have := fits
		change(&have)
		if err := r.Accept(have); !errors.Is(err, want) {
			t.Errorf("%v, want %v", err, want)
		}
	}
}

func TestAcceptKnowsEveryEngineInUse(t *testing.T) {
	r, older, foreign := release(), strings.Repeat("1", 64), strings.Repeat("2", 64)
	r.ResticFrom = []string{older}
	if !r.valid() {
		t.Fatal("list refused")
	}
	for i, c := range []struct {
		installed string
		plans     []string
		want      error
	}{{older, nil, nil}, {older, []string{older, r.Restic}, nil}, {r.Restic, []string{older}, nil}, {foreign, nil, ErrRestic}, {older, []string{foreign}, ErrRestic}} {
		have := Installed{Version: 4, StateSchema: 22, Restic: c.installed, RustFS: r.RustFS, Engines: c.plans}
		if err := r.Accept(have); !errors.Is(err, c.want) {
			t.Error(i, err)
		}
	}
	for _, list := range [][]string{{r.Restic}, {"x"}, slices.Repeat([]string{older}, 9)} {
		if r.ResticFrom = list; r.valid() {
			t.Error("accepted", list)
		}
	}
}

func TestEnginesInUse(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "binding.json")
	record := func(digit string) []byte {
		return []byte(`{"engine_version":"1","engine_digest":"` + strings.Repeat(digit, 64) + `","format":1}`)
	}
	if err := os.WriteFile(outside, record("9"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"a": record("1"), "b": record("1"), "c": record("2"), "d": []byte("{"), "e": nil} {
		config := filepath.Join(dir, name, "restore-runtime/config")
		if err := os.MkdirAll(config, 0o700); err != nil {
			t.Fatal(err)
		}
		var err error
		if content == nil {
			err = os.Symlink(outside, filepath.Join(config, "binding.json"))
		} else {
			err = os.WriteFile(filepath.Join(config, "binding.json"), content, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := EnginesInUse(dir)
	if err != nil || !slices.Equal(got, []string{strings.Repeat("1", 64), strings.Repeat("2", 64)}) {
		t.Fatal(got, err)
	}
	if got, err = EnginesInUse(filepath.Join(dir, "none")); err != nil || got != nil {
		t.Fatal(got, err)
	}
}
