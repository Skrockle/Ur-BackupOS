package server

import (
	"context"
	"crypto/x509"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

// issuerFixture lays out the client PKI of an appliance and returns the key on
// paper that opens its root.
func issuerFixture(t *testing.T, dir string) (issuer ClientIssuer, roots *x509.CertPool, paper string) {
	t.Helper()
	at := func(name string) string { return filepath.Join(dir, name) }
	work := t.TempDir()
	if err := os.Chmod(work, 0o700); err != nil {
		t.Fatal(err)
	}
	recovery := filepath.Join(work, "recovery")
	for _, err := range []error{
		secrets.InitializeIdentity(recovery), secrets.InitializeIdentity(at("appliance-key")),
		pki.InitializeRoot(at("root-ca"), filepath.Join(recovery, "recipient.txt")),
		pki.CreateIntermediateRequest(at("intermediate-request"), at("appliance-key/recipient.txt")),
		pki.IssueIntermediate(at("root-ca"), filepath.Join(recovery, "identity.txt"), at("intermediate-request/request.pem"), at("intermediate")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.ReadFile(at("root-ca/ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	roots = x509.NewCertPool()
	roots.AppendCertsFromPEM(root)
	if paper, err = secrets.ReadIdentity(filepath.Join(recovery, "identity.txt")); err != nil {
		t.Fatal(err)
	}
	return ClientIssuer{at("intermediate-request"), at("appliance-key/identity.txt"), at("intermediate/intermediate.pem")}, roots, paper
}

// attachSyntheticCertificates gives the browser probes every row and form.
func attachSyntheticCertificates(t *testing.T, f *browserFixture) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	issuer, roots, _ := issuerFixture(t, dir)
	bundle := filepath.Join(dir, "web-tls")
	certificate, _, err := func() (certificate, key []byte, err error) {
		if err = errors.Join(os.Mkdir(bundle, 0o700), pki.InitializeServerCA(filepath.Join(dir, "server-ca"), time.Now().UTC())); err != nil {
			return nil, nil, err
		}
		return pki.IssueServer(filepath.Join(dir, "server-ca"), netip.MustParseAddr("192.168.1.20"), nil, time.Now().UTC())
	}()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(bundle, "server.pem"), certificate, 0o600); err != nil {
		t.Fatal(err)
	}
	f.server.browser.certificates = newCertificateOwner(Config{CertificateFile: filepath.Join(bundle, "server.pem"), ServerCAFile: filepath.Join(dir, "server-ca", "ca.pem"), ClientCAFile: filepath.Join(dir, "root-ca", "ca.pem"), ClientIssuer: &issuer, PowerSpoolDir: "/x"}, nil, roots)
}

func TestExpiredIssuerDoesNotKeepTheServerDown(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	c, roots, _ := issuerFixture(t, dir)
	later := time.Now().Add(400 * 24 * time.Hour)
	if _, err := pki.LoadIntermediate(c.RequestDir, c.IdentityFile, c.CertificateFile, roots, later); err == nil {
		t.Fatal("test needs an expired issuer")
	}
	issuer, err := loadIssuer(c, roots, later)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = issuer.IssueClient(nil, time.Hour, later); err == nil {
		t.Fatal("expired issuer still signs")
	}
	if _, err = loadIssuer(c, x509.NewCertPool(), later); err == nil {
		t.Fatal("foreign issuer accepted")
	}
	if _, err = loadIssuer(c, x509.NewCertPool(), time.Now()); err == nil {
		t.Fatal("foreign issuer accepted")
	}
}

func TestCertificatesAreShownAndRenewed(t *testing.T) {
	f, _ := powerFixture(t)
	ui := f.server.browser
	dir, keys := t.TempDir(), t.TempDir()
	for _, d := range []string{dir, keys} {
		if err := os.Chmod(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	issuer, roots, paper := issuerFixture(t, dir)
	recipient, err := secrets.RecipientOf(paper)
	if err != nil {
		t.Fatal(err)
	}
	recovery := filepath.Join(keys, "recipient.txt")
	if err = os.WriteFile(recovery, []byte(recipient+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = pki.InitializeServerCA(filepath.Join(dir, "server-ca"), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(dir, "server-ca", "ca.pem")
	ui.certificates = newCertificateOwner(Config{CertificateFile: filepath.Join(dir, "web-tls", "server.pem"), ServerCAFile: ca, ClientCAFile: filepath.Join(dir, "root-ca", "ca.pem"), ClientIssuer: &issuer, PowerSpoolDir: "/x"}, nil, roots)
	ui.config = &configHandoff{dir: dir, spool: dir, store: f.server.state, keyDir: keys, recipient: recovery, free: freeSpace}
	admin := catalogBrowserLogin(t, f, "admin")
	post := func(path string, v url.Values) (int, string) {
		v.Set("csrf", admin.csrf)
		return catalogBrowserCall(t, f, admin, "POST", certificatesPath+"/"+path, v)
	}
	code, body := catalogBrowserCall(t, f, admin, "GET", certificatesPath, nil)
	for _, want := range []string{"Server certificate", "Not readable", "Issuing", "With the key on paper", certificateFingerprint(ca), "Renew and restart management"} {
		if code != 200 || !strings.Contains(body, want) {
			t.Fatal(code, "missing ", want, body)
		}
	}
	want, _ := os.ReadFile(ca)
	if code, body = catalogBrowserCall(t, f, admin, "GET", certificatesPath+"/server-ca.pem", nil); code != 200 || body != string(want) || strings.Contains(body, "PRIVATE") {
		t.Fatal(code, body)
	}
	next := filepath.Join(dir, NextIssuer)
	other := filepath.Join(keys, "other")
	if err = secrets.InitializeIdentity(other); err != nil {
		t.Fatal(err)
	}
	foreign, _ := secrets.ReadIdentity(filepath.Join(other, "identity.txt"))
	for _, key := range []string{"", "x", foreign} {
		if code, _ = post("issuer", url.Values{"key": {key}, "code": {""}}); code != 422 {
			t.Fatal("wrong key", code)
		}
	}
	if _, err = os.Lstat(next); err == nil || ui.power.waiting() {
		t.Fatal("wrong key had an effect")
	}
	if code, body = post("issuer", url.Values{"key": {strings.ToLower(paper[:20]) + " " + paper[20:]}, "code": {""}}); code != 200 || !strings.Contains(body, "The restart has been requested") {
		t.Fatal(code, body)
	}
	if _, err = pki.LoadIntermediate(issuer.RequestDir, issuer.IdentityFile, filepath.Join(next, "intermediate.pem"), roots, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(filepath.Join(keys, issuerKeyFile)); err == nil {
		t.Fatal("key on paper kept")
	}
	if action := ui.power.pending.action; action != hostpower.RestartServer {
		t.Fatal(action)
	}
	if code, _ = post("issuer", url.Values{"key": {paper}, "code": {""}}); code != 409 {
		t.Fatal("second renewal", code)
	}
	if status, problem := ui.power.cancel(context.Background(), state.LocalVaultCaller()); problem != "" {
		t.Fatal(status, problem)
	}
	if code, body = post("renew", url.Values{}); code != 200 || !strings.Contains(body, "Renew the server certificate?") {
		t.Fatal(code, body)
	}
	if ui.certificates.staged(RenewMark) {
		t.Fatal("the question alone had an effect")
	}
	if code, body = post("renew/start", url.Values{}); code != 200 || !ui.certificates.staged(RenewMark) || !ui.power.waiting() {
		t.Fatal(code, body)
	}
	_, audit := catalogBrowserCall(t, f, admin, "GET", "/admin/audit", nil)
	for _, want := range []string{"Renew server certificate", "Renew issuing for computers"} {
		if !strings.Contains(audit, want) {
			t.Fatal("missing ", want)
		}
	}
	auditor := catalogBrowserLogin(t, f, "auditor")
	if code, _ = catalogBrowserCall(t, f, auditor, "GET", certificatesPath, nil); code != 403 {
		t.Fatal("open to other roles", code)
	}
}

func TestExpiringCertificateIsAnOpenPoint(t *testing.T) {
	f, _ := powerFixture(t)
	ui := f.server.browser
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	issuer, roots, _ := issuerFixture(t, dir)
	ui.certificates = &certificateOwner{dir: dir, roots: roots, issuer: &issuer, list: []certificateEntry{certificateFile("issuer", "Ausstellung für Rechner", issuer.CertificateFile)}}
	v := browserView{CanManage: true}
	now := time.Now()
	if _, ok := ui.certificatePoint(v, now); ok {
		t.Fatal("too early")
	}
	// Computers that are off for 30 days need an issuer that outlasts them.
	if _, ok := ui.certificatePoint(v, now.Add(300*24*time.Hour)); ok {
		t.Fatal("too early")
	}
	if _, ok := ui.certificatePoint(v, now.Add(306*24*time.Hour)); !ok {
		t.Fatal("too late for a computer that is switched off")
	}
	point, ok := ui.certificatePoint(v, now.Add(340*24*time.Hour))
	if !ok || point.Href != certificatesPath || !strings.Contains(point.Text, "läuft ab") {
		t.Fatal(point)
	}
	if point, _ = ui.certificatePoint(v, now.Add(370*24*time.Hour)); !strings.Contains(point.Text, "abgelaufen") {
		t.Fatal(point)
	}
}
