package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/acmecert"
	"ur-backupos/internal/hostpower"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
)

const (
	certificatesPath = "/admin/system/certificates"

	// RenewMark next to the configuration asks the next start for a new server
	// certificate, NextIssuer holds a renewed issuer until then. Both are taken
	// over by "urbackupos-server appliance-address", the only writer of the
	// configuration.
	RenewMark  = "renew-server-certificate"
	NextIssuer = "intermediate-next"

	issuerKeyFile   = "issuer-key"
	certificateSoon = 30 * 24 * time.Hour
)

// certificateNotice is how long before its end a certificate needs attention.
// The issuer needs the lifetime it gives to computers on top: one that is
// switched off meanwhile holds a certificate that ends with the old issuer.
func certificateNotice(key string) time.Duration {
	if key == "issuer" {
		return certificateSoon + access.MaxAgentLifetime
	}
	return certificateSoon
}

type certificateEntry struct {
	key, label string
	read       func() (*x509.Certificate, error)
}

func certificateFile(key, label, path string) certificateEntry {
	return certificateEntry{key, label, func() (*x509.Certificate, error) {
		data, err := spool.Read(path, 64<<10)
		if err != nil {
			return nil, err
		}
		block, _ := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, errors.New("no certificate")
		}
		return x509.ParseCertificate(block.Bytes)
	}}
}

// certificateList names every certificate the appliance depends on.
func certificateList(cfg Config, web *acmecert.Manager) []certificateEntry {
	list := []certificateEntry{certificateFile("server", "Serverzertifikat", cfg.CertificateFile)}
	if web != nil {
		list = append(list, certificateEntry{"web", "Webzertifikat", func() (*x509.Certificate, error) { return currentCertificate(web.Current()) }})
	}
	if cfg.ServerCAFile != "" {
		list = append(list, certificateFile("server-ca", "Zertifizierungsstelle der Appliance", cfg.ServerCAFile))
	}
	if cfg.ClientIssuer != nil {
		list = append(list, certificateFile("issuer", "Ausstellung für Rechner", cfg.ClientIssuer.CertificateFile))
	}
	return append(list, certificateFile("client-ca", "Zertifizierungsstelle der Rechner", cfg.ClientCAFile))
}

func currentCertificate(c *tls.Certificate) (*x509.Certificate, error) {
	if c == nil || len(c.Certificate) == 0 {
		return nil, errors.New("no certificate")
	}
	return x509.ParseCertificate(c.Certificate[0])
}

// loadIssuer also accepts an issuer that has expired but is valid otherwise.
// It signs nothing any more, yet the server has to start: only its console can
// renew it, and restores need no issuer.
func loadIssuer(c ClientIssuer, roots *x509.CertPool, now time.Time) (*pki.Intermediate, error) {
	issuer, err := pki.LoadIntermediate(c.RequestDir, c.IdentityFile, c.CertificateFile, roots, now)
	if err == nil {
		return issuer, nil
	}
	cert, readErr := certificateFile("", "", c.CertificateFile).read()
	if readErr != nil || now.Before(cert.NotAfter) {
		return nil, err
	}
	return pki.LoadIntermediate(c.RequestDir, c.IdentityFile, c.CertificateFile, roots, cert.NotAfter.Add(-time.Minute))
}

type certificateOwner struct {
	list    []certificateEntry
	dir     string // of the appliance configuration; empty: nothing to renew here
	issuer  *ClientIssuer
	roots   *x509.CertPool
	ownCA   string // the CA browsers and agents trust
	renewal bool   // the server certificate comes from ownCA
}

func newCertificateOwner(cfg Config, web *acmecert.Manager, roots *x509.CertPool) *certificateOwner {
	o := &certificateOwner{list: certificateList(cfg, web), roots: roots, ownCA: cfg.ServerCAFile}
	// Only the layout that the appliance made itself can be renewed.
	dir := filepath.Dir(filepath.Dir(cfg.CertificateFile))
	if cfg.PowerSpoolDir == "" || cfg.ServerCAFile != filepath.Join(dir, "server-ca", "ca.pem") {
		return o
	}
	o.dir, o.renewal = dir, true
	if c := cfg.ClientIssuer; c != nil && filepath.Dir(c.RequestDir) == dir && filepath.Dir(filepath.Dir(c.CertificateFile)) == dir {
		o.issuer = c
	}
	return o
}

