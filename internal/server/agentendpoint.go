package server

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/netip"
	"time"

	"ur-backupos/internal/updates"
)

// AgentEndpoint is everything an agent needs to find and check this server.
type AgentEndpoint struct {
	// ServerCAPEM is the content of the agent's server_ca_file.
	ServerCAPEM []byte
	// URLs are the addresses of the agent listener, for controller_urls.
	URLs []string
}

// AgentEndpoint is the single source for invitations and configuration
// templates. It names the agent listener, never the web console. With a server
// CA the agent trusts that CA; without one (an appliance set up earlier, or a
// certificate of the operator) it trusts the certificate itself, as before.
// The answer is checked: a certificate that an agent would refuse is an error.
func (cfg Config) AgentEndpoint(now time.Time) (AgentEndpoint, error) {
	addr, err := netip.ParseAddrPort(cfg.Listen)
	if err != nil || addr.Port() == 0 {
		return AgentEndpoint{}, errors.New("agent listener has no fixed address")
	}
	pair, err := tls.LoadX509KeyPair(cfg.CertificateFile, cfg.KeyFile)
	if err != nil {
		return AgentEndpoint{}, errors.New("server certificate unavailable")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return AgentEndpoint{}, errors.New("server certificate unavailable")
	}
	trust := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})
	if cfg.ServerCAFile != "" {
		if trust, err = updates.ReadLocal(cfg.ServerCAFile, 16<<10, false); err != nil {
			return AgentEndpoint{}, errors.New("server CA unavailable")
		}
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(trust) {
		return AgentEndpoint{}, errors.New("server CA unavailable")
	}
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: addr.Addr().String(), CurrentTime: now}); err != nil {
		return AgentEndpoint{}, errors.New("server certificate does not match its CA or address")
	}
	return AgentEndpoint{ServerCAPEM: trust, URLs: []string{"https://" + addr.String()}}, nil
}

// certificateFingerprint is the SHA-256 of a certificate file, or empty.
func certificateFingerprint(path string) string {
	data, err := updates.ReadLocal(path, 16<<10, false)
	if err != nil {
		return ""
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return ""
	}
	sum := sha256.Sum256(block.Bytes)
	return hex.EncodeToString(sum[:])
}
