package main

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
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

func applianceInitFixture(t *testing.T) (dir, scratch, recovery string) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	root := t.TempDir()
	dir, scratch, recovery = filepath.Join(root, "server"), filepath.Join(root, "run"), filepath.Join(root, "recovery")
	for _, d := range []string{dir, scratch, recovery} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return dir, scratch, recovery
}

func TestApplianceInitProducesWorkingConfiguration(t *testing.T) {
	dir, scratch, recovery := applianceInitFixture(t)
	ctx := context.Background()
	out := &bytes.Buffer{}
	if err := run(ctx, []string{"appliance-init", "--dir", dir, "--scratch", scratch, "--recovery", recovery, "--listen-ip", "127.0.0.1"}, out); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(recovery, applianceRecoveryKey)
	key, err := secrets.ReadIdentity(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), key) || !strings.Contains(out.String(), `"initialized":true`) || !strings.Contains(out.String(), "https://127.0.0.1:9301") {
		t.Fatalf("report leaks a secret or misses the result: %s", out.String())
	}
	if info, err := os.Stat(keyFile); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("key mode %v %v", info, err)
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
	if !cfg.StorageDiskObservation || cfg.PoolSpoolDir != "/var/lib/urbackupos-pool" || cfg.PoolMountRoot != "/mnt/ubos-pool" || cfg.QuotaSpoolDir != "/var/lib/urbackupos-quota" || cfg.NetworkSpoolDir != "/var/lib/urbackupos-network" || cfg.PowerSpoolDir != "/var/lib/urbackupos-power" || cfg.FirewallSpoolDir != "/var/lib/urbackupos-firewall" || cfg.HostSpoolDir != "/var/lib/urbackupos-host" || cfg.UpdateDir != "/srv/ubos/update" || cfg.UpdateSpoolDir != "/var/lib/urbackupos-sysupdate" || cfg.ConfigDir != "/srv/ubos/config" || cfg.ConfigSpoolDir != "/var/lib/urbackupos-config" || cfg.ConfigKeyDir != "/run/urbackupos-config" || cfg.UpdateSourceDir != "/srv/ubos/server/update-source" || cfg.NotifyDir != "/srv/ubos/server/notify" || cfg.JournalSocket != "/run/urbackupos-journal.sock" || cfg.DiskHealthFile != "/run/urbackupos-disks/status.json" || cfg.BucketUsageFile != "/run/urbackupos-usage/status.json" || cfg.RecoveryKeyFile != "/run/urbackupos-recovery/key.txt" || cfg.RecoveryKeyMarker != "/srv/ubos/server/recovery-unconfirmed" {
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
	cfg.UpdateSourceDir = filepath.Join(dir, "update-source")
	cfg.SessionDir = filepath.Join(dir, "session")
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

	// Only the recovery key opens the root key; the
	// appliance's own key does not.
	request := filepath.Join(t.TempDir(), "req")
	if err := pki.CreateIntermediateRequest(request, filepath.Join(dir, "appliance-key/recipient.txt")); err != nil {
		t.Fatal(err)
	}
	if err := pki.IssueIntermediate(filepath.Join(dir, "root-ca"), filepath.Join(dir, "appliance-key/identity.txt"), filepath.Join(request, "request.pem"), filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("appliance key opened the root key")
	}
	if err := pki.IssueIntermediate(filepath.Join(dir, "root-ca"), keyFile, filepath.Join(request, "request.pem"), filepath.Join(t.TempDir(), "y")); err != nil {
		t.Fatalf("recovery key does not open the root key: %v", err)
	}
}