func (o *certificateOwner) staged(name string) bool {
	if o.dir == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(o.dir, name))
	return err == nil
}

// issue signs a new issuer for the key that is already here. The root key opens
// only with the key on paper, which lies in memory for that moment.
func (o *certificateOwner) issue(ctx context.Context, store *state.Store, keyDir, key string, now time.Time) error {
	next, file := filepath.Join(o.dir, NextIssuer), filepath.Join(keyDir, issuerKeyFile)
	defer os.Remove(file)
	if err := errors.Join(writeSecret(file, key+"\n"), os.RemoveAll(next)); err != nil {
		return err
	}
	err := store.AuditedPKI(ctx, "intermediate", filepath.Join(o.dir, "root-ca"), file, filepath.Join(o.issuer.RequestDir, "request.pem"), next, "")
	if err == nil {
		_, err = pki.LoadIntermediate(o.issuer.RequestDir, o.issuer.IdentityFile, filepath.Join(next, "intermediate.pem"), o.roots, now)
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(next))
	}
	return nil
}

type browserCertificatesView struct {
	Rows              []browserCertificateRow
	Ask               bool
	CanIssue, Code    bool
	ServerNext, Later bool // replaced at the next start; Later: something is
	Waiting           bool // that start is already requested
	Fingerprint       string
}

type browserCertificateRow struct {
	Name, Until, State, Tag, Renewal string
	Renew, Download                  bool
}

func certificateFields(path string) ([]string, bool) {
	return []string{"csrf", "code", "key"}, path == certificatesPath+"/issuer"
}

func (b *browserUI) certificatesPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Zertifikate benötigen Administratorrechte.")
		return
	}
	step := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, certificatesPath), "/")
	reads := step == "" || step == "server-ca.pem"
	if reads != (r.Method == http.MethodGet) || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Zertifikate"
	v.Section = "certificates"
	o := b.certificates
	view := &browserCertificatesView{}
	v.Certificates = view
	status, now := http.StatusOK, time.Now().UTC()
	manage := o.dir != "" && b.power != nil && !b.recovery
	switch {
	case step == "":
	case step == "server-ca.pem" && o.ownCA != "":
		data, err := privatefs.ReadPrivate(o.ownCA, 16<<10)
		if err != nil {
			fail(http.StatusServiceUnavailable, "Das Zertifikat ist gerade nicht lesbar.")
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		w.Header().Set("Content-Disposition", `attachment; filename="ur-backupos-ca.pem"`)
		_, _ = w.Write(data)
		return
	case step == "renew" && manage:
		view.Ask = true
	case step == "renew/start" && manage:
		if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "certificate-server"}) != nil {
			status, v.Error = http.StatusServiceUnavailable, systemNotRecorded
		} else if spool.Write(filepath.Join(o.dir, RenewMark), now, 0o600) != nil {
			status, v.Error = http.StatusServiceUnavailable, "Anfrage konnte nicht abgelegt werden."
		} else {
			status, v.Error = b.power.start(r.Context(), c, v.Principal.ID, hostpower.RestartServer)
		}
	case step == "issuer" && manage && b.canIssue():
		if status, v.Error = b.renewIssuer(r, c, v, now); v.Error == "" {
			status, v.Error = b.power.start(r.Context(), c, v.Principal.ID, hostpower.RestartServer)
		}
	default:
		fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
		return
	}
	view.CanIssue, view.Code = manage && b.canIssue(), v.Accounts
	issuerNext := o.staged(NextIssuer)
	view.ServerNext = o.staged(RenewMark)
	view.Later = view.ServerNext || issuerNext
	view.Waiting = b.power != nil && b.power.waiting()
	if o.ownCA != "" {
		view.Fingerprint = certificateFingerprint(o.ownCA)
	}
	for _, e := range o.list {
		row := browserCertificateRow{Name: v.Text(e.label), Renewal: "–", Until: "–"}
		cert, err := e.read()
		if err != nil {
			row.State, row.Tag = v.Text("Nicht lesbar"), "failed"
			view.Rows = append(view.Rows, row)
			continue
		}
		row.Until = v.Date(cert.NotAfter)
		switch left := cert.NotAfter.Sub(now); {
		case left <= 0:
			row.State, row.Tag = v.Text("Abgelaufen"), "failed"
		case left <= certificateNotice(e.key):
			row.State, row.Tag = v.Text("Läuft bald ab"), "failed"
		default:
			row.State = v.Text("Gültig")
		}
		switch e.key {
		case "server":
			row.Renew = manage && !view.ServerNext
			if o.renewal {
				row.Renewal = v.Text("Automatisch")
			}
		case "web":
			row.Renewal = v.Text("Automatisch")
		case "issuer":
			row.Renewal = v.Text("Mit dem Schlüssel vom Papier")
		case "server-ca":
			row.Download = true
		}
		if e.key == "server" && view.ServerNext || e.key == "issuer" && issuerNext {
			row.State, row.Tag = v.Text("Wird beim nächsten Start der Verwaltung ersetzt"), "attention"
		}
		view.Rows = append(view.Rows, row)
	}
	b.render(w, status, v)
}

