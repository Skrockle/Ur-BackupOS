package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

func TestAgentRenewalRotatesThroughIntermediate(t *testing.T) {
	rootPEM, issuer := twoTierIssuer(t)
	f := browserFixtureWithConfig(t, false, false, func(c *Config) {
		existing, err := os.ReadFile(c.ClientCAFile)
		if err != nil {
			t.Fatal(err)
		}
		combined := filepath.Join(filepath.Dir(issuer.RequestDir), "client-ca.pem")
		if err := os.WriteFile(combined, append(existing, rootPEM...), 0600); err != nil {
			t.Fatal(err)
		}
		c.ClientCAFile = combined
		c.ClientIssuer = issuer
	})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(f.ca.certPEM)
	client := func(cert tls.Certificate) *http.Client {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}}
		t.Cleanup(tr.CloseIdleConnections)
		return &http.Client{Transport: tr, Timeout: 5 * time.Second}
	}
	post := func(c *http.Client, path string, body any) (int, []byte) {
		t.Helper()
		data, _ := json.Marshal(body)
		r, _ := http.NewRequest("POST", f.URL+path, strings.NewReader(string(data)))
		r.Header.Set("Content-Type", "application/json")
		res, err := c.Do(r)
		if err != nil {
			return 0, nil
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}
	csr := func(key *ecdsa.PrivateKey) string {
		der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "agent"}}, key)
		if err != nil {
			t.Fatal(err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
	}
	agentOld := client(f.peers["agent"].cert)
	newKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	// Only agents renew.
	if status, _ := post(client(f.peers["operator"].cert), "/api/v1/agent/renew", map[string]string{"csr_pem": csr(newKey)}); status != 403 {
		t.Fatal("operator renewed", status)
	}
	if status, _ := post(agentOld, "/api/v1/agent/renew", map[string]string{"csr_pem": "garbage"}); status != 400 {
		t.Fatal("garbage CSR accepted", status)
	}
	status, body := post(agentOld, "/api/v1/agent/renew", map[string]string{"csr_pem": csr(newKey)})
	var renewed struct {
		Certificate string    `json:"certificate_pem"`
		Token       string    `json:"token"`
		NotAfter    time.Time `json:"not_after"`
	}
	if status != 200 || json.Unmarshal(body, &renewed) != nil || renewed.Token == "" || strings.Count(renewed.Certificate, "BEGIN CERTIFICATE") != 2 {
		t.Fatal("renewal", status)
	}
	if strings.Contains(string(body), "PRIVATE KEY") {
		t.Fatal("private key in renewal response")
	}
	if left := time.Until(renewed.NotAfter); left > 24*time.Hour {
		t.Fatal("agent from before got a certificate that it refuses", left)
	}
	// Only one rotation may be pending per identity (it expires after 5 min).
	if status, _ := post(agentOld, "/api/v1/agent/renew", map[string]string{"csr_pem": csr(newKey)}); status != 403 {
		t.Fatal("second pending rotation", status)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(newKey)
	newCert, err := tls.X509KeyPair([]byte(renewed.Certificate), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		t.Fatal(err)
	}
	agentNew := client(newCert)
	if status, body := post(agentNew, "/api/v1/identities/enroll", map[string]string{"token": renewed.Token}); status != 200 || !strings.Contains(string(body), `"id":"agent"`) {
		t.Fatal("enroll renewed certificate", status, string(body))
	}
	// Rotation revoked the old credential.
	if status, _ := post(agentOld, "/api/v1/agent/renew", map[string]string{"csr_pem": csr(newKey)}); status == 200 {
		t.Fatal("old credential still valid after rotation")
	}
	// A fresh certificate cannot renew again at once.
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if status, _ := post(agentNew, "/api/v1/agent/renew", map[string]string{"csr_pem": csr(other)}); status != http.StatusTooEarly {
		t.Fatal("immediate re-renewal", status)
	}
}

func TestOverviewWarnsAboutExpiringAgentCertificates(t *testing.T) {
	f := browserFixtureWithConfig(t, false, false, nil)
	var caller state.VaultCaller
	for fp, p := range f.server.browser.bindings {
		caller = state.VaultCaller{Principal: p, Fingerprint: fp, Bootstrap: true}
	}
	v := browserView{Principal: caller.Principal, CanManage: true}
	db, err := sql.Open("sqlite", filepath.Join(f.server.state.Directory(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// 28 of 30 days are over.
	now := time.Now().Unix()
	if _, err = db.Exec("UPDATE identity_credentials SET not_before=?,not_after=? WHERE identity_id='agent'", now-28*86400, now+2*86400); err != nil {
		t.Fatal(err)
	}
	if err := f.server.browser.overview(context.Background(), &v, caller); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.Notice, "Ausweis eines Rechners") {
		t.Fatal("no expiry warning", v.Notice)
	}
	n, err := f.server.state.AgentCredentialsExpiring(context.Background(), time.Now().Add(-24*time.Hour))
	if err != nil || n != 0 {
		t.Fatal("certificate counted as expiring too early", n, err)
	}
	if n, err := f.server.state.AgentCredentialsExpiring(context.Background(), time.Now().Add(72*time.Hour)); err != nil || n != 1 {
		t.Fatal("expired agent certificate not counted", n, err)
	}
}