func TestApplianceInitRenewsOnlyAnUnconfirmedKey(t *testing.T) {
	dir, scratch, recovery := applianceInitFixture(t)
	ctx := context.Background()
	args := []string{"appliance-init", "--dir", dir, "--scratch", scratch, "--recovery", recovery, "--listen-ip", "127.0.0.1"}
	must := func(text string) string {
		t.Helper()
		out := &bytes.Buffer{}
		if err := run(ctx, args, out); err != nil || !strings.Contains(out.String(), text) {
			t.Fatal(out, err)
		}
		return out.String()
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	config, keyFile, marker := filepath.Join(dir, applianceConfig), filepath.Join(recovery, applianceRecoveryKey), filepath.Join(dir, applianceRecoveryMarker)
	must(`"initialized":true`)
	before, key := read(config), read(keyFile)
	// The administrator exists already and stays.
	store, err := state.Open(ctx, filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(store.CompleteSetup(ctx, "justus", "ein eigenes passwort", time.Now().UTC()), store.Close()); err != nil {
		t.Fatal(err)
	}
	if must(`"initialized":true`); read(config) != before || read(keyFile) != key {
		t.Fatal("key replaced while the administrator still reads it")
	}
	// A restart empties the memory, also one that broke off an earlier renewal.
	if err = errors.Join(os.Remove(keyFile), os.Mkdir(filepath.Join(dir, applianceRenewal), 0o700), os.Remove(filepath.Join(dir, applianceRecoveryRecipient))); err != nil {
		t.Fatal(err)
	}
	if out := must(`"renewed":true`); strings.Contains(out, "AGE-SECRET") || read(keyFile) == key || read(config) == before {
		t.Fatal("no new key")
	}
	recipient, err := secrets.RecipientOf(strings.TrimSpace(read(keyFile)))
	if err != nil || recipient != strings.TrimSpace(read(filepath.Join(dir, applianceRecoveryRecipient))) {
		t.Fatal("recipient does not belong to the key", err)
	}
	request := filepath.Join(t.TempDir(), "req")
	if err = pki.CreateIntermediateRequest(request, filepath.Join(dir, "appliance-key/recipient.txt")); err != nil {
		t.Fatal(err)
	}
	if err = pki.IssueIntermediate(filepath.Join(dir, "root-ca"), keyFile, filepath.Join(request, "request.pem"), filepath.Join(t.TempDir(), "x")); err != nil {
		t.Fatal("new key does not open the root key", err)
	}
	if left, _ := os.ReadDir(scratch); len(left) != 0 {
		t.Fatal(left)
	}
	cfg, err := readServerConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	s, err := server.New(cfg)
	if err != nil {
		t.Fatal("server rejects the renewed configuration", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if store, err = state.Open(ctx, cfg.StateDir); err != nil {
		t.Fatal(err)
	}
	if open, _, err := store.Setup(ctx); err != nil || open {
		t.Fatal("setup open again", err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}

	// Confirmed: no key is made any more, whatever is missing.
	if err = errors.Join(os.Remove(keyFile), os.Remove(marker)); err != nil {
		t.Fatal(err)
	}
	before = read(config)
	if err = run(ctx, args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "already initialized") || read(config) != before {
		t.Fatal("confirmed setup touched", err)
	}
	if _, err = os.Stat(keyFile); !os.IsNotExist(err) {
		t.Fatal("new key after the confirmation")
	}
	// Losing the configuration does not start over.
	if err = os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if err = run(ctx, args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatal("started over", err)
	}
}

func TestApplianceInitRefusesAPartialSetup(t *testing.T) {
	ctx := context.Background()
	partial, scratch2, recovery2 := applianceInitFixture(t)
	stray := filepath.Join(partial, "state")
	if err := os.Mkdir(stray, 0700); err != nil {
		t.Fatal(err)
	}
	err := run(ctx, []string{"appliance-init", "--dir", partial, "--scratch", scratch2, "--recovery", recovery2, "--listen-ip", "127.0.0.1"}, &bytes.Buffer{})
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
		{"appliance-init", "--dir", "rel", "--scratch", "/s", "--recovery", "/n"},
		{"appliance-init", "--dir", "/d", "--scratch", "/s", "--recovery", "/n", "--listen-ip", "203.0.113.5"},
		{"appliance-init", "--dir", "/d", "--scratch", "/s", "--recovery", "/n", "--listen-ip", "fd00::1"},
	} {
		if err := run(context.Background(), args, &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