func (b *browserUI) canIssue() bool {
	return b.certificates.issuer != nil && b.config != nil && b.config.keyDir != "" && b.config.recipient != ""
}

func (b *browserUI) renewIssuer(r *http.Request, c state.VaultCaller, v browserView, now time.Time) (int, string) {
	h := b.config
	if b.power.waiting() || !h.upload.TryLock() {
		return http.StatusConflict, "Dieser Schritt ist gerade nicht möglich."
	}
	defer h.upload.Unlock()
	if status, problem := h.checkKey(r.PostForm.Get("key")); problem != "" {
		return status, problem
	}
	proven := v.Accounts || (r.TLS != nil && len(r.TLS.PeerCertificates) != 0)
	if !proven || (v.Accounts && b.store.ConfirmConsoleCode(r.Context(), c.Fingerprint, r.PostForm.Get("code"), now) != nil) {
		return http.StatusUnauthorized, "Der Code stimmt nicht oder wurde schon benutzt. Den nächsten Code aus der App eingeben."
	}
	change := state.SystemChange{Subject: "certificate-issuer"}
	if b.store.RequestSystemChange(r.Context(), c, change) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	key := strings.ToUpper(strings.Join(strings.Fields(r.PostForm.Get("key")), ""))
	err := b.certificates.issue(r.Context(), b.store, h.keyDir, key, now)
	_ = b.store.CompleteSystemChange(r.Context(), v.Principal.ID, change, err == nil, now)
	if err != nil {
		return http.StatusServiceUnavailable, "Das neue Zertifikat konnte nicht ausgestellt werden."
	}
	return http.StatusOK, ""
}

// certificatePoint is the open point on the overview for the certificate that
// ends first.
func (b *browserUI) certificatePoint(v browserView, now time.Time) (browserOpenPoint, bool) {
	if b.certificates == nil || !v.CanManage {
		return browserOpenPoint{}, false
	}
	var first *x509.Certificate
	label := ""
	for _, e := range b.certificates.list {
		if e.key == "issuer" && b.certificates.staged(NextIssuer) {
			continue
		}
		if cert, err := e.read(); err == nil && cert.NotAfter.Sub(now) <= certificateNotice(e.key) && (first == nil || cert.NotAfter.Before(first.NotAfter)) {
			first, label = cert, e.label
		}
	}
	if first == nil {
		return browserOpenPoint{}, false
	}
	text := v.Text("Zertifikat läuft ab")
	if !now.Before(first.NotAfter) {
		text = v.Text("Zertifikat abgelaufen")
	}
	return browserOpenPoint{State: "attention", Text: text + ": " + v.Text(label), Detail: v.Text("Gültig bis") + " " + v.Date(first.NotAfter), Href: certificatesPath}, true
}
