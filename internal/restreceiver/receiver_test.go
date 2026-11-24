package restreceiver

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"ur-backupos/internal/privatefs"
)

func TestWrongEngineCannotCreateReceiverRuntime(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private paths unsupported")
	}
	base := t.TempDir()
	data := filepath.Join(base, "data")
	runtime := filepath.Join(base, "runtime")
	binary := filepath.Join(base, "binary")
	if e := os.Mkdir(data, 0o700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(binary, []byte("untrusted native executable"), 0o700); e != nil {
		t.Fatal(e)
	}
	if r, e := Initialize(context.Background(), Config{Binary: binary, DataDirectory: data, RuntimeDirectory: runtime, QuotaBytes: 16 << 20}); e == nil {
		r.Close()
		t.Fatal("untrusted receiver admitted")
	}
	if _, e := os.Lstat(runtime); !os.IsNotExist(e) {
		t.Fatal("bad engine changed native runtime")
	}
}
func TestStaleSocketCleanupNeverRemovesLiveOrUnexpectedObjects(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private Unix sockets unsupported")
	}
	base, e := os.MkdirTemp("", "ubos-receiver-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(base)
	path := filepath.Join(base, "receiver.sock")
	listener, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	listener.SetUnlinkOnClose(false)
	if e = os.Chmod(path, 0o600); e != nil {
		t.Fatal(e)
	}
	before, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = removeStaleSocket(path); e == nil {
		t.Fatal("live native socket removed")
	}
	after, e := os.Lstat(path)
	if e != nil || !os.SameFile(before, after) {
		t.Fatal("live socket changed")
	}
	listener.Close()
	if e = removeStaleSocket(path); e != nil {
		t.Fatal("owned stale socket not cleared", e)
	}
	if _, e = os.Lstat(path); !os.IsNotExist(e) {
		t.Fatal("stale socket remains")
	}
	if e = os.WriteFile(path, []byte("preserve unrelated file"), 0o600); e != nil {
		t.Fatal(e)
	}
	if e = removeStaleSocket(path); e == nil {
		t.Fatal("regular runtime file removed")
	}
	b, e := os.ReadFile(path)
	if e != nil || string(b) != "preserve unrelated file" {
		t.Fatal("runtime file modified")
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(base, "protected")
	if e = os.WriteFile(target, []byte("preserve target"), 0o600); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(target, path); e != nil {
		t.Fatal(e)
	}
	if e = removeStaleSocket(path); e == nil {
		t.Fatal("symlink accepted as stale native socket")
	}
	b, e = os.ReadFile(target)
	if e != nil || string(b) != "preserve target" {
		t.Fatal("symlink target modified")
	}
}

func TestReceiverPinMatchesBuildProfile(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "backends", "profiles.json"))
	if err != nil {
		t.Fatal(err)
	}
	var profiles struct {
		Backends []struct {
			Name     string `json:"name"`
			Platform string `json:"platform"`
			Profile  string `json:"profile"`
			Digest   string `json:"binary_sha256"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(b, &profiles); err != nil {
		t.Fatal(err)
	}
	matches := 0
	for _, entry := range profiles.Backends {
		if entry.Name != "rest-server" || entry.Platform != "linux/amd64" {
			continue
		}
		matches++
		if entry.Profile != "rest-server-"+Version || entry.Digest != LinuxAMD64Digest {
			t.Errorf("receiver pin %s/%s differs from build profile %s/%s", Version, LinuxAMD64Digest, entry.Profile, entry.Digest)
		}
	}
	if matches != 1 {
		t.Fatalf("expected one Linux/amd64 receiver build profile, got %d", matches)
	}
}
