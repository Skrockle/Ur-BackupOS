package server

import (
	"encoding/json"
	"net/http"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/state"
)

func serveAgentOffers(w http.ResponseWriter, r *http.Request, store *state.Store, fingerprint string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		denyIdentity(w, r, store, http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Sec-Fetch-Site")) != 0 {
		denyIdentity(w, r, store, http.StatusBadRequest)
		return
	}
	offers, e := store.AgentOffers(r.Context(), fingerprint, time.Now().UTC())
	if e != nil {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(offers)
}
func serveAgentStatus(w http.ResponseWriter, r *http.Request, store *state.Store, fingerprint string) {
	r.Body = http.MaxBytesReader(w, r.Body, agentwire.MaxStatusBytes)
	var report agentwire.Status
	if !readAgentJSON(w, r, store, &report) {
		return
	}
	data, e := json.Marshal(report)
	if e != nil || store.RecordAgentStatus(r.Context(), fingerprint, data, time.Now().UTC()) != nil {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveAgentGrant delivers one recipient-encrypted repository secret for an
// execution the dispatch owner holds. Without the dispatch owner or a configured
// vault identity the route is unavailable. Every refusal looks the same, so the
// response reveals neither job state nor registration.
func serveAgentGrant(w http.ResponseWriter, r *http.Request, store *state.Store, dispatch *agentDispatchService, agent, fingerprint string) {
	var request agentwire.GrantRequest
	if !readAgentJSON(w, r, store, &request) {
		return
	}
	data, e := json.Marshal(request)
	if e != nil {
		denyIdentity(w, r, store, http.StatusBadRequest)
		return
	}
	if request, e = agentwire.DecodeGrantRequest(data); e != nil {
		denyIdentity(w, r, store, http.StatusBadRequest)
		return
	}
	if dispatch == nil || dispatch.vaultIdentity == "" {
		denyIdentity(w, r, store, http.StatusNotFound)
		return
	}
	sealed, e := dispatch.grant(r.Context(), fingerprint, request)
	if e != nil {
		dispatch.asksAgain(agent, request)
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	defer clear(sealed)
	body, e := json.Marshal(agentwire.GrantResponse{Format: 1, Envelope: sealed})
	if e != nil || len(body) > agentwire.MaxGrantResponseBytes {
		denyIdentity(w, r, store, http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}
