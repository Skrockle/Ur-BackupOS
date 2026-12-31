package configbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
)

var launcher = []byte("launcher")

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func put(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func appliance(t *testing.T) (root, snapshot string, kept map[string]string) {
	t.Helper()
	root, snapshot = t.TempDir(), t.TempDir()
	kept = map[string]string{
		"server/server.json":                                         "{}",
		"server/vault-key/identity.txt":                              "vault",
		"server/update-source/settings.json":                         `{"format":1}`,
		"server/notify/settings.json":                                `{"format":1}`,
		"server/session/settings.json":                               `{"format":1}`,
		"server/web-tls-20261227/server.pem":                         "cert",
		"server/plans/pc-1/plan/plan.json":                           `{"launcher_sha256":"` + sum(launcher) + `"}`,
		"server/plans/pc-1/plan/.complete":                           "x",
		"server/plans/pc-1/registry/registry.json":                   "{}",
		"server/plan-runtime/tools/" + launcherStart + sum(launcher): string(launcher),
		"system/network.json":                                        "{}",
		"rustfs/credentials.env":                                     "secret",
		"rustfs/tls/rustfs_key.pem":                                  "key",
		"rustfs-ca.pem":                                              "ca",
		"pool/pool.json":                                             "{}",
		"keys/ubos-s0.key":                                           "disk key 0",
		"rescue/recipient.txt":                                       "age1",
		"rescue/ubos-pool-bundle-20261227-100000.age":                "new bundle",
	}
	put(t, root, kept)
	put(t, root, map[string]string{
		"server/state/state.db":                                                "live database",
		"server/update-source/found.json":                                      "{}",
		"server/notify/state.json":                                             "{}",
		"server/plans/pc-1/restore-target/box/file":                            "restored data",
		"server/plans/pc-1/restore-runtime/x/y":                                "x",
		"server/plans/.incomplete-pc-2-1/plan/plan.json":                       "x",
		"server/plan-runtime/tools/restic-" + sum(launcher):                    "restic",
		"server/plan-runtime/tools/" + launcherStart + strings.Repeat("0", 64): "old launcher",
		"system/update/root.json":                                              "trust",
		"keys/.bundle-1/hdr-s0":                                                "header",
		"rescue/ubos-pool-bundle-20261220-100000.age":                          "old bundle",
		"journal/x/system.journal":                                             "log",
		"update/package.ubos":                                                  "package",
		"config/backup.age":                                                    "earlier file",
	})
	put(t, snapshot, map[string]string{"state.db": "snapshot"})
	kept["state/state.db"] = "snapshot"
	return
}

func identity(t *testing.T) *age.X25519Identity {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestRoundTripHoldsExactlyWhatRebuildsTheAppliance(t *testing.T) {
	root, snapshot, kept := appliance(t)
	id := identity(t)
	var file bytes.Buffer
	info := Info{Created: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC), Version: "1.0.1", Name: "backup"}
	if _, err := Create(&file, id.Recipient().String(), root, snapshot, info); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(file.Bytes(), []byte("disk key 0")) || bytes.Contains(file.Bytes(), []byte("pool.json")) {
		t.Fatal("readable without the key")
	}
	dest := filepath.Join(t.TempDir(), "out")
	m, err := Extract(bytes.NewReader(file.Bytes()), id.String(), dest)
	if err != nil {
		t.Fatal(err)
	}
	if m.Info != info || !m.Pool || len(m.Files) != len(kept) {
		t.Fatalf("%+v", m)
	}
	for name, want := range kept {
		got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Fatal(name, err, string(got))
		}
	}
	if _, err = Extract(bytes.NewReader(file.Bytes()), id.String(), dest); err == nil {
		t.Fatal("existing destination taken")
	}
}

func TestExtractRefusesWhatIsNotWhole(t *testing.T) {
	root, snapshot, _ := appliance(t)
	id := identity(t)
	var file bytes.Buffer
	if _, err := Create(&file, id.Recipient().String(), root, snapshot, Info{}); err != nil {
		t.Fatal(err)
	}
	whole := file.Bytes()
	flipped := slices.Clone(whole)
	flipped[len(flipped)/2] ^= 1
	for name, c := range map[string]struct {
		data []byte
		key  string
	}{
		"other key": {whole, identity(t).String()},
		"no key":    {whole, "AGE-SECRET-KEY-1"},
		"short":     {whole[:len(whole)-20], id.String()},
		"changed":   {flipped, id.String()},
		"foreign":   {[]byte("no backup"), id.String()},
		"empty":     {nil, id.String()},
	} {
		dest := filepath.Join(t.TempDir(), "out")
		_, err := Extract(bytes.NewReader(c.data), c.key, dest)
		if err == nil || strings.HasSuffix(name, "key") != errors.Is(err, ErrIdentity) && name != "foreign" && name != "empty" {
			t.Error(name, err)
		}
		if _, err = os.Lstat(dest); !os.IsNotExist(err) {
			t.Error(name, "left something behind")
		}
	}
}

