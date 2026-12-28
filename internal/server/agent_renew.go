package server

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/state"
)

// serveRenewal is POST /api/v1/agent/renew (#105, stage 4). An agent proves
// its current certificate over mTLS and sends only a CSR (its own key or a
// new one; a compromised key is replaced by a new invitation, not here). The
// appliance intermediate signs a client leaf for 30 days, and the shared rotation
// owner prepares the switch: the old credential stays valid until the agent
// presents the new certificate to /api/v1/identities/enroll with the returned
// token, which then revokes the old one atomically. A lost response therefore
// never locks the agent out. Rights come only from the identity state.
func serveRenewal(w http.ResponseWriter, r *http.Request, store *state.Store, roots *x509.CertPool, issuer *pki.Intermediate, bootstrap map[string]access.Principal) {
	var request struct {
		CSR string `json:"csr_pem"`
		// Long says that the agent takes a certificate for 30 days. Agents from
		// before that refuse everything beyond 24 hours.
		Long bool `json:"long,omitempty"`
	}
	if !readAgentJSON(w, r, store, &request) {
		return
	}
	now := time.Now().UTC()
	old, err := peerCertificate(r.TLS, roots)
	if err != nil || bootstrap[old.Fingerprint()].ID != "" {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	// Renewal opens after a third of the lifetime, at the latest after twelve
	// hours: a stolen certificate cannot mint a fresh chain of credentials right
	// after issuance, and a computer renews every day.
	lifetime := old.NotAfter().Sub(old.NotBefore())
	if now.Before(old.NotBefore().Add(min(lifetime/3, 12*time.Hour))) {
		http.Error(w, "renewal not yet due", http.StatusTooEarly)
		return
	}
	csr, ok := parseRenewalCSR(request.CSR)
	if !ok {
		denyIdentity(w, r, store, http.StatusBadRequest)
		return
	}
	// The route is open to agents only, by the role in the state.
	var chain []byte
	if request.Long {
		chain, err = issuer.IssueAgent(csr.PublicKey, now)
	} else {
		chain, err = issuer.IssueClient(csr.PublicKey, pki.MaxLeafLifetime, now)
	}
	if err != nil {
		http.Error(w, "renewal unavailable", http.StatusServiceUnavailable)
		return
	}
	cert, err := access.VerifyAgentPEM(chain, roots, now)
	if err != nil {
		http.Error(w, "renewal unavailable", http.StatusServiceUnavailable)
		return
	}
	token, err := store.BeginRotation(r.Context(), old.Fingerprint(), cert, now)
	if err != nil {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Certificate string    `json:"certificate_pem"`
		Token       string    `json:"token"`
		NotAfter    time.Time `json:"not_after"`
	}{string(chain), token, cert.NotAfter()})
}

func parseRenewalCSR(data string) (*x509.CertificateRequest, bool) {
	raw := bytes.TrimSpace([]byte(data))
	if len(raw) == 0 || len(raw) > 8<<10 || bytes.Count(raw, []byte("-----BEGIN ")) != 1 {
		return nil, false
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE REQUEST" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, false
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil || !access.AllowedPublicKey(csr.PublicKey) {
		return nil, false
	}
	return csr, true
}
