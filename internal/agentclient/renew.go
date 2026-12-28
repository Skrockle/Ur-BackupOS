package agentclient

import (
	"bytes"
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/privatefs"
)

// RenewState reports what one renewal check did.
type RenewState string

const (
	RenewNotDue    RenewState = "not-due"
	RenewDone      RenewState = "renewed"
	RenewRecovered RenewState = "recovered"
)

// NotAfter reports when the live client certificate expires.
func (c *Client) NotAfter() time.Time {
	cert := c.current.Load()
	if cert == nil || cert.Leaf == nil {
		return time.Time{}
	}
	return cert.Leaf.NotAfter
}

func (c *Client) nextFile() string { return c.config.CertificateFile + ".next" }

// renewEvery keeps the time a computer may stay switched off close to the whole
// lifetime of its certificate.
const renewEvery = 24 * time.Hour

// Renew renews the client certificate every day, a short one once two thirds
// of its lifetime have passed (#105, stage 4). The key stays the same: the agent sends the CSR of
// its own request bundle, the server signs a new leaf with the appliance
// intermediate and prepares the rotation. The new chain is written to
// "<certificate>.next" before it is enrolled; only after a successful
// enrollment it replaces the certificate file and the live transport. A crash
// in between is repaired on the next call: a leftover ".next" that the
// server accepts is promoted, any other is removed.
func (c *Client) Renew(ctx context.Context, now time.Time) (RenewState, error) {
	if !c.renewing.CompareAndSwap(false, true) {
		return RenewNotDue, nil
	}
	defer c.renewing.Store(false)
	if _, err := os.Lstat(c.nextFile()); err == nil {
		accepted, rejected := c.probeNext(ctx, now)
		if accepted {
			return RenewRecovered, nil
		}
		if !rejected {
			// Network error, timeout or server trouble: the server may already
			// have switched to ".next", so keep it and ask again later.
			return "", ErrTransport
		}
		if err := os.Remove(c.nextFile()); err != nil {
			return "", ErrTransport
		}
	}
	live := c.current.Load()
	if live == nil || live.Leaf == nil {
		return "", ErrTransport
	}
	lifetime := live.Leaf.NotAfter.Sub(live.Leaf.NotBefore)
	if now.Before(live.Leaf.NotBefore.Add(min(lifetime*2/3, renewEvery))) {
		return RenewNotDue, nil
	}
	files, err := privatefs.ReadBundle(c.config.RequestDirectory, "client-request-v1", []string{"request.pem", "client-key.age"})
	if err != nil {
		return "", ErrTransport
	}
	type request struct {
		CSR  string `json:"csr_pem"`
		Long bool   `json:"long,omitempty"`
	}
	body, _ := json.Marshal(request{string(files["request.pem"]), true})
	data, err := c.exchange(ctx, "/api/v1/agent/renew", body, http.StatusOK, 16<<10)
	if err != nil {
		// A server from before the long certificates refuses the new field.
		body, _ = json.Marshal(request{CSR: string(files["request.pem"])})
		data, err = c.exchange(ctx, "/api/v1/agent/renew", body, http.StatusOK, 16<<10)
	}
	if err != nil {
		return "", err
	}
	var answer struct {
		Certificate string    `json:"certificate_pem"`
		Token       string    `json:"token"`
		NotAfter    time.Time `json:"not_after"`
	}
	if json.Unmarshal(data, &answer) != nil || answer.Token == "" || len(answer.Token) > 128 {
		return "", ErrTransport
	}
	next, err := c.certificateFor([]byte(answer.Certificate), live, now)
	if err != nil {
		return "", err
	}
	if err := writeNew(c.nextFile(), []byte(answer.Certificate)); err != nil {
		return "", ErrTransport
	}
	if err := c.enroll(ctx, next, answer.Token); err != nil {
		// The old credential stays valid; the next call removes ".next".
		return "", err
	}
	if err := c.promote(next); err != nil {
		return "", err
	}
	return RenewDone, nil
}

