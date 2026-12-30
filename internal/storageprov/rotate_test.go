package storageprov

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rotateFixture(t *testing.T) (*fake, string) {
	t.Helper()
	keyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(keyDir, "ubos-s0.key"), []byte("old-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &fake{devices: mounted()}, keyDir
}

func cryptCalls(f *fake) []string {
	var out []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "cryptsetup ") {
			out = append(out, c)
		}
	}
	return out
}

func TestRotateReplacesKeyAndKillsOldSlotLast(t *testing.T) {
	f, keyDir := rotateFixture(t)
	res, err := Rotate(context.Background(), f, targets[:1], keyDir, "/mnt/pool")
	if err != nil || len(res) != 1 || res[0].OldKeyslot != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	cur, _ := os.ReadFile(filepath.Join(keyDir, "ubos-s0.key"))
	if string(cur) == "old-key" || len(cur) != 128 {
		t.Fatal("key not replaced")
	}
	old, err := os.ReadFile(filepath.Join(keyDir, res[0].ArchivedKey))
	if err != nil || string(old) != "old-key" {
		t.Fatalf("old key not archived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(keyDir, "ubos-s0.key.new")); err == nil {
		t.Fatal("pending file left behind")
	}
	calls := cryptCalls(f)
	if len(calls) != 5 || !strings.Contains(calls[2], "luksAddKey --key-file") || !strings.Contains(calls[3], "--test-passphrase") || !strings.Contains(calls[4], "luksKillSlot") || !strings.HasSuffix(calls[4], " 2") {
		t.Fatalf("unexpected order: %v", calls)
	}
	for _, c := range f.calls {
		if strings.Contains(c, string(cur)) {
			t.Fatal("key material in argv")
		}
	}
}

func TestRotateStopsBeforeDestroyingAnything(t *testing.T) {
	t.Run("new key does not unlock", func(t *testing.T) {
		f, keyDir := rotateFixture(t)
		f.testFailsFor = ".new"
		if _, err := Rotate(context.Background(), f, targets[:1], keyDir, "/mnt/pool"); err == nil {
			t.Fatal("accepted")
		}
		cur, _ := os.ReadFile(filepath.Join(keyDir, "ubos-s0.key"))
		if string(cur) != "old-key" {
			t.Fatal("key file changed")
		}
		for _, c := range f.calls {
			if strings.Contains(c, "luksKillSlot") {
				t.Fatal("slot killed")
			}
		}
	})
	t.Run("add fails", func(t *testing.T) {
		f, keyDir := rotateFixture(t)
		f.failAdd = true
		if _, err := Rotate(context.Background(), f, targets[:1], keyDir, "/mnt/pool"); err == nil {
			t.Fatal("accepted")
		}
		if _, err := os.Stat(filepath.Join(keyDir, "ubos-s0.key.new")); err == nil {
			t.Fatal("pending file left")
		}
	})
	t.Run("kill fails keeps new key active", func(t *testing.T) {
		f, keyDir := rotateFixture(t)
		f.failOn = "never"
		f2 := &killFails{fake: f}
		if _, err := Rotate(context.Background(), f2, targets[:1], keyDir, "/mnt/pool"); err == nil {
			t.Fatal("accepted")
		}
		cur, _ := os.ReadFile(filepath.Join(keyDir, "ubos-s0.key"))
		if string(cur) == "old-key" {
			t.Fatal("key file not switched")
		}
	})
	t.Run("refusals", func(t *testing.T) {
		for name, mutate := range map[string]func(f *fake, dir string){
			"not mounted":  func(f *fake, _ string) { f.devices[1].Children[0].Mounts = nil },
			"wrong serial": func(f *fake, _ string) { f.devices[1].Serial = "OTHER001" },
			"pending new":  func(_ *fake, dir string) { _ = os.WriteFile(filepath.Join(dir, "ubos-s0.key.new"), []byte("x"), 0o600) },
			"no key file":  func(_ *fake, dir string) { _ = os.Remove(filepath.Join(dir, "ubos-s0.key")) },
		} {
			f, keyDir := rotateFixture(t)
			mutate(f, keyDir)
			if _, err := Rotate(context.Background(), f, targets[:1], keyDir, "/mnt/pool"); err == nil {
				t.Errorf("%s accepted", name)
			}
			if len(cryptCalls(f)) > 0 && name != "pending new" {
				t.Errorf("%s ran cryptsetup", name)
			}
		}
	})
}

type killFails struct{ *fake }

func (k *killFails) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	if name == "cryptsetup" && len(args) > 0 && args[0] == "luksKillSlot" {
		return nil, os.ErrPermission
	}
	return k.fake.Run(ctx, stdin, name, args...)
}

func TestRotateKeepsTheKindOfDerivation(t *testing.T) {
	f, keyDir := rotateFixture(t)
	f.kdf = "pbkdf2"
	if _, err := Rotate(context.Background(), f, targets[:1], keyDir, "/mnt/pool"); err != nil {
		t.Fatal(err)
	}
	if calls := cryptCalls(f); !strings.Contains(calls[2], "luksAddKey --pbkdf pbkdf2 --pbkdf-force-iterations 1000 --key-file") {
		t.Fatal(calls)
	}
}
