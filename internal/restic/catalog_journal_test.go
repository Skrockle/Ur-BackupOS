package restic

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func catalogJournalFixture(t *testing.T) (string, catalogRequestRecord, []byte, catalogResultRecord) {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private native journal filesystem is qualified only on Linux/macOS")
	}
	path := filepath.Join(testsupport.TempDir(t), "catalog")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	req := catalogRequestRecord{Request: requestRecord{1, strings.Repeat("a", 32), "catalog-job", "daily", strings.Repeat("b", 32), 1, strings.Repeat("c", 64)}, IntentDigest: strings.Repeat("d", 64), RuntimeDigest: strings.Repeat("e", 64)}
	if err := writeRestoreBundle(filepath.Join(path, "request"), "restic-catalog-request-v1", "request.json", req); err != nil {
		t.Fatal(err)
	}
	display, err := directoryCatalog(t).directoryDisplay(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	payload, err := encodeDirectoryDisplay(context.Background(), display)
	if err != nil {
		t.Fatal(err)
	}
	r := catalogResultRecord{Format: 1, RequestDigest: objectDigest(req), Status: "committed", SnapshotID: strings.Repeat("e", 64), SnapshotDigest: strings.Repeat("f", 64), SnapshotTime: time.Unix(1793577600, 1).UTC(), PayloadDigest: catalogBytesDigest(payload), PayloadBytes: len(payload), Created: time.Now().UTC().Unix(), Quiescent: true}
	return path, req, payload, r
}
func TestCatalogJournalExactEvidenceAndIncompleteStages(t *testing.T) {
	for _, stage := range []string{"request", "payload", "committed", "absent", "deferred", "wrong-payload", "wrong-request", "partial-result", "extra-journal", "extra-payload", "no-payload", "deferred-with-payload"} {
		t.Run(stage, func(t *testing.T) {
			path, req, payload, r := catalogJournalFixture(t)
			wantErr := false
			if stage != "request" && stage != "absent" && stage != "deferred" && stage != "no-payload" {
				if err := privatefs.CreateBoundedBundle(filepath.Join(path, "payload"), "restic-catalog-payload-v1", map[string][]byte{"catalog.json": payload}, maxRestoreMetadata); err != nil {
					t.Fatal(err)
				}
			}
			switch stage {
			case "request", "payload":
			case "absent", "deferred", "deferred-with-payload":
				r.Status = stage
				if stage == "deferred-with-payload" {
					r.Status = "deferred"
					wantErr = true
				}
				r.SnapshotID = ""
				r.SnapshotDigest = ""
				r.SnapshotTime = time.Time{}
				r.PayloadDigest = ""
				r.PayloadBytes = 0
			case "wrong-payload":
				r.PayloadDigest = strings.Repeat("a", 64)
				wantErr = true
			case "wrong-request":
				r.RequestDigest = strings.Repeat("a", 64)
				wantErr = true
			case "extra-journal":
				if err := os.WriteFile(filepath.Join(path, "unexpected"), []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
				wantErr = true
			case "extra-payload":
				if err := os.WriteFile(filepath.Join(path, "payload", "unexpected"), []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
				wantErr = true
			case "no-payload":
				wantErr = true
			}
			if stage != "request" && stage != "payload" {
				if err := writeRestoreBundle(filepath.Join(path, "result"), "restic-catalog-result-v1", "result.json", r); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "partial-result" {
				if err := os.Remove(filepath.Join(path, "result", ".complete")); err != nil {
					t.Fatal(err)
				}
				wantErr = true
			}
			proof, err := readCatalogJournal(context.Background(), path)
			if wantErr {
				if err == nil {
					t.Fatal("inconsistent evidence accepted")
				}
				return
			}
			if err != nil || proof.request != req {
				t.Fatal("valid stage rejected", err)
			}
			if (stage == "request" || stage == "payload") != (proof.result == nil) {
				t.Fatal("partial stage manufactured result")
			}
			if stage == "committed" && (proof.payload == nil || *proof.result != r) {
				t.Fatal("complete evidence lost")
			}
		})
	}
}
func TestCatalogResultFactsCannotBeOmittedOrRebound(t *testing.T) {
	_, req, _, r := catalogJournalFixture(t)
	for _, mutate := range []func(*catalogResultRecord){func(r *catalogResultRecord) { r.Quiescent = false }, func(r *catalogResultRecord) { r.PayloadBytes = 0 }, func(r *catalogResultRecord) { r.Created = 0 }, func(r *catalogResultRecord) {
		r.SnapshotDigest = ""
		r.SnapshotTime = time.Time{}
	}, func(r *catalogResultRecord) { r.Format = 2 }, func(r *catalogResultRecord) { r.Status = "failed" }, func(r *catalogResultRecord) { r.RequestDigest = strings.Repeat("a", 64) }} {
		copy := r
		mutate(&copy)
		raw, _ := json.Marshal(copy)
		if _, err := decodeCatalogResult(raw, req); err == nil {
			t.Fatal("forged result facts")
		}
	}
	raw, _ := json.Marshal(r)
	for _, bad := range []string{strings.Replace(string(raw), `"quiescent":true`, `"quiescent":null`, 1), strings.Replace(string(raw), `"format":1,`, `"format":1,"format":1,`, 1)} {
		if _, err := decodeCatalogResult([]byte(bad), req); err == nil {
			t.Fatal("ambiguous result wire")
		}
	}
}
func TestCatalogPayloadCountQuotaIncludesAllOwnedData(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private native journal filesystem is qualified only on Linux/macOS")
	}
	root := testsupport.TempDir(t)
	if err := os.Mkdir(filepath.Join(root, "catalogs"), 0700); err != nil {
		t.Fatal(err)
	}
	a := &Adapter{config: Config{RuntimeDirectory: root}}
	for i := 0; i < maxCatalogPayloads; i++ {
		execution := strings.Repeat("a", 30) + string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16])
		path := catalogPath(root, execution)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := privatefs.CreateBoundedBundle(filepath.Join(path, "payload"), "restic-catalog-payload-v1", map[string][]byte{"catalog.json": []byte(`{"format":1,"entries":[]}`)}, maxRestoreMetadata); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.catalogQuota(0); err != nil {
		t.Fatal("full bounded existing inventory rejected", err)
	}
	if err := a.catalogQuota(1); err == nil {
		t.Fatal("payload count quota bypassed")
	}
}
func TestCatalogProfileRequiresPinnedOptInAndCompleteScope(t *testing.T) {
	cfg, b, _ := destinationFixture(t)
	cfg.CatalogJobs = true
	pins, err := restoreDestinationPins(cfg)
	if err != nil {
		t.Fatal(err)
	}
	manifest := runtimeManifest{Format: 1, CatalogJobs: true, RestoreTargets: true, RestoreDestinations: pins}
	a := &Adapter{config: cfg, manifest: manifest, source: &sourceProcess{}, bindings: map[string]Binding{cfg.Bindings[0].PolicyID: cfg.Bindings[0]}}
	scope := a.ClaimScope()
	if scope.Validate() != nil || len(scope.Kinds) != 2 || len(scope.Catalogs) != 1 || scope.Catalogs[0].DestinationDigest != b.Fingerprint() {
		t.Fatal("catalog capabilities incorrect", scope)
	}
	scope.Catalogs[0].DestinationDigest = ""
	if a.ClaimScope().Catalogs[0].DestinationDigest != b.Fingerprint() {
		t.Fatal("mutable catalog scope")
	}
	root, guard, err := openRuntime(cfg, manifest, true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	changed := manifest
	changed.CatalogJobs = false
	if root, guard, err := openRuntime(cfg, changed, false); err == nil {
		guard.Close()
		root.Close()
		t.Fatal("catalog opt-in silently removed")
	}
	cfg.RestoreTargets = false
	if _, err := restoreDestinationPins(cfg); err == nil {
		t.Fatal("catalog bypassed target pins")
	}
	a.config.CatalogJobs = false
	if scope := a.ClaimScope(); len(scope.Kinds) != 1 || len(scope.Catalogs) != 0 || scope.Kinds[0] != "backup" {
		t.Fatal("default scope changed")
	}
}

func TestCatalogRuntimeByteQuotaCountsUncommittedPayloads(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private native journal filesystem is qualified only on Linux/macOS")
	}
	root := testsupport.TempDir(t)
	if err := os.Mkdir(filepath.Join(root, "catalogs"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		execution := strings.Repeat("b", 31) + string("0123"[i])
		payload := filepath.Join(catalogPath(root, execution), "payload")
		if err := os.MkdirAll(payload, 0700); err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(filepath.Join(payload, "catalog.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(maxRestoreMetadata); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	a := &Adapter{config: Config{RuntimeDirectory: root}}
	if err := a.catalogQuota(0); err != nil {
		t.Fatal("byte-budget fixture invalid", err)
	}
	if err := a.catalogQuota(1); err == nil {
		t.Fatal("uncommitted payloads did not consume byte quota")
	}
}

func FuzzCatalogJournalRecords(f *testing.F) {
	req := catalogRequestRecord{Request: requestRecord{1, strings.Repeat("a", 32), "catalog-job", "daily", strings.Repeat("b", 32), 1, strings.Repeat("c", 64)}, IntentDigest: strings.Repeat("d", 64), RuntimeDigest: strings.Repeat("e", 64)}
	result := catalogResultRecord{Format: 1, RequestDigest: objectDigest(req), Status: "absent", Created: 1793577600, Quiescent: true}
	rawRequest, _ := json.Marshal(req)
	rawResult, _ := json.Marshal(result)
	f.Add(rawRequest, rawResult)
	f.Add([]byte(`{"request":null,"intent_digest":null}`), []byte(`{}`))
	f.Fuzz(func(t *testing.T, requestBytes, resultBytes []byte) {
		r, err := decodeCatalogRequest(requestBytes)
		if err != nil {
			return
		}
		if !validCatalogRequest(r) {
			t.Fatal("decoder accepted invalid request")
		}
		result, err := decodeCatalogResult(resultBytes, r)
		if err != nil {
			return
		}
		encoded, _ := json.Marshal(result)
		again, err := decodeCatalogResult(encoded, r)
		if err != nil || again != result {
			t.Fatal("accepted result did not survive strict re-encoding", err)
		}
		rebound := r
		rebound.IntentDigest = strings.Repeat("e", 64)
		if rebound.IntentDigest == r.IntentDigest {
			rebound.IntentDigest = strings.Repeat("f", 64)
		}
		if _, err := decodeCatalogResult(encoded, rebound); err == nil {
			t.Fatal("result rebound to another intent")
		}
	})
}

func TestCatalogRequestBindsEntireRuntimeAndImmutableIntent(t *testing.T) {
	a := &Adapter{config: Config{RuntimeDirectory: "/private/runtime"}, manifest: runtimeManifest{Format: 1, Instance: strings.Repeat("a", 32), EngineDigest: strings.Repeat("b", 64), CatalogJobs: true}}
	b := Binding{PolicyID: "daily", SourceID: "source", RepositoryID: "repo"}
	claim := state.Claim{Job: state.Job{ID: "catalog", PolicyID: "daily", Kind: state.CatalogJob}, ExecutionID: strings.Repeat("c", 32), Attempt: 1}
	intent := state.CatalogRequest{ID: claim.ID, PolicyID: claim.PolicyID, PointJobID: "backup", PointReference: strings.Repeat("d", 64), DestinationID: "target", DestinationDigest: strings.Repeat("e", 64), Created: time.Unix(1793577600, 0).UTC()}
	original := a.makeCatalogRequest(b, claim, intent)
	if !validCatalogRequest(original) {
		t.Fatal("valid bound request")
	}
	a.config.RuntimeDirectory = "/private/other-runtime"
	moved := a.makeCatalogRequest(b, claim, intent)
	if moved.RuntimeDigest == original.RuntimeDigest || moved.IntentDigest != original.IntentDigest {
		t.Fatal("runtime directory was not bound independently")
	}
	a.config.RuntimeDirectory = "/private/runtime"
	a.manifest.AuthorityEpoch++
	upgraded := a.makeCatalogRequest(b, claim, intent)
	if upgraded.RuntimeDigest == original.RuntimeDigest {
		t.Fatal("runtime epoch not bound")
	}
	a.manifest.AuthorityEpoch--
	a.manifest.EngineDigest = strings.Repeat("f", 64)
	if a.makeCatalogRequest(b, claim, intent).RuntimeDigest == original.RuntimeDigest {
		t.Fatal("engine profile not bound")
	}
	a.manifest.EngineDigest = strings.Repeat("b", 64)
	intent.DestinationDigest = strings.Repeat("f", 64)
	changed := a.makeCatalogRequest(b, claim, intent)
	if changed.IntentDigest == original.IntentDigest || changed.RuntimeDigest != original.RuntimeDigest {
		t.Fatal("private destination intent not bound independently")
	}
}
func TestCatalogResultAgeBoundaryAndFutureClock(t *testing.T) {
	created := time.Unix(1793577600, 0).UTC()
	r := catalogResultRecord{Status: "committed", Created: created.Unix()}
	for _, tc := range []struct {
		now  time.Time
		want bool
	}{{created.Add(-time.Nanosecond), false}, {created, true}, {created.Add(catalogMaxAge - time.Nanosecond), true}, {created.Add(catalogMaxAge), false}, {created.Add(catalogMaxAge + time.Second), false}, {time.Time{}, false}} {
		if catalogResultFresh(r, tc.now) != tc.want {
			t.Fatal("catalog TTL boundary changed", tc.now)
		}
	}
	r.Status = "absent"
	if catalogResultFresh(r, created) {
		t.Fatal("absent result acquired read validity")
	}
}

func TestCatalogRuntimeRejectsUnsupportedPrivateFilesystem(t *testing.T) {
	if privatefs.Supported() {
		t.Skip("unsupported private filesystem boundary only")
	}
	path := filepath.Join(testsupport.TempDir(t), "must-not-exist")
	owner, err := Initialize(context.Background(), Config{RuntimeDirectory: path, CatalogJobs: true})
	if err == nil {
		owner.Close()
		t.Fatal("unsupported catalog runtime initialized")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("unsupported catalog runtime mutated destination", err)
	}
}
