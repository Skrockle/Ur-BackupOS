package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/server"
)

func addressFixture(t *testing.T) string {
	t.Helper()
	dir, scratch, _ := applianceInitFixture(t)
	if _, _, err := applianceInit(context.Background(), dir, scratch, netip.MustParseAddr("192.168.1.20"), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, applianceConfig)
}

func addressList(values ...string) []netip.Addr {
	var out []netip.Addr
	for _, value := range values {
		out = append(out, netip.MustParseAddr(value))
	}
	return out
}

func mustConfig(t *testing.T, path string) server.Config {
	t.Helper()
	cfg, err := readServerConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// legacyAppliance turns the fixture into one set up before the server CA: its
// certificate is the only trust anchor and no CA exists.
func legacyAppliance(t *testing.T, path string) {
	t.Helper()
	cfg := mustConfig(t, path)
	if err := os.RemoveAll(filepath.Dir(cfg.ServerCAFile)); err != nil {
		t.Fatal(err)
	}
	cfg.ServerCAFile = ""
	if err := publishConfiguration(path, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestApplianceAddressKeepsAFittingServer(t *testing.T) {
	path := addressFixture(t)
	before := mustRead(t, path)
	// A second address is no reason to move while the configured one is there.
	report, err := applianceAddress(path, addressList("192.168.1.20", "10.0.0.9"), false, time.Now().UTC())
	if err != nil || report.Changed || report.ServerCA256 == "" || !bytes.Equal(before, mustRead(t, path)) {
		t.Fatalf("changed without need: %+v %v", report, err)
	}
}

func TestApplianceAddressCarriesConfigurationAndCertificateAlong(t *testing.T) {
	path := addressFixture(t)
	now := time.Now().UTC()
	old := mustConfig(t, path)
	first, err := old.AgentEndpoint(now)
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"192.168.7.4", "10.1.2.3", "192.168.1.20"} {
		report, err := applianceAddress(path, addressList(ip, "fd00::5"), false, now)
		if err != nil || !report.Changed || report.ListenIP != ip {
			t.Fatalf("%s: %+v %v", ip, report, err)
		}
		cfg := mustConfig(t, path)
		if cfg.Listen != ip+":9300" || cfg.WebListen != ip+":9301" || cfg.BrowserOrigin != "https://"+ip+":9301" {
			t.Fatalf("addresses not carried along: %s %s %s", cfg.Listen, cfg.WebListen, cfg.BrowserOrigin)
		}
		// AgentEndpoint verifies the new certificate against CA and address.
		endpoint, err := cfg.AgentEndpoint(now)
		if err != nil || !bytes.Equal(endpoint.ServerCAPEM, first.ServerCAPEM) || len(endpoint.URLs) != 1 || endpoint.URLs[0] != "https://"+ip+":9300" {
			t.Fatalf("agents would lose the server: %v %v", endpoint.URLs, err)
		}
		// Everything else stays as it was.
		cfg.Listen, cfg.WebListen, cfg.BrowserOrigin, cfg.CertificateFile, cfg.KeyFile = old.Listen, old.WebListen, old.BrowserOrigin, old.CertificateFile, old.KeyFile
		got, _ := json.Marshal(cfg)
		want, _ := json.Marshal(old)
		if !bytes.Equal(got, want) {
			t.Fatal("unrelated configuration changed")
		}
	}
	bundles, err := filepath.Glob(filepath.Join(filepath.Dir(path), "web-tls-*"))
	if err != nil || len(bundles) != 1 {
		t.Fatalf("superseded certificates left: %v", bundles)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("configuration mode %v %v", info, err)
	}
}

func TestApplianceAddressChangesNothingWithoutOneClearAddress(t *testing.T) {
	path := addressFixture(t)
	before := mustRead(t, path)
	for _, addrs := range [][]netip.Addr{nil, addressList("203.0.113.5"), addressList("10.0.0.2", "192.168.7.4")} {
		if _, err := applianceAddress(path, addrs, false, time.Now().UTC()); err == nil || !bytes.Equal(before, mustRead(t, path)) {
			t.Fatalf("moved to an unclear address: %v %v", addrs, err)
		}
	}
	// A certificate of the operator is never replaced.
	cfg := mustConfig(t, path)
	cfg.CertificateFile = "/etc/own/server.pem"
	if err := publishConfiguration(path, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := applianceAddress(path, addressList("192.168.7.4"), false, time.Now().UTC()); err == nil {
		t.Fatal("foreign certificate replaced")
	}
}

func TestApplianceAddressLeavesOldAppliancesUntilTheySwitch(t *testing.T) {
	now := time.Now().UTC()
	path := addressFixture(t)
	legacyAppliance(t, path)
	before := mustRead(t, path)
	report, err := applianceAddress(path, addressList("192.168.1.20"), false, now)
	if err != nil || report.Changed || report.ServerCA256 != "" || !bytes.Equal(before, mustRead(t, path)) {
		t.Fatalf("switched without being asked: %+v %v", report, err)
	}
	report, err = applianceAddress(path, addressList("192.168.1.20"), true, now)
	if err != nil || !report.Changed || report.ServerCA256 == "" {
		t.Fatalf("not switched on purpose: %+v %v", report, err)
	}
	if again, err := applianceAddress(path, addressList("192.168.1.20"), true, now); err != nil || again.Changed || again.ServerCA256 != report.ServerCA256 {
		t.Fatalf("second switch changed something: %+v %v", again, err)
	}
	// At a new address the old certificate is useless, so the CA comes along.
	moved := addressFixture(t)
	legacyAppliance(t, moved)
	if _, err = applianceAddress(moved, addressList("192.168.7.4"), false, now); err != nil {
		t.Fatal(err)
	}
	if _, err = mustConfig(t, moved).AgentEndpoint(now); err != nil {
		t.Fatal(err)
	}
	// The first certificate stays on disk.
	if _, err = os.Stat(filepath.Join(filepath.Dir(moved), applianceTLSBundle, "server.pem")); err != nil {
		t.Fatal(err)
	}
}

func TestApplianceAddressRenewsEarlyAndSurvivesADamagedCA(t *testing.T) {
	path := addressFixture(t)
	soon := time.Now().UTC().Add(2*365*24*time.Hour - serverLeafReserve + time.Hour)
	report, err := applianceAddress(path, addressList("192.168.1.20"), false, soon)
	if err != nil || !report.Changed {
		t.Fatalf("certificate not renewed: %+v %v", report, err)
	}
	if err = os.Remove(filepath.Join(filepath.Dir(path), applianceServerCA, "ca-key.pem")); err != nil {
		t.Fatal(err)
	}
	later := soon.Add(2*365*24*time.Hour - serverLeafReserve + time.Hour)
	before := mustRead(t, path)
	if report, err = applianceAddress(path, addressList("192.168.1.20"), false, later); err != nil || report.Changed || !bytes.Equal(before, mustRead(t, path)) {
		t.Fatalf("damaged CA stops a working server: %+v %v", report, err)
	}
	// A lost CA is never silently replaced: agents trust the old one.
	if _, err = applianceAddress(path, addressList("192.168.7.4"), false, later); err == nil || !bytes.Equal(before, mustRead(t, path)) {
		t.Fatal("moved without the CA")
	}
	if err = os.RemoveAll(filepath.Join(filepath.Dir(path), applianceServerCA)); err != nil {
		t.Fatal(err)
	}
	if _, err = applianceAddress(path, addressList("192.168.7.4"), false, later); err == nil {
		t.Fatal("lost CA replaced")
	}
}

func TestApplianceAddressCommand(t *testing.T) {
	path := addressFixture(t)
	previous := interfaceAddrs
	t.Cleanup(func() { interfaceAddrs = previous })
	interfaceAddrs = func() ([]netip.Addr, error) { return addressList("192.168.7.4"), nil }
	out := &bytes.Buffer{}
	if err := run(context.Background(), []string{"appliance-address", "--config", path}, out); err != nil || !strings.Contains(out.String(), `"listen_ip":"192.168.7.4"`) || strings.Contains(out.String(), "PRIVATE") {
		t.Fatalf("%v %s", err, out)
	}
	for _, args := range [][]string{{}, {"--config", "server.json"}, {"--config", filepath.Join(filepath.Dir(path), "other.json")}, {"--config", path, "extra"}} {
		if err := run(context.Background(), append([]string{"appliance-address"}, args...), out); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestReplacePrivateFileLeavesNoCopies(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private files unsupported")
	}
	path := addressFixture(t)
	if err := replacePrivateFile(path, []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".server.json-*")); len(left) != 0 {
		t.Fatal("temporary configuration left behind", left)
	}
}

func TestApplianceAddressTakesRenewedCertificatesOver(t *testing.T) {
	dir, scratch, _ := applianceInitFixture(t)
	now := time.Now().UTC()
	_, notice, err := applianceInit(context.Background(), dir, scratch, netip.MustParseAddr("192.168.1.20"), now)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, applianceConfig)
	addrs := addressList("192.168.1.20")
	old := mustConfig(t, path)
	mark, next := filepath.Join(dir, server.RenewMark), filepath.Join(dir, server.NextIssuer)

	if err = os.WriteFile(mark, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := applianceAddress(path, addrs, false, now)
	cfg := mustConfig(t, path)
	if _, markErr := os.Lstat(mark); err != nil || !report.Changed || cfg.CertificateFile == old.CertificateFile || cfg.ServerCAFile != old.ServerCAFile || markErr == nil {
		t.Fatalf("server certificate not renewed: %+v %v", report, err)
	}
	if _, err = cfg.AgentEndpoint(now); err != nil {
		t.Fatal(err)
	}

	key := filepath.Join(dir, "paper")
	if err = os.WriteFile(key, []byte(noticeRecovery.FindStringSubmatch(notice)[1]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = pki.IssueIntermediate(filepath.Join(dir, "root-ca"), key, filepath.Join(old.ClientIssuer.RequestDir, "request.pem"), next); err != nil {
		t.Fatal(err)
	}
	if _, err = applianceAddress(path, addrs, false, now); err != nil {
		t.Fatal(err)
	}
	renewed := mustConfig(t, path)
	if renewed.ClientIssuer.CertificateFile == old.ClientIssuer.CertificateFile || renewed.ClientIssuer.RequestDir != old.ClientIssuer.RequestDir || renewed.CertificateFile != cfg.CertificateFile {
		t.Fatal("issuer not taken over", renewed.ClientIssuer)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(mustRead(t, renewed.ClientCAFile))
	if _, err = pki.LoadIntermediate(renewed.ClientIssuer.RequestDir, renewed.ClientIssuer.IdentityFile, renewed.ClientIssuer.CertificateFile, roots, time.Now()); err != nil {
		t.Fatal(err)
	}

	// One that does not belong here changes nothing and does not stop the start.
	before := mustRead(t, path)
	if err = os.Mkdir(next, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(next, "intermediate.pem"), mustRead(t, renewed.ServerCAFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = applianceAddress(path, addrs, false, now); err != nil || !bytes.Equal(before, mustRead(t, path)) {
		t.Fatal("foreign issuer", err)
	}
	if _, err = os.Lstat(next); err == nil {
		t.Fatal("foreign issuer kept")
	}
}
