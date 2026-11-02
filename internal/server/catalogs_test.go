package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"ur-backupos/internal/access"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
)

type catalogHTTPProbe struct {
	ownedJobAdapter
	store *state.Store
	calls int
}

func (p *catalogHTTPProbe) CatalogResult(ctx context.Context, caller state.VaultCaller, id string, directory *string, offset int) (native.CatalogView, error) {
	p.calls++
	request, err := p.store.CatalogRequest(ctx, caller, id)
	if err != nil {
		return native.CatalogView{}, native.ErrUnavailable
	}
	inventory, err := p.store.Inventory(ctx)
	if err != nil {
		return native.CatalogView{}, err
	}
	for _, c := range inventory {
		if c.ID == id && c.Kind == state.CatalogJob {
			return native.CatalogView{ID: id, PointJobID: request.PointJobID, DestinationID: request.DestinationID, Status: c.State, Requested: request.Created}, nil
		}
	}
	return native.CatalogView{}, native.ErrUnavailable
}
func catalogHTTPFixture(t *testing.T) (*state.Store, *localJobService, *catalogHTTPProbe) {
	t.Helper()
	store, service := restoreHTTPFixture(t)
	probe := &catalogHTTPProbe{store: store}
	service.catalogEnabled = true
	service.adapter = probe
	return store, service, probe
}
func TestCatalogHTTPCreateRetryAndPendingStatus(t *testing.T) {
	store, service, probe := catalogHTTPFixture(t)
	call := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		serveCatalogCommand(w, r, store, service, state.LocalVaultCaller())
		return w
	}
	for range 2 {
		response := call("/api/v1/catalogs", `{"id":"catalog","point_job_id":"point","destination_id":"destination"}`)
		if response.Code != 202 || response.Header().Get("Location") != "/api/v1/jobs/catalog" {
			t.Fatal("create/retry", response.Code, response.Body.String())
		}
	}
	inv, err := store.Inventory(context.Background())
	if err != nil || len(inv) != 2 {
		t.Fatal("catalog retry duplicated work", err)
	}
	if probe.calls != 0 {
		t.Fatal("creation read native result")
	}
	response := call("/api/v1/catalogs/status", `{"id":"catalog"}`)
	var view native.CatalogView
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &view) != nil || view.Status != "queued" || view.Directory != nil || view.ID != "catalog" {
		t.Fatal("pending status", response.Code, response.Body.String())
	}
	response = call("/api/v1/catalogs/directory", `{"id":"catalog","directory":".","offset":0}`)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"status":"queued"`) {
		t.Fatal("pending directory", response.Code)
	}
	for _, hidden := range []string{"root", "digest", "reference", "snapshot_id", "secret"} {
		if strings.Contains(response.Body.String(), hidden) {
			t.Fatal("private field emitted", hidden)
		}
	}
	if got := call("/api/v1/catalogs", `{"id":"catalog","point_job_id":"point","destination_id":"foreign"}`); got.Code != 404 {
		t.Fatal("changed retry accepted", got.Code)
	}
	inv, err = store.Inventory(context.Background())
	if err != nil || len(inv) != 2 {
		t.Fatal("status created work", err)
	}
}
func TestCatalogHTTPRejectsBrowserAmbiguityAndScope(t *testing.T) {
	for _, mode := range []string{"method", "query", "raw-path", "origin", "fetch", "content-type", "duplicate-type", "unknown", "duplicate-field", "oversize", "bad-id", "foreign-target", "auditor", "foreign-scope", "disabled", "no-reader", "missing-offset", "null-offset"} {
		t.Run(mode, func(t *testing.T) {
			store, service, _ := catalogHTTPFixture(t)
			body := `{"id":"catalog","point_job_id":"point","destination_id":"destination"}`
			path := "/api/v1/catalogs"
			want := 400
			caller := state.LocalVaultCaller()
			r := httptest.NewRequest("POST", path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			switch mode {
			case "method":
				r.Method = "GET"
				want = 405
			case "query":
				r.URL.RawQuery = "point=private"
			case "raw-path":
				r.URL.RawPath = "/api/v1/%63atalogs"
			case "origin":
				r.Header.Set("Origin", "https://localhost")
			case "fetch":
				r.Header.Set("Sec-Fetch-Site", "same-origin")
			case "content-type":
				r.Header.Set("Content-Type", "text/plain")
			case "duplicate-type":
				r.Header.Add("Content-Type", "application/json")
			case "unknown":
				body = `{"id":"catalog","point_job_id":"point","destination_id":"destination","root":"/private"}`
			case "duplicate-field":
				body = `{"id":"catalog","id":"other","point_job_id":"point","destination_id":"destination"}`
			case "oversize":
				body = strings.Repeat("x", (32<<10)+1)
			case "bad-id":
				body = `{"id":"../escape","point_job_id":"point","destination_id":"destination"}`
			case "foreign-target":
				body = `{"id":"catalog","point_job_id":"point","destination_id":"foreign"}`
				want = 404
			case "auditor":
				caller = state.VaultCaller{Principal: access.Principal{ID: "auditor", Role: access.Auditor}}
				want = 404
			case "foreign-scope":
				caller = state.VaultCaller{Principal: access.Principal{ID: "operator", Role: access.BackupOperator, SourceIDs: []string{"other"}, RepositoryIDs: []string{"repo"}}}
				want = 404
			case "disabled":
				service.catalogEnabled = false
				want = 503
			case "no-reader":
				service.adapter = nil
				want = 503
			case "missing-offset":
				r.URL.Path = "/api/v1/catalogs/directory"
				body = `{"id":"catalog","directory":"."}`
			case "null-offset":
				r.URL.Path = "/api/v1/catalogs/directory"
				body = `{"id":"catalog","directory":".","offset":null}`
			}
			r.Body = io.NopCloser(strings.NewReader(body))
			w := httptest.NewRecorder()
			serveCatalogCommand(w, r, store, service, caller)
			if w.Code != want {
				t.Fatal("request boundary", w.Code, want, w.Body.String())
			}
			inv, err := store.Inventory(context.Background())
			if err != nil || len(inv) != 1 {
				t.Fatal("denial created work", err)
			}
		})
	}
}
