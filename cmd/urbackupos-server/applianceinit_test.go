package main

import (
	"bytes"
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
)

func TestPickListenIP(t *testing.T) {
	a := func(s ...string) []netip.Addr {
		var out []netip.Addr
		for _, v := range s {
			out = append(out, netip.MustParseAddr(v))
		}
		return out
	}
	if ip, err := pickListenIP(a("fe80::1", "192.168.1.20", "203.0.113.5", "fd00::5")); err != nil || ip.String() != "192.168.1.20" {
		t.Fatalf("got %v %v", ip, err)
	}
	for _, addrs := range [][]netip.Addr{nil, a("203.0.113.5", "fd00::5"), a("10.0.0.2", "192.168.1.20")} {
		if _, err := pickListenIP(addrs); err == nil {
			t.Fatalf("accepted %v", addrs)
		}
	}
}

var (
	noticePassword = regexp.MustCompile(`One-time password:  ([a-z2-9]{5}(?:-[a-z2-9]{5}){3})\n`)
	noticeRecovery = regexp.MustCompile(`\n  (AGE-SECRET-KEY-1[0-9A-Z]+)\n`)
)

func applianceInitFixture(t *testing.T) (dir, scratch, notice string) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	root := t.TempDir()
	dir, scratch = filepath.Join(root, "server"), filepath.Join(root, "run")
	for _, d := range []string{dir, scratch} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return dir, scratch, filepath.Join(root, "notice")
}

