package server

import (
	"encoding/json"
	"net/http"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

// Only metadata leaves this endpoint. Mutations, encryption keys and backend
// consumers remain outside HTTP; the store rechecks managed identities itself.
func serveVaultMetadata(w http.ResponseWriter, r *http.Request, store *state.Store, caller state.VaultCaller) {
	audit := r.URL.Path == "/api/v1/vault/audit"
	role := caller.Principal.Role
	if role != access.Administrator && role != access.Auditor && (role != access.BackupOperator || audit) {
		http.Error(w, "access denied", http.StatusForbidden)
		return
	}
	if r.URL.RawPath != "" {
		http.Error(w, "invalid vault path", http.StatusBadRequest)
		return
	}
	if store == nil {
		http.Error(w, "persistent state unavailable", http.StatusServiceUnavailable)
		return
	}
	var value any
	var err error
	if audit {
		value, err = store.VaultAudit(r.Context(), caller)
	} else {
		value, err = store.ListVault(r.Context(), caller)
	}
	if err != nil {
		http.Error(w, "vault metadata unavailable", http.StatusForbidden)
		return
	}
	_ = json.NewEncoder(w).Encode(value)
}
