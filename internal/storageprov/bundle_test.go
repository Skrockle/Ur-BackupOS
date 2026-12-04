package storageprov

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

func bundleFixture(t *testing.T) (*fake, string, string, *age.X25519Identity) {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	keyDir := t.TempDir()
	d := disks()
	d[1].FSType, d[1].UUID = "crypto_LUKS", "aaaaaaaa-1111-2222-3333-444444444444"
	for slot, k := range map[string]string{"s0": "key-zero", "s1": "key-one"} {
		if err := os.WriteFile(filepath.Join(keyDir, "ubos-"+slot+".key"), []byte(k), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &fake{devices: d}, keyDir, filepath.Join(t.TempDir(), "bundle.age"), id
}

func TestBundleRoundTripAndExtract(t *testing.T) {
	f, keyDir, out, id := bundleFixture(t)
	m, err := CreateBundle(context.Background(), f, targets, keyDir, id.Recipient().String(), out)
	if err != nil || len(m.Slots) != 2 || m.Cryptsetup != "cryptsetup 2.8.1" {
		t.Fatalf("%v %+v", err, m)
	}
	raw, _ := os.ReadFile(out)
	if strings.Contains(string(raw), "key-zero") || strings.Contains(string(raw), "header-of") {
		t.Fatal("bundle is not encrypted")
	}
	if info, _ := os.Stat(out); info.Mode().Perm() != 0o600 {
		t.Fatal("mode")
	}
	dest := filepath.Join(t.TempDir(), "rescue")
	if _, err := ExtractBundle(out, id.String(), dest); err != nil {
		t.Fatal(err)
	}
	k, _ := os.ReadFile(filepath.Join(dest, "s1.key"))
	h, _ := os.ReadFile(filepath.Join(dest, "s0.luksheader"))
	if string(k) != "key-one" || string(h) != "header-of-/dev/vdb" {
		t.Fatalf("%q %q", k, h)
	}
	other, _ := age.GenerateX25519Identity()
	if _, _, err := OpenBundle(out, other.String()); err == nil {
		t.Fatal("foreign identity accepted")
	}
	if _, err := ExtractBundle(out, id.String(), dest); err == nil {
		t.Fatal("existing destination accepted")
	}
}

func TestBundleRefusals(t *testing.T) {
	f, keyDir, out, id := bundleFixture(t)
	rec := id.Recipient().String()
	cases := map[string]func() error{
		"bad recipient": func() error { _, e := CreateBundle(context.Background(), f, targets, keyDir, "age1xxx", out); return e },
		"relative out":  func() error { _, e := CreateBundle(context.Background(), f, targets, keyDir, rec, "b.age"); return e },
		"missing key": func() error {
			_, e := CreateBundle(context.Background(), f, targets, t.TempDir(), rec, out)
			return e
		},
		"not luks": func() error {
			f.devices[1].FSType = ""
			defer func() { f.devices[1].FSType = "crypto_LUKS" }()
			_, e := CreateBundle(context.Background(), f, targets, keyDir, rec, out)
			return e
		},
	}
	for name, fn := range cases {
		if fn() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("output written despite refusals")
	}
}

func TestBundleDetectsTampering(t *testing.T) {
	f, keyDir, out, id := bundleFixture(t)
	if _, err := CreateBundle(context.Background(), f, targets[:1], keyDir, id.Recipient().String(), out); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	raw[len(raw)-3] ^= 0xff
	if err := os.WriteFile(out, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenBundle(out, id.String()); err == nil {
		t.Fatal("tampered bundle accepted")
	}
}
