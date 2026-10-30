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
