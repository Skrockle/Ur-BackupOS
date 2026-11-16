// AP03 infrastructure qualification against the real server service on the
// test appliance: cross-host mTLS enroll, replay denial, certificate
// rotation and permanent revocation over an SSH tunnel. Opt-in only: the
// test skips unless every URBACKUPOS_AP03_* variable is set. Synthetic test
// material only; no production wiring, no release and no backup-readiness
// claim.
package nativelab

import (
	"bytes"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/secrets"
)

type ap03Env struct {
	addr, token, rotateCert string
	admin, agent, rotate    tls.Certificate
	pool                    *x509.CertPool
}

func ap03Setup(t *testing.T) ap03Env {
	t.Helper()
	vals := map[string]string{}
	for _, n := range []string{"ADDR", "CACERT", "ADMIN_CERT", "ADMIN_KEY_AGE", "ADMIN_IDENTITY", "AGENT_CERT", "AGENT_KEY_AGE", "AGENT_IDENTITY", "ROTATE_CERT", "ROTATE_KEY_AGE", "TOKEN"} {
		v := os.Getenv("URBACKUPOS_AP03_" + n)
		if v == "" {
			t.Skipf("URBACKUPOS_AP03_%s not set; lab qualification opt-in required", n)
		}
		vals[n] = v
	}
	caPEM, err := os.ReadFile(vals["CACERT"])
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("lab CA pool rejected")
	}
	admin := ap03TLS(t, vals["ADMIN_CERT"], ap03Key(t, vals["ADMIN_KEY_AGE"], vals["ADMIN_IDENTITY"]))
	agent := ap03TLS(t, vals["AGENT_CERT"], ap03Key(t, vals["AGENT_KEY_AGE"], vals["AGENT_IDENTITY"]))
	rotate := ap03TLS(t, vals["ROTATE_CERT"], ap03Key(t, vals["ROTATE_KEY_AGE"], vals["AGENT_IDENTITY"]))
	return ap03Env{addr: vals["ADDR"], token: vals["TOKEN"], rotateCert: vals["ROTATE_CERT"], admin: admin, agent: agent, rotate: rotate, pool: pool}
}

func ap03Key(t *testing.T, keyAgePath, identityPath string) crypto.Signer {
	t.Helper()
	sealed, err := os.ReadFile(keyAgePath)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := os.ReadFile(identityPath)
	if err != nil {
		t.Fatal(err)
	}
	der, err := secrets.Unseal(sealed, strings.TrimSpace(string(identity)))
	if err != nil {
		t.Fatalf("age identity rejected: %v", err)
	}
	defer clear(der)
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		t.Fatalf("signing key rejected: %v", err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		t.Fatal("signing key profile rejected")
	}
	return signer
}

func ap03TLS(t *testing.T, certPath string, key crypto.Signer) tls.Certificate {
	t.Helper()
	pemBytes, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatal("certificate document rejected")
	}
	return tls.Certificate{Certificate: [][]byte{block.Bytes}, PrivateKey: key}
}

func ap03Client(e ap03Env, cert tls.Certificate) *http.Client {
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			RootCAs:      e.pool,
			MinVersion:   tls.VersionTLS13,
		}},
		Timeout: 15 * time.Second,
	}
}

func ap03Request(t *testing.T, client *http.Client, method, url string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, data
}

func TestAP03VMInfrastructureCertificateOperation(t *testing.T) {
	e := ap03Setup(t)
	base := "https://" + e.addr
	admin := ap03Client(e, e.admin)
	agent := ap03Client(e, e.agent)
	rotate := ap03Client(e, e.rotate)

	// Positive: cross-host administrator status over the tunnel.
	if code, _ := ap03Request(t, admin, http.MethodGet, base+"/api/v1/status", nil); code != http.StatusOK {
		t.Fatalf("administrator status over the tunnel: %d", code)
	}

	// Positive: the live TLS key consumes the invitation token atomically.
	code, body := ap03Request(t, agent, http.MethodPost, base+"/api/v1/identities/enroll", map[string]string{"token": e.token})
	if code != http.StatusOK {
		t.Fatalf("enroll: %d %s", code, body)
	}
	var enrolled struct {
		ID   string `json:"id"`
		Role string `json:"role"`
	}
	if err := json.Unmarshal(body, &enrolled); err != nil || enrolled.ID != "agent-ap03-1" || enrolled.Role != "agent" {
		t.Fatalf("enrolled principal mismatch: %s", body)
	}

	// Negative: replay of the consumed token.
	if code, _ := ap03Request(t, agent, http.MethodPost, base+"/api/v1/identities/enroll", map[string]string{"token": e.token}); code == http.StatusOK {
		t.Fatal("replayed invitation token accepted")
	}

	// Positive: authenticated identity read.
	if code, _ := ap03Request(t, agent, http.MethodGet, base+"/api/v1/identity", nil); code != http.StatusOK {
		t.Fatalf("identity read: %d", code)
	}

	// Positive: rotation prepared with the new certificate chain.
	rotatePEM, err := os.ReadFile(e.rotateCert)
	if err != nil {
		t.Fatal(err)
	}
	code, body = ap03Request(t, agent, http.MethodPost, base+"/api/v1/identities/rotate", map[string]string{"certificate_pem": string(rotatePEM)})
	if code != http.StatusOK {
		t.Fatalf("rotate: %d %s", code, body)
	}
	var prepared struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &prepared); err != nil || prepared.Token == "" {
		t.Fatalf("rotation invitation missing: %s", body)
	}

	// Positive: the new TLS key consumes the rotation invitation.
	if code, _ := ap03Request(t, rotate, http.MethodPost, base+"/api/v1/identities/enroll", map[string]string{"token": prepared.Token}); code != http.StatusOK {
		t.Fatalf("rotated enrollment: %d", code)
	}

	// Negative: the old binding is retired after the rotation.
	if code, _ := ap03Request(t, agent, http.MethodGet, base+"/api/v1/identity", nil); code == http.StatusOK {
		t.Fatal("old certificate binding still active")
	}

	// Positive: permanent revocation by the administrator.
	if code, body := ap03Request(t, admin, http.MethodPost, base+"/api/v1/identities/revoke", map[string]string{"id": "agent-ap03-1"}); code != http.StatusOK {
		t.Fatalf("revoke: %d %s", code, body)
	}

	// Negative: the revoked identity is denied.
	if code, _ := ap03Request(t, rotate, http.MethodGet, base+"/api/v1/identity", nil); code == http.StatusOK {
		t.Fatal("revoked identity still active")
	}
}
