package server

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// Agent writes are not browser endpoints: TLS key possession, JSON and an
// absent browser Origin/fetch context are all mandatory. No CORS bypass.
func readAgentJSON(w http.ResponseWriter, r *http.Request, store *state.Store, value any) bool {
	if status := decodeClientJSON(w, r, value, 16<<10); status != 0 {
		denyIdentity(w, r, store, status)
		return false
	}
	return true
}

// decodeClientJSON is the shared non-browser mTLS command transport boundary.
// Callers retain their own authorization, audit and domain errors.
func decodeClientJSON(w http.ResponseWriter, r *http.Request, value any, limit int64) int {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		return http.StatusMethodNotAllowed
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Sec-Fetch-Site")) != 0 || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "application/json" {
		return http.StatusBadRequest
	}
	for _, name := range []string{"Sec-Fetch-Mode", "Sec-Fetch-Dest", "Sec-Fetch-User"} {
		if len(r.Header.Values(name)) != 0 {
			return http.StatusBadRequest
		}
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || strictjson.Decode(data, value) != nil {
		return http.StatusBadRequest
	}
	return 0
}

// deniedBy names the certificate that TLS verified, never anything the request
// says about itself.
func deniedBy(r *http.Request, status int) state.Denied {
	by := state.Denied{Reason: state.DeniedRequest}
	if status == http.StatusForbidden || status == http.StatusNotFound {
		by.Reason = state.DeniedAccess
	}
	if r.TLS != nil && len(r.TLS.VerifiedChains) != 0 && len(r.TLS.PeerCertificates) != 0 {
		sum := sha256.Sum256(r.TLS.PeerCertificates[0].Raw)
		by.Fingerprint = hex.EncodeToString(sum[:])
	}
	return by
}

func denyIdentity(w http.ResponseWriter, r *http.Request, store *state.Store, status int) {
	if store.NoteIdentityDenial(r.Context(), deniedBy(r, status), time.Now()) != nil {
		status = http.StatusServiceUnavailable
	}
	http.Error(w, "identity request rejected", status)
}

// peerCertificate also accepts the longer lifetime of a computer. The store
// compares it with the role of the identity before the certificate counts.
func peerCertificate(peer *tls.ConnectionState, roots *x509.CertPool) (access.Certificate, error) {
	intermediates := x509.NewCertPool()
	if peer != nil && len(peer.PeerCertificates) > 0 {
		for _, cert := range peer.PeerCertificates[1:] {
			intermediates.AddCert(cert)
		}
		return access.VerifyAgentCertificate(peer.PeerCertificates[0], roots, intermediates, time.Now())
	}
	// No client certificate: fail-closed (nil is rejected).
	return access.VerifyAgentCertificate(nil, roots, intermediates, time.Now())
}

func serveEnrollment(w http.ResponseWriter, r *http.Request, store *state.Store, roots *x509.CertPool) {
	var request struct {
		Token string `json:"token"`
	}
	if !readAgentJSON(w, r, store, &request) {
		return
	}
	cert, err := peerCertificate(r.TLS, roots)
	if err != nil {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	principal, err := store.EnrollIdentity(r.Context(), request.Token, cert, time.Now())
	if err != nil {
		http.Error(w, "enrollment rejected", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		ID   string      `json:"id"`
		Role access.Role `json:"role"`
	}{principal.ID, principal.Role})
}

func serveRotation(w http.ResponseWriter, r *http.Request, store *state.Store, roots *x509.CertPool, bootstrap map[string]access.Principal) {
	var request struct {
		Certificate string `json:"certificate_pem"`
	}
	if !readAgentJSON(w, r, store, &request) {
		return
	}
	cert, err := access.VerifyAgentPEM([]byte(request.Certificate), roots, time.Now())
	if err != nil {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	if bootstrap[cert.Fingerprint()].ID != "" {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	old, err := peerCertificate(r.TLS, roots)
	if err != nil {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	token, err := store.BeginRotation(r.Context(), old.Fingerprint(), cert, time.Now())
	if err != nil {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Token string `json:"token"`
	}{token})
}

func serveRevocation(w http.ResponseWriter, r *http.Request, store *state.Store, actor access.Principal, fp string, bootstrap bool) {
	var request struct {
		ID string `json:"id"`
	}
	if !readAgentJSON(w, r, store, &request) {
		return
	}
	if err := store.RevokeIdentityAuthorized(r.Context(), request.ID, actor, fp, bootstrap, time.Now()); err != nil {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Revoked bool `json:"revoked"`
	}{true})
}
