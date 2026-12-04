package storageprov

import (
	"context"
	"fmt"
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
	dest := filepath.Join(t.TempDir(), "rescue")
	if _, err := ExtractBundle(out, id.String(), dest); err == nil {
		t.Fatal("tampered bundle extracted")
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("partial extraction left behind")
	}
}

func TestBundleHoldsEightRealSizedHeaders(t *testing.T) {
	if testing.Short() {
		t.Skip("moves 128 MiB")
	}
	id, _ := age.GenerateX25519Identity()
	keyDir := t.TempDir()
	f := &fake{headerSize: 16 << 20}
	var ts []Target
	for i := 0; i < 8; i++ {
		slot, serial := fmt.Sprintf("s%d", i), fmt.Sprintf("BIG%05d", i)
		f.devices = append(f.devices, Device{Name: "vd" + slot, Type: "disk", Size: 20 << 30, Serial: serial, FSType: "crypto_LUKS", UUID: fmt.Sprintf("aaaaaaaa-1111-2222-3333-%012d", i)})
		ts = append(ts, Target{Slot: slot, Serial: serial})
		if err := os.WriteFile(filepath.Join(keyDir, "ubos-"+slot+".key"), []byte("k"+slot), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "big.age")
	if _, err := CreateBundle(context.Background(), f, ts, keyDir, id.Recipient().String(), out); err != nil {
		t.Fatal(err)
	}
	m, _, err := OpenBundle(out, id.String())
	if err != nil || len(m.Slots) != 8 {
		t.Fatalf("%v", err)
	}
	if entries, _ := os.ReadDir(keyDir); len(entries) != 8 {
		t.Fatalf("temporary files left in key dir: %d entries", len(entries))
	}
}

func TestBundleCreationFailureLeavesNoOutput(t *testing.T) {
	f, keyDir, out, id := bundleFixture(t)
	if err := os.Remove(filepath.Join(keyDir, "ubos-s1.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateBundle(context.Background(), f, targets, keyDir, id.Recipient().String(), out); err == nil {
		t.Fatal("missing key accepted")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("partial bundle left behind")
	}
}

func TestBundleRefusesDuplicateSerialAndOversize(t *testing.T) {
	f, keyDir, out, id := bundleFixture(t)
	dup := []Target{{Slot: "s0", Serial: "LAB0001"}, {Slot: "s1", Serial: "LAB0001"}}
	if _, err := CreateBundle(context.Background(), f, dup, keyDir, id.Recipient().String(), out); err == nil {
		t.Fatal("duplicate serial accepted")
	}
	// 17 slots of 16 MiB cannot be verified again, so they must not be written.
	big := &fake{headerSize: 16 << 20}
	var ts []Target
	for i := 0; i < 17; i++ {
		slot, serial := fmt.Sprintf("s%d", i), fmt.Sprintf("OVR%05d", i)
		big.devices = append(big.devices, Device{Name: "vd" + slot, Type: "disk", Size: 20 << 30, Serial: serial, FSType: "crypto_LUKS", UUID: fmt.Sprintf("aaaaaaaa-1111-2222-3333-%012d", i)})
		ts = append(ts, Target{Slot: slot, Serial: serial})
		if err := os.WriteFile(filepath.Join(keyDir, "ubos-"+slot+".key"), []byte("k"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if testing.Short() {
		return
	}
	if _, err := CreateBundle(context.Background(), big, ts, keyDir, id.Recipient().String(), out); err == nil || !strings.Contains(err.Error(), "exceed") {
		t.Fatalf("oversize accepted: %v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("oversize bundle left behind")
	}
}
