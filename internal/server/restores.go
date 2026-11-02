package server

import (
	"context"
	"encoding/json"
	"net/http"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

type restoreSelectionJSON struct {
	PointJobID    string   `json:"point_job_id"`
	DestinationID string   `json:"destination_id"`
	Paths         []string `json:"paths"`
}
type restoreCreateJSON struct {
	ID            string   `json:"id"`
	PointJobID    string   `json:"point_job_id"`
	DestinationID string   `json:"destination_id"`
	Paths         []string `json:"paths"`
}

// resolveRestoreDestination selects only immutable runtime authority. The State
// owner independently rechecks current rights, point and binding before use.
func (s *localJobService) resolveRestoreDestination(ctx context.Context, store *state.Store, point, destination string, paths []string) (restorebinding.Binding, error) {
	if s == nil || !s.restoreAutomatic || store == nil || !identifiers.Valid(point) || !identifiers.Valid(destination) {
		return restorebinding.Binding{}, restorebinding.ErrBinding
	}
	canonical, err := literalpaths.CanonicalPaths(paths)
	if err != nil || (!s.restoreLiteralV2 && !(len(canonical) == 1 && canonical[0] == ".")) {
		return restorebinding.Binding{}, restorebinding.ErrBinding
	}
	return s.resolvePointDestination(ctx, store, point, destination)
}
func (s *localJobService) resolvePointDestination(ctx context.Context, store *state.Store, point, destination string) (restorebinding.Binding, error) {
	if s == nil || store == nil || !identifiers.Valid(point) || !identifiers.Valid(destination) {
		return restorebinding.Binding{}, restorebinding.ErrBinding
	}
	snapshot, err := store.Snapshot(ctx)
	if err != nil {
		return restorebinding.Binding{}, restorebinding.ErrBinding
	}
	for _, job := range snapshot.Jobs {
		if job.ID != point {
			continue
		}
		for _, binding := range s.restoreDestinations {
			if binding.ID() == destination && binding.PolicyID() == job.PolicyID {
				return binding, nil
			}
		}
		break
	}
	return restorebinding.Binding{}, restorebinding.ErrBinding
}

func serveRestoreCommand(w http.ResponseWriter, r *http.Request, store *state.Store, service *localJobService, caller state.VaultCaller) {
	if service == nil || !service.restoreAutomatic || store == nil {
		http.Error(w, "restore unavailable", http.StatusServiceUnavailable)
		return
	}
	var selection restoreSelectionJSON
	var id string
	if r.URL.Path == "/api/v1/restores/preview" {
		if status := decodeClientJSON(w, r, &selection, 32<<10); status != 0 {
			http.Error(w, "restore request rejected", status)
			return
		}
	} else {
		var request restoreCreateJSON
		if status := decodeClientJSON(w, r, &request, 32<<10); status != 0 {
			http.Error(w, "restore request rejected", status)
			return
		}
		if !identifiers.Valid(request.ID) {
			http.Error(w, "restore request rejected", http.StatusBadRequest)
			return
		}
		id = request.ID
		selection = restoreSelectionJSON{PointJobID: request.PointJobID, DestinationID: request.DestinationID, Paths: request.Paths}
	}
	binding, err := service.resolveRestoreDestination(r.Context(), store, selection.PointJobID, selection.DestinationID, selection.Paths)
	if err != nil {
		http.Error(w, "restore selection unavailable", http.StatusNotFound)
		return
	}
	if id == "" {
		preview, err := store.PreviewRestoreSelection(r.Context(), caller, selection.PointJobID, selection.Paths, binding)
		if err != nil {
			http.Error(w, "restore selection unavailable", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(preview)
		return
	}
	if err := store.CreateRestoreSelection(r.Context(), caller, id, selection.PointJobID, selection.Paths, binding); err != nil {
		http.Error(w, "restore selection unavailable", http.StatusNotFound)
		return
	}
	location := "/api/v1/jobs/" + id
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(struct {
		ID        string `json:"id"`
		StatusURL string `json:"status_url"`
	}{id, location})
}
