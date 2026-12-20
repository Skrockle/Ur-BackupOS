package storageprov

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInitRustFSCreatesOnceAndServesLoopbackTLS(t *testing.T) {
	root := t.TempDir()
	dir, ca := filepath.Join(root, "rustfs"), filepath.Join(root, "rustfs-ca.pem")
	now := time.Now().UTC()
	created, err := InitRustFS(dir, ca, now)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	env, _ := os.ReadFile(filepath.Join(dir, "credentials.env"))
	key, _ := os.ReadFile(filepath.Join(dir, "maintenance.key"))
	lines := strings.Split(strings.TrimSpace(string(key)), "\n")
	if len(lines) != 2 || !strings.Contains(string(env), "RUSTFS_ACCESS_KEY="+lines[0]+"\n") || !strings.Contains(string(env), "RUSTFS_SECRET_KEY="+lines[1]+"\n") || len(lines[1]) != 40 {
		t.Fatal("credentials inconsistent")
	}
	for _, name := range []string{"credentials.env", "maintenance.key", "tls/rustfs_key.pem", "tls/rustfs_cert.pem"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatal(name, "not private")
		}
	}
	if info, err := os.Stat(ca); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatal("public CA copy missing or wrong mode")
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "tls/rustfs_cert.pem"), filepath.Join(dir, "tls/rustfs_key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(pair.Certificate[0])
	pool := x509.NewCertPool()
	caPEM, _ := os.ReadFile(ca)
	pool.AppendCertsFromPEM(caPEM)
	for _, host := range []string{"127.0.0.1", "localhost"} {
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: pool, CurrentTime: now}); err != nil {
			t.Fatal(host, err)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: "192.168.1.5", Roots: pool, CurrentTime: now}); err == nil {
		t.Fatal("certificate valid beyond loopback")
	}
	// Second run keeps everything.
	if created, err = InitRustFS(dir, ca, now); err != nil || created {
		t.Fatal("second run changed something", created, err)
	}
	again, _ := os.ReadFile(filepath.Join(dir, "maintenance.key"))
	if string(again) != string(key) {
		t.Fatal("credentials replaced")
	}
}

func TestInitRustFSRefusesPartialOrUnsafeDirectories(t *testing.T) {
	root := t.TempDir()
	partial := filepath.Join(root, "partial")
	if err := os.Mkdir(partial, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partial, "credentials.env"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InitRustFS(partial, filepath.Join(root, "ca.pem"), time.Now()); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatal("partial directory accepted:", err)
	}
	if b, _ := os.ReadFile(filepath.Join(partial, "credentials.env")); string(b) != "x" {
		t.Fatal("partial directory changed")
	}
	open := filepath.Join(root, "open")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := InitRustFS(open, filepath.Join(root, "ca.pem"), time.Now()); err == nil {
		t.Fatal("world-readable directory accepted")
	}
	if _, err := InitRustFS("relative", filepath.Join(root, "ca.pem"), time.Now()); err == nil {
		t.Fatal("relative path accepted")
	}
}

func TestRustFSCredentialsNeverFallBack(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "rustfs")
	if _, _, err := RustFSCredentials(dir); err == nil {
		t.Fatal("missing directory accepted")
	}
	if _, err := InitRustFS(dir, filepath.Join(root, "ca.pem"), time.Now()); err != nil {
		t.Fatal(err)
	}
	access, secret, err := RustFSCredentials(dir)
	if err != nil || !strings.HasPrefix(access, "ubosadmin") || len(secret) != 40 {
		t.Fatalf("credentials %q/%d %v", access, len(secret), err)
	}
	env, err := os.ReadFile(filepath.Join(dir, "credentials.env"))
	if err != nil || !strings.Contains(string(env), "RUSTFS_ACCESS_KEY="+access+"\n") || !strings.Contains(string(env), "RUSTFS_SECRET_KEY="+secret+"\n") {
		t.Fatal("maintenance key and credentials.env disagree")
	}
	key := filepath.Join(dir, "maintenance.key")
	for name, mutate := range map[string]func() error{
		"wide mode":  func() error { return os.Chmod(key, 0o644) },
		"one line":   func() error { return os.WriteFile(key, []byte(access+"\n"), 0o600) },
		"bad chars":  func() error { return os.WriteFile(key, []byte(access+"\nab cd efgh\n"), 0o600) },
		"symlink":    func() error { _ = os.Remove(key); return os.Symlink(filepath.Join(root, "ca.pem"), key) },
		"incomplete": func() error { return os.Remove(filepath.Join(dir, rustfsComplete)) },
	} {
		original, _ := os.ReadFile(key)
		if err := mutate(); err != nil {
			t.Fatal(name, err)
		}
		if _, _, err := RustFSCredentials(dir); err == nil {
			t.Fatalf("%s accepted", name)
		}
		_ = os.Remove(key)
		if err := os.WriteFile(key, original, 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, rustfsComplete), []byte("rustfs-service-v1\n"), 0o600)
	}
}
