package server

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func restoreHTTPFixture(t *testing.T) (*state.Store, *localJobService) {
	t.Helper()
	s := modelJobStore(t)
	ctx := context.Background()
	for _, err := range []error{s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: "repo", Kind: "local"}), s.CreatePolicy(ctx, state.Policy{ID: "daily", SourceID: "source", TargetID: "repo"}), s.Enqueue(ctx, state.Job{ID: "point", PolicyID: "daily"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	claim, err := s.ClaimNext(ctx, now, 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Resolve(ctx, claim, now, state.Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: state.Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	base := testsupport.TempDir(t)
	root := filepath.Join(base, "parent")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "profile")
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: "destination", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: root}}, []string{s.Directory()}); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, []string{s.Directory()})
	if err != nil {
		t.Fatal(err)
	}
	binding, err := registry.Lookup("destination", "daily")
	if err != nil {
		t.Fatal(err)
	}
	return s, &localJobService{restoreAutomatic: true, restoreLiteralV2: true, restoreDestinations: []restorebinding.Binding{binding}}
}
func TestRestoreHTTPPreviewAndIdempotentCreation(t *testing.T) {
	s, service := restoreHTTPFixture(t)
	call := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		serveRestoreCommand(w, r, s, service, state.LocalVaultCaller())
		return w
	}
	w := call("/api/v1/restores/preview", `{"point_job_id":"point","destination_id":"destination","paths":["docs/file","docs"]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"paths":["docs"]`) {
		t.Fatal("preview", w.Code, w.Body.String())
	}
	for _, key := range []string{"root", "digest", "reference"} {
		if strings.Contains(w.Body.String(), key) {
			t.Fatal("private metadata leaked")
		}
	}
	inventory, err := s.Inventory(context.Background())
	if err != nil || len(inventory) != 1 {
		t.Fatal("preview created work", err)
	}
	for range 2 {
		w = call("/api/v1/restores", `{"id":"restore","point_job_id":"point","destination_id":"destination","paths":["docs"]}`)
		if w.Code != 202 || w.Header().Get("Location") != "/api/v1/jobs/restore" {
			t.Fatal("create/retry", w.Code, w.Body.String())
		}
	}
	inventory, err = s.Inventory(context.Background())
	if err != nil || len(inventory) != 2 {
		t.Fatal("retry duplicated job", err)
	}
	w = call("/api/v1/restores", `{"id":"restore","point_job_id":"point","destination_id":"destination","paths":["other"]}`)
	if w.Code != 404 {
		t.Fatal("changed replay accepted", w.Code)
	}
}
func TestRestoreHTTPRejectsAmbiguousBrowserAndForeignRequests(t *testing.T) {
	for _, name := range []string{"method", "query", "force-query", "raw-path", "origin", "fetch", "fetch-mode", "fetch-dest", "fetch-user", "content-type", "duplicate-content-type", "duplicate-key", "unknown-field", "oversize", "foreign-target", "traversal", "disabled", "manual", "whole-only", "foreign-scope", "auditor"} {
		t.Run(name, func(t *testing.T) {
			s, service := restoreHTTPFixture(t)
			body := `{"point_job_id":"point","destination_id":"destination","paths":["docs"]}`
			r := httptest.NewRequest("POST", "/api/v1/restores/preview", strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			caller := state.LocalVaultCaller()
			want := 400
			switch name {
			case "method":
				r.Method = "GET"
				want = 405
			case "query":
				r.URL.RawQuery = "x=y"
			case "force-query":
				r.URL.ForceQuery = true
			case "raw-path":
				r.URL.RawPath = "/api/v1/restores/%70review"
			case "origin":
				r.Header.Set("Origin", "https://localhost")
			case "fetch":
				r.Header.Set("Sec-Fetch-Site", "same-origin")
			case "fetch-mode":
				r.Header.Set("Sec-Fetch-Mode", "cors")
			case "fetch-dest":
				r.Header.Set("Sec-Fetch-Dest", "empty")
			case "fetch-user":
				r.Header.Set("Sec-Fetch-User", "?1")
			case "content-type":
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			case "duplicate-content-type":
				r.Header.Add("Content-Type", "application/json")
			case "duplicate-key":
				body = `{"point_job_id":"point","point_job_id":"other","destination_id":"destination","paths":["docs"]}`
			case "unknown-field":
				body = `{"point_job_id":"point","destination_id":"destination","paths":["docs"],"root":"/tmp"}`
			case "oversize":
				body = strings.Repeat(" ", 33<<10) + body
			case "foreign-target":
				body = strings.ReplaceAll(body, "destination\"", "foreign\"")
				want = 404
			case "traversal":
				body = strings.ReplaceAll(body, "docs", "../escape")
				want = 404
			case "disabled":
				service = nil
				want = 503
			case "manual":
				service.restoreAutomatic = false
				want = 503
			case "whole-only":
				service.restoreLiteralV2 = false
				want = 404
			case "foreign-scope", "auditor":
				role := access.BackupOperator
				source := "foreign"
				if name == "auditor" {
					role = access.Auditor
					source = "source"
				}
				caller = state.VaultCaller{Principal: access.Principal{ID: "operator", Role: role, SourceIDs: []string{source}, RepositoryIDs: []string{"repo"}}, Fingerprint: strings.Repeat("b", 64), Bootstrap: true}
				want = 404
			}
			if name == "duplicate-key" || name == "unknown-field" || name == "oversize" || name == "foreign-target" || name == "traversal" {
				r.Body = io.NopCloser(strings.NewReader(body))
			}
			w := httptest.NewRecorder()
			serveRestoreCommand(w, r, s, service, caller)
			if w.Code != want {
				t.Fatal(name, w.Code, w.Body.String())
			}
			inventory, err := s.Inventory(context.Background())
			if err != nil || len(inventory) != 1 {
				t.Fatal("rejected request created work", err)
			}
		})
	}
}
