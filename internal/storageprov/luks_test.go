package storageprov

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

// luksFiles runs the real cryptsetup on image files instead of disks. Only
// steps without the device mapper are possible, so no root is needed.
type luksFiles struct {
	tool, dir string
	devices   []Device
}

func (l luksFiles) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	if name == "lsblk" {
		return json.Marshal(map[string]any{"blockdevices": l.devices})
	}
	if name != "cryptsetup" {
		return nil, errors.New("not in this test: " + name)
	}
	args = append([]string(nil), args...)
	for i := range args {
		if file, ok := strings.CutPrefix(args[i], "/dev/"); ok {
			args[i] = filepath.Join(l.dir, file)
		}
	}
	cmd := exec.CommandContext(ctx, l.tool, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	return cmd.Output()
}

// A new container opens, rotates with the same derivation, and comes back from
// the rescue bundle after its header is gone. UBOS_CRYPTSETUP names the tool
// where it is not installed.
func TestRealContainer(t *testing.T) {
	tool := os.Getenv("UBOS_CRYPTSETUP")
	if tool == "" {
		var err error
		if tool, err = exec.LookPath("cryptsetup"); err != nil {
			t.Skip("cryptsetup is not installed")
		}
	}
	ctx, dir := context.Background(), t.TempDir()
	image, key := filepath.Join(dir, "sdx"), filepath.Join(dir, "ubos-s0.key")
	for path, data := range map[string]string{image: "", key: strings.Repeat("0123456789abcdef", 8)} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Truncate(image, 64<<20); err != nil {
		t.Fatal(err)
	}
	r := luksFiles{tool: tool, dir: dir}
	secret, _ := os.ReadFile(key)
	if _, err := r.Run(ctx, secret, "cryptsetup", luksFormatArgs("/dev/sdx")...); err != nil {
		t.Fatal(err)
	}
	uuid, err := r.Run(ctx, nil, "cryptsetup", "luksUUID", "/dev/sdx")
	if err != nil {
		t.Fatal(err)
	}
	r.devices = []Device{{Name: "sdx", Type: "disk", Size: 64 << 20, Serial: "LAB0001", FSType: "crypto_LUKS", UUID: strings.TrimSpace(string(uuid)), Children: []Device{{Name: "ubos-s0", Type: "crypt", Mounts: []string{"/mnt/pool/s0"}}}}}
	if _, err := Rotate(ctx, r, targets[:1], dir, "/mnt/pool"); err != nil {
		t.Fatal(err)
	}
	dump, err := r.Run(ctx, nil, "cryptsetup", "luksDump", "--dump-json-metadata", "/dev/sdx")
	if err != nil || strings.Contains(string(dump), "argon2") || strings.Count(string(dump), `"iterations":1000`) < 1 || !strings.Contains(string(dump), `"offset":"16777216"`) {
		t.Fatalf("%s %v", dump, err)
	}
	id, _ := age.GenerateX25519Identity()
	bundle, rescue := filepath.Join(dir, "b.age"), filepath.Join(dir, "rescue")
	if _, err := CreateBundle(ctx, r, targets[:1], Shape{}, dir, id.Recipient().String(), bundle); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(bundle); info.Size() > 5<<20 {
		t.Fatal("bundle size", info.Size())
	}
	if _, err := ExtractBundle(bundle, id.String(), rescue); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(image, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, 5<<20)); err != nil || f.Close() != nil {
		t.Fatal(err)
	}
	open := []string{"open", "--test-passphrase", "--key-file", filepath.Join(rescue, "s0.key"), "/dev/sdx"}
	if _, err := r.Run(ctx, nil, "cryptsetup", open...); err == nil {
		t.Fatal("opened without a header")
	}
	if _, err := r.Run(ctx, nil, "cryptsetup", "luksHeaderRestore", "--batch-mode", "--header-backup-file", filepath.Join(rescue, "s0.luksheader"), "/dev/sdx"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(ctx, nil, "cryptsetup", open...); err != nil {
		t.Fatal(err)
	}
}