// certificateFor verifies a returned chain against the client roots and the
// live key, and returns it as a TLS identity with the same private key.
func (c *Client) certificateFor(chain []byte, live *tls.Certificate, now time.Time) (*tls.Certificate, error) {
	verified, err := access.VerifyAgentPEM(chain, c.clientRoots, now)
	if err != nil || !verified.Valid(now) {
		return nil, ErrTransport
	}
	var ders [][]byte
	rest := bytes.TrimSpace(chain)
	for len(rest) != 0 {
		block, r := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, ErrTransport
		}
		ders = append(ders, block.Bytes)
		rest = bytes.TrimSpace(r)
	}
	leaf, err := x509.ParseCertificate(ders[0])
	if err != nil {
		return nil, ErrTransport
	}
	signer, ok := live.PrivateKey.(crypto.Signer)
	if !ok {
		return nil, ErrTransport
	}
	got, err1 := x509.MarshalPKIXPublicKey(leaf.PublicKey)
	want, err2 := x509.MarshalPKIXPublicKey(signer.Public())
	if err1 != nil || err2 != nil || !bytes.Equal(got, want) {
		return nil, ErrTransport
	}
	return &tls.Certificate{Certificate: ders, PrivateKey: live.PrivateKey, Leaf: leaf}, nil
}

// enroll presents the new certificate with the rotation token on a separate
// connection; success revokes the old credential on the server.
func (c *Client) enroll(ctx context.Context, next *tls.Certificate, token string) error {
	transport := c.dialer.transport(func() *tls.Certificate { return next })
	defer transport.CloseIdleConnections()
	probe := &Client{http: &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: c.http.CheckRedirect}, transport: transport, origin: c.origin, lifetime: c.lifetime, cancel: func() {}}
	body, _ := json.Marshal(struct {
		Token string `json:"token"`
	}{token})
	_, err := probe.exchange(ctx, "/api/v1/identities/enroll", body, http.StatusOK, 4<<10)
	return err
}

// Enroll presents the current certificate with its invitation token once. A
// repeated call after a lost answer succeeds, because the server then already
// accepts the certificate. The server starts again right after a computer was
// set up, so no answer is tried again until the given time is over.
func (c *Client) Enroll(ctx context.Context, token string, patience time.Duration) error {
	until := time.Now().Add(patience)
	for {
		err := c.enroll(ctx, c.current.Load(), token)
		if err == nil {
			return nil
		}
		_, pollErr := c.Poll(ctx)
		if pollErr == nil {
			return nil
		}
		if !errors.Is(err, errNoAnswer) && !errors.Is(pollErr, errNoAnswer) || time.Now().After(until) {
			return pollErr
		}
		select {
		case <-ctx.Done():
			return ErrTransport
		case <-time.After(time.Second):
		}
	}
}

// probeNext handles a leftover ".next": if the server accepts it (its offers
// endpoint answers), enrollment happened before a crash and it is promoted.
// rejected is true only when the file is unusable or the server clearly
// refuses the certificate (401/403); only then may ".next" be removed.
func (c *Client) probeNext(ctx context.Context, now time.Time) (accepted, rejected bool) {
	data, err := privatefs.ReadPrivate(c.nextFile(), 16<<10)
	if err != nil {
		return false, true
	}
	next, err := c.certificateFor(data, c.current.Load(), now)
	if err != nil {
		return false, true
	}
	transport := c.dialer.transport(func() *tls.Certificate { return next })
	defer transport.CloseIdleConnections()
	operation, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(operation, http.MethodGet, c.origin+"/api/v1/agent/offers", nil)
	if err != nil {
		return false, false
	}
	request.Header.Set("User-Agent", userAgent)
	response, err := (&http.Client{Transport: transport, CheckRedirect: c.http.CheckRedirect}).Do(request)
	if err != nil {
		return false, false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	switch {
	case response.StatusCode == http.StatusOK && response.TLS != nil && len(response.TLS.VerifiedChains) != 0:
		return c.promote(next) == nil, false
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden:
		return false, true
	}
	return false, false
}

// promote replaces the certificate file atomically and swaps the live
// identity; open connections finish with the old one.
func (c *Client) promote(next *tls.Certificate) error {
	if err := os.Rename(c.nextFile(), c.config.CertificateFile); err != nil {
		return ErrTransport
	}
	if err := privatefs.SyncDirectory(filepath.Dir(c.config.CertificateFile)); err != nil {
		return ErrTransport
	}
	c.current.Store(next)
	c.transport.CloseIdleConnections()
	return nil
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return errors.New("write renewed certificate")
	}
	return privatefs.SyncDirectory(filepath.Dir(path))
}
