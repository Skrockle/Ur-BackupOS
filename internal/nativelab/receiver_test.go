//go:build linux && amd64

package nativelab

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restreceiver"
)

func TestNativeReceiverOwnsGuardsAndRejectsChangedRuntime(t *testing.T) {
	l := newLab(t)
	binary := os.Getenv("URBACKUPOS_NATIVE_REST_SERVER_BIN")
	if binary == "" {
		t.Skip("explicit native rest-server binary opt-in required")
	}
	data := filepath.Join(l.root, "native-data")
	if e := os.Mkdir(data, 0o700); e != nil {
		t.Fatal(e)
	}
	config := restreceiver.Config{Binary: binary, DataDirectory: data, RuntimeDirectory: filepath.Join(l.root, "rx"), QuotaBytes: 20 << 20}
	receiver, e := restreceiver.Initialize(context.Background(), config)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := receiver.Close(); e != nil {
			t.Error(e)
		}
	})
	if !receiver.Available() {
		t.Fatal("new receiver unavailable")
	}
	for fd, path := range map[int]string{4: filepath.Join(config.RuntimeDirectory, "owner.lock"), 5: filepath.Join(data, ".urbackupos-receiver.lock")} {
		held, e := os.Stat(filepath.Join("/proc", strconv.Itoa(receiver.ProcessID()), "fd", strconv.Itoa(fd)))
		if e != nil {
			t.Fatal("native child lost inherited guard", e)
		}
		expected, e := os.Stat(path)
		if e != nil || !os.SameFile(held, expected) {
			t.Fatal("native guard descriptor identifies another file")
		}
	}
	if other, e := restreceiver.Open(context.Background(), config); e == nil {
		other.Close()
		t.Fatal("second runtime owner admitted")
	}
	alternate := config
	alternate.RuntimeDirectory = filepath.Join(l.root, "rx2")
	if other, e := restreceiver.Initialize(context.Background(), alternate); e == nil {
		other.Close()
		t.Fatal("data root claimed through a second runtime")
	}
	if e = receiver.Close(); e != nil {
		t.Fatal(e)
	}
	if receiver.Available() {
		t.Fatal("closed receiver available")
	}
	changed := config
	changed.QuotaBytes++
	if other, e := restreceiver.Open(context.Background(), changed); e == nil {
		other.Close()
		t.Fatal("runtime quota changed without requalification")
	}
	reopened, e := restreceiver.Open(context.Background(), config)
	if e != nil {
		t.Fatal("quiescent receiver could not reopen its stale socket", e)
	}
	if !reopened.Available() {
		t.Fatal("reopened receiver unavailable")
	}
	if e = reopened.Close(); e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(data)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	guard, e := privatefs.Lock(root, ".urbackupos-receiver.lock")
	if e != nil {
		t.Fatal("quiescent receiver retained data ownership", e)
	}
	guard.Close()
}