// Anyone who knows the public half can write a file for this key.
func TestExtractRefusesForgedContent(t *testing.T) {
	id := identity(t)
	base := map[string]string{"state/state.db": "s", "server/server.json": "{}", "server/vault-key/identity.txt": "v", "rescue/recipient.txt": "r"}
	forge := func(extra map[string]string, change func(*Manifest)) []byte {
		var out bytes.Buffer
		enc, err := age.Encrypt(&out, id.Recipient())
		if err != nil {
			t.Fatal(err)
		}
		zip := gzip.NewWriter(enc)
		tw := tar.NewWriter(zip)
		m := Manifest{Format: Format}
		write := func(name, content string) {
			if err := tw.WriteHeader(header(name, int64(len(content)))); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		for _, files := range []map[string]string{base, extra} {
			for name, content := range files {
				write(name, content)
				m.Files = append(m.Files, File{Path: name, Mode: 0o600, Size: int64(len(content)), SHA256: sum([]byte(content))})
			}
		}
		if change != nil {
			change(&m)
		}
		raw, _ := json.Marshal(m)
		write(manifestName, string(raw))
		if err := errors.Join(tw.Close(), zip.Close(), enc.Close()); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	try := func(data []byte) error {
		_, err := Extract(bytes.NewReader(data), id.String(), filepath.Join(t.TempDir(), "out"))
		return err
	}
	if err := try(forge(nil, nil)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../etc/passwd", "/etc/passwd", "server/../../x", "system/update/root.json", "system/a/b.json", "server/state/state.db", "server/plans/p/restore-target/x", "update/package.ubos", "keys/other", "server/plan-runtime/tools/restic", "server/plan-runtime/tools/" + launcherStart + strings.Repeat("0", 64), "server/a\\b"} {
		if try(forge(map[string]string{name: "x"}, nil)) == nil {
			t.Error("taken:", name)
		}
	}
	for name, change := range map[string]func(*Manifest){
		"format":        func(m *Manifest) { m.Format = 2 },
		"pool":          func(m *Manifest) { m.Pool = true },
		"missing entry": func(m *Manifest) { m.Files = m.Files[1:] },
		"wrong digest":  func(m *Manifest) { m.Files[0].SHA256 = sum(nil) },
		"setuid":        func(m *Manifest) { m.Files[0].Mode = 0o4755 },
		"double":        func(m *Manifest) { m.Files[0] = m.Files[1] },
	} {
		if try(forge(nil, change)) == nil {
			t.Error("taken:", name)
		}
	}
	if try(forge(map[string]string{"pool/pool.json": "{}"}, func(m *Manifest) { m.Pool = true })) == nil {
		t.Error("pool without keys taken")
	}
}

func TestCreateRefusesAnIncompleteAppliance(t *testing.T) {
	id := identity(t)
	for _, missing := range []string{"server/vault-key/identity.txt", "keys/ubos-s0.key", "rustfs/credentials.env", "rustfs-ca.pem", "server/plan-runtime/tools/" + launcherStart + sum(launcher)} {
		root, snapshot, _ := appliance(t)
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(missing))); err != nil {
			t.Fatal(err)
		}
		if _, err := Create(&bytes.Buffer{}, id.Recipient().String(), root, snapshot, Info{}); err == nil {
			t.Error("made without", missing)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	root, snapshot, _ := appliance(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "server/link")); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(&bytes.Buffer{}, id.Recipient().String(), root, snapshot, Info{}); err == nil {
		t.Error("link followed")
	}
}

// A pool of 120 disks has a rescue bundle of about 485 MiB.
func TestRoundTripWithTheBundleOfALargePool(t *testing.T) {
	if testing.Short() {
		t.Skip("moves 970 MiB")
	}
	root, snapshot, _ := appliance(t)
	put(t, root, map[string]string{"keys/ubos-s119.key": "disk key 119"})
	id := identity(t)
	bundle := filepath.Join(root, "rescue/ubos-pool-bundle-20261230-100000.age")
	f, err := os.Create(bundle)
	if err != nil {
		t.Fatal(err)
	}
	const size = 120 * (4<<20 + 40<<10)
	if _, err = io.CopyN(f, rand.NewChaCha8([32]byte{}), size); err != nil || f.Close() != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(t.TempDir(), "backup.age")
	if f, err = os.Create(pack); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = Create(f, id.Recipient().String(), root, snapshot, Info{}); err != nil {
		t.Fatal(err)
	}
	if n, err := f.Seek(0, io.SeekStart); err != nil || n != 0 {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "out")
	if _, err = Extract(f, id.String(), dest); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dest, "rescue/ubos-pool-bundle-20261230-100000.age")); err != nil || info.Size() != size {
		t.Fatal("bundle", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "keys/ubos-s119.key")); err != nil {
		t.Fatal(err)
	}
}