func TestApplianceInitProducesWorkingConfiguration(t *testing.T) {
	dir, scratch, notice := applianceInitFixture(t)
	ctx := context.Background()
	out := &bytes.Buffer{}
	if err := run(ctx, []string{"appliance-init", "--dir", dir, "--scratch", scratch, "--notice", notice, "--listen-ip", "127.0.0.1"}, out); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(notice)
	if err != nil {
		t.Fatal(err)
	}
	password := noticePassword.FindStringSubmatch(string(text))
	recovery := noticeRecovery.FindStringSubmatch(string(text))
	if password == nil || recovery == nil || !strings.Contains(string(text), "https://127.0.0.1:9301") {
		t.Fatalf("notice incomplete:\n%s", text)
	}
	if strings.Contains(out.String(), password[1]) || strings.Contains(out.String(), recovery[1]) || !strings.Contains(out.String(), `"initialized":true`) {
		t.Fatalf("report leaks a secret or misses the result: %s", out.String())
	}
	if info, err := os.Stat(notice); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("notice mode %v %v", info, err)
	}
	if left, _ := os.ReadDir(scratch); len(left) != 0 {
		t.Fatalf("scratch keeps root key material: %v", left)
	}
	if _, err := os.Stat(filepath.Join(dir, applianceConfig+".new")); !os.IsNotExist(err) {
		t.Fatal("temporary configuration left behind")
	}
	cfg, err := readApplianceConfig(filepath.Join(dir, applianceConfig))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.StorageDiskObservation || cfg.PoolSpoolDir != "/var/lib/urbackupos-pool" || cfg.PoolMountRoot != "/mnt/ubos-pool" || cfg.QuotaSpoolDir != "/var/lib/urbackupos-quota" || cfg.NetworkSpoolDir != "/var/lib/urbackupos-network" || cfg.PowerSpoolDir != "/var/lib/urbackupos-power" || cfg.FirewallSpoolDir != "/var/lib/urbackupos-firewall" || cfg.HostSpoolDir != "/var/lib/urbackupos-host" || cfg.UpdateDir != "/srv/ubos/update" || cfg.UpdateSpoolDir != "/var/lib/urbackupos-sysupdate" || cfg.ConfigDir != "/srv/ubos/config" || cfg.ConfigSpoolDir != "/var/lib/urbackupos-config" || cfg.ConfigKeyDir != "/run/urbackupos-config" || cfg.NotifyDir != "/srv/ubos/server/notify" || cfg.JournalSocket != "/run/urbackupos-journal.sock" || cfg.DiskHealthFile != "/run/urbackupos-disks/status.json" {
		t.Fatalf("pool page not configured: %+v", cfg)
	}
	if cfg.AgentPlans == nil || cfg.AgentPlans.Directory != filepath.Join(dir, "plans") || cfg.AgentPlans.RuntimeDirectory != filepath.Join(dir, "plan-runtime") || cfg.AgentPlans.VaultIdentity != filepath.Join(dir, "vault-key/identity.txt") {
		t.Fatalf("agent plans not configured: %+v", cfg.AgentPlans)
	}
	for _, p := range []string{"plans", "plan-runtime/completion/tmp", "plan-runtime/tools", "vault-key/identity.txt"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, applianceRecoveryRecipient)); err != nil || !strings.HasPrefix(string(got), "age1") {
		t.Fatalf("recovery recipient missing: %v", err)
	}
	// The spool comes from tmpfiles.d on the appliance; here a private stand-in.
	cfg.PoolSpoolDir = t.TempDir()
	if err := os.Chmod(cfg.PoolSpoolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg.QuotaSpoolDir, cfg.NetworkSpoolDir, cfg.PowerSpoolDir, cfg.FirewallSpoolDir, cfg.HostSpoolDir = cfg.PoolSpoolDir, cfg.PoolSpoolDir, cfg.PoolSpoolDir, cfg.PoolSpoolDir, cfg.PoolSpoolDir
	cfg.UpdateDir, cfg.UpdateSpoolDir = cfg.PoolSpoolDir, cfg.PoolSpoolDir
	cfg.ConfigDir, cfg.ConfigSpoolDir, cfg.ConfigKeyDir = cfg.PoolSpoolDir, cfg.PoolSpoolDir, cfg.PoolSpoolDir
	cfg.NotifyDir = filepath.Join(dir, "notify")
	// The vault has its own key, apart from the key of the intermediate CA.
	vaultKey, err := secrets.ReadRecipient(filepath.Join(dir, "vault-key/recipient.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if ca, err := secrets.ReadRecipient(filepath.Join(dir, "appliance-key/recipient.txt")); err != nil || ca == vaultKey {
		t.Fatalf("vault shares the CA key: %v", err)
	}
	s, err := server.New(cfg)
	if err != nil {
		t.Fatalf("server rejects the generated configuration: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Only the recovery key from the notice opens the root key; the
	// appliance's own key does not.
	request := filepath.Join(t.TempDir(), "req")
	if err := pki.CreateIntermediateRequest(request, filepath.Join(dir, "appliance-key/recipient.txt")); err != nil {
		t.Fatal(err)
	}
	if err := pki.IssueIntermediate(filepath.Join(dir, "root-ca"), filepath.Join(dir, "appliance-key/identity.txt"), filepath.Join(request, "request.pem"), filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("appliance key opened the root key")
	}
	idDir := filepath.Join(t.TempDir(), "id")
	if err := os.Mkdir(idDir, 0700); err != nil {
		t.Fatal(err)
	}
	idFile := filepath.Join(idDir, "identity.txt")
	if err := os.WriteFile(idFile, []byte(recovery[1]+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.ReadIdentity(idFile); err != nil {
		t.Fatal(err)
	}
	if err := pki.IssueIntermediate(filepath.Join(dir, "root-ca"), idFile, filepath.Join(request, "request.pem"), filepath.Join(t.TempDir(), "y")); err != nil {
		t.Fatalf("recovery key does not open the root key: %v", err)
	}
}

func TestApplianceInitRefusesExistingOrPartialSetup(t *testing.T) {
	dir, scratch, notice := applianceInitFixture(t)
	ctx := context.Background()
	args := []string{"appliance-init", "--dir", dir, "--scratch", scratch, "--notice", notice, "--listen-ip", "127.0.0.1"}
	if err := run(ctx, args, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, applianceConfig))
	args[len(args)-3] = notice + "2"
	if err := run(ctx, args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "already initialized") {
		t.Fatalf("second run: %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, applianceConfig))
	if !bytes.Equal(before, after) {
		t.Fatal("second run changed the configuration")
	}
	if _, err := os.Stat(notice + "2"); !os.IsNotExist(err) {
		t.Fatal("second run wrote a notice")
	}

	partial, scratch2, notice2 := applianceInitFixture(t)
	stray := filepath.Join(partial, "state")
	if err := os.Mkdir(stray, 0700); err != nil {
		t.Fatal(err)
	}
	err := run(ctx, []string{"appliance-init", "--dir", partial, "--scratch", scratch2, "--notice", notice2, "--listen-ip", "127.0.0.1"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("partial setup: %v", err)
	}
	if _, err := os.Stat(stray); err != nil {
		t.Fatal("partial setup was cleaned up")
	}
}

func TestApplianceInitArguments(t *testing.T) {
	for _, args := range [][]string{
		{"appliance-init"},
		{"appliance-init", "--dir", "rel", "--scratch", "/s", "--notice", "/n"},
		{"appliance-init", "--dir", "/d", "--scratch", "/s", "--notice", "/n", "--listen-ip", "203.0.113.5"},
		{"appliance-init", "--dir", "/d", "--scratch", "/s", "--notice", "/n", "--listen-ip", "fd00::1"},
	} {
		if err := run(context.Background(), args, &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
