package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/jobs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

type catalogResultReader interface {
	CatalogResult(context.Context, state.VaultCaller, string, *string, int) (native.CatalogView, error)
}
type catalogCreateJSON struct {
	ID            string `json:"id"`
	PointJobID    string `json:"point_job_id"`
	DestinationID string `json:"destination_id"`
}
type catalogStatusJSON struct {
	ID string `json:"id"`
}
type catalogDirectoryJSON struct {
	ID        string `json:"id"`
	Directory string `json:"directory"`
	Offset    *int   `json:"offset"`
}

func serveCatalogCommand(w http.ResponseWriter, r *http.Request, store *state.Store, service *localJobService, caller state.VaultCaller) {
	if service == nil || !service.catalogEnabled || store == nil {
		http.Error(w, "catalog unavailable", http.StatusServiceUnavailable)
		return
	}
	reader, ok := service.adapter.(catalogResultReader)
	if !ok {
		http.Error(w, "catalog unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path == "/api/v1/catalogs" {
		var request catalogCreateJSON
		if status := decodeClientJSON(w, r, &request, 32<<10); status != 0 {
			http.Error(w, "catalog request rejected", status)
			return
		}
		if !identifiers.Valid(request.ID) {
			http.Error(w, "catalog request rejected", http.StatusBadRequest)
			return
		}
		binding, err := service.resolvePointDestination(r.Context(), store, request.PointJobID, request.DestinationID)
		if err != nil || store.CreateCatalogRequest(r.Context(), caller, request.ID, request.PointJobID, binding) != nil {
			http.Error(w, "catalog selection unavailable", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", "/api/v1/jobs/"+request.ID)
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(struct {
			ID        string `json:"id"`
			StatusURL string `json:"status_url"`
		}{request.ID, "/api/v1/jobs/" + request.ID})
		return
	}
	var id string
	var directory *string
	offset := 0
	switch r.URL.Path {
	case "/api/v1/catalogs/status":
		var request catalogStatusJSON
		if status := decodeClientJSON(w, r, &request, 32<<10); status != 0 {
			http.Error(w, "catalog request rejected", status)
			return
		}
		id = request.ID
	case "/api/v1/catalogs/directory":
		var request catalogDirectoryJSON
		if status := decodeClientJSON(w, r, &request, 32<<10); status != 0 {
			http.Error(w, "catalog request rejected", status)
			return
		}
		if request.Offset == nil {
			http.Error(w, "catalog request rejected", http.StatusBadRequest)
			return
		}
		id = request.ID
		directory = &request.Directory
		offset = *request.Offset
	default:
		http.NotFound(w, r)
		return
	}
	if !identifiers.Valid(id) {
		http.Error(w, "catalog request rejected", http.StatusBadRequest)
		return
	}
	view, err := reader.CatalogResult(r.Context(), caller, id, directory, offset)
	if err != nil {
		code := http.StatusNotFound
		if errors.Is(err, native.ErrProtocol) {
			code = http.StatusBadRequest
		} else if errors.Is(err, native.ErrUncertain) || errors.Is(err, jobs.ErrAdapterFenced) {
			code = http.StatusServiceUnavailable
		}
		http.Error(w, "catalog result unavailable", code)
		return
	}
	raw, err := json.Marshal(view)
	if err != nil || len(raw) > (1<<20)+4096 {
		http.Error(w, "catalog result unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}
