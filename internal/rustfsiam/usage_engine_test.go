package rustfsiam

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/testsupport"
)

// Runs only with UBOS_RUSTFS_ENGINE, the path of the pinned engine.
func TestSourceBucketsOfTheRealEngine(t *testing.T) {
	engine := os.Getenv("UBOS_RUSTFS_ENGINE")
	if engine == "" {
		t.Skip("UBOS_RUSTFS_ENGINE not set")
	}
	root := testsupport.TempDir(t)
	keys, ca := filepath.Join(root, "rustfs"), filepath.Join(root, "ca.pem")
	if _, err := storageprov.InitRustFS(keys, ca, time.Now()); err != nil {
		t.Fatal(err)
	}
	access, secret, err := storageprov.RustFSCredentials(keys)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	args := []string{"server", "--address", address}
	for i := range 4 {
		slot := filepath.Join(root, "s"+strconv.Itoa(i))
		if err = os.Mkdir(slot, 0o700); err != nil {
			t.Fatal(err)
		}
		args = append(args, slot)
	}
	cmd := exec.Command(engine, args...)
	cmd.Dir, cmd.Env = root, []string{"RUSTFS_ACCESS_KEY=" + access, "RUSTFS_SECRET_KEY=" + secret, "RUSTFS_TLS_PATH=" + filepath.Join(keys, "tls"), "RUSTFS_CONSOLE_ENABLE=false", "RUSTFS_UNSAFE_BYPASS_DISK_CHECK=true", "HOME=" + root}
	log, err := os.Create(filepath.Join(root, "log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = log, log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait(); log.Close() })
	endpoint := "https://" + address
	a, err := NewAdmin(endpoint, ca, []byte(access), []byte(secret), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	for {
		buckets, err := a.SourceBuckets(ctx)
		if err == nil {
			if len(buckets) != 0 {
				t.Fatal(buckets)
			}
			break
		}
		if ctx.Err() != nil {
			text, _ := os.ReadFile(log.Name())
			t.Fatal(err, string(text))
		}
		time.Sleep(200 * time.Millisecond)
	}
	p := Provisioner{Admin: a, MaintenanceAccess: []byte(access), MaintenanceSecret: []byte(secret)}
	if _, err = p.EnsureStorage(ctx, StorageSpec{SourceID: "annas-pc", Endpoint: endpoint, CACertPath: ca, RetentionDays: 14, QuotaBytes: 20_000_000_000}, func(string) {}); err != nil {
		t.Fatal(err)
	}
	buckets, err := a.SourceBuckets(ctx)
	if err != nil || len(buckets) != 1 {
		t.Fatal(buckets, err)
	}
	b := buckets[0]
	if b.Name != "ubos-s-annas-pc" || b.QuotaBytes == nil || *b.QuotaBytes != 20_000_000_000 || b.LockMode != "COMPLIANCE" || b.LockDays == nil || *b.LockDays != 14 || b.Versioning != "Enabled" {
		t.Fatalf("%+v", b)
	}
}
