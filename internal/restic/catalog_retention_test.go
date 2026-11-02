package restic

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func retirementFixture(t *testing.T) (string, catalogEvidence, state.Claim, catalogRetirementRecord) {
	t.Helper()
	path, request, payload, result := catalogJournalFixture(t)
	if err := privatefs.CreateBoundedBundle(filepath.Join(path, "payload"), "restic-catalog-payload-v1", map[string][]byte{"catalog.json": payload}, maxRestoreMetadata); err != nil {
		t.Fatal(err)
	}
	if err := writeRestoreBundle(filepath.Join(path, "result"), "restic-catalog-result-v1", "result.json", result); err != nil {
		t.Fatal(err)
	}
	claim := state.Claim{Job: state.Job{ID: request.Request.JobID, PolicyID: request.Request.PolicyID, Kind: state.CatalogJob, State: "succeeded"}, ExecutionID: request.Request.ExecutionID, Attempt: request.Request.Attempt, Reference: objectDigest(result)}
	proof, err := readCatalogJournal(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	retired := makeCatalogRetirement(request, result, claim, catalogBytesDigest(payload), len(payload), time.Unix(result.Created, 0).Add(catalogMaxAge))
	return path, proof, claim, retired
}
func TestCatalogRetirementPreservesProofAndResumesEveryUnlink(t *testing.T) {
	for _, stage := range []string{"complete-stage", "final", "data-removed", "marker-removed", "empty-payload", "payload-removed"} {
		t.Run(stage, func(t *testing.T) {
			path, proof, claim, retired := retirementFixture(t)
			if !catalogRetirementAuthority(claim, proof) {
				t.Fatal("invalid fixture authority")
			}
			requestBefore, err := os.ReadFile(filepath.Join(path, "request", "request.json"))
			if err != nil {
				t.Fatal(err)
			}
			resultBefore, err := os.ReadFile(filepath.Join(path, "result", "result.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := writeRestoreBundle(filepath.Join(path, "retiring"), "restic-catalog-retired-v1", "retired.json", retired); err != nil {
				t.Fatal(err)
			}
			if stage == "complete-stage" {
				if _, err := readCatalogJournal(context.Background(), path); err == nil {
					t.Fatal("unpublished stage was readable")
				}
			}
			loaded, err := readCatalogRetirement(filepath.Join(path, "retiring"), proof.request, *proof.result)
			if err != nil || loaded != retired || loaded.StateDigest != catalogTerminalDigest(claim) {
				t.Fatal("retirement binding", err)
			}
			if err := promoteCatalogRetirement(path); err != nil {
				t.Fatal(err)
			}
			switch stage {
			case "data-removed":
				if err := os.Remove(filepath.Join(path, "payload", "catalog.json")); err != nil {
					t.Fatal(err)
				}
			case "marker-removed":
				if err := os.Remove(filepath.Join(path, "payload", ".complete")); err != nil {
					t.Fatal(err)
				}
			case "empty-payload", "payload-removed":
				if err := removeCatalogFiles(filepath.Join(path, "payload"), []string{"catalog.json", ".complete"}, maxRestoreMetadata); err != nil {
					t.Fatal(err)
				}
				if stage == "payload-removed" {
					if err := os.Remove(filepath.Join(path, "payload")); err != nil {
						t.Fatal(err)
					}
				}
			}
			observed, err := readCatalogJournal(context.Background(), path)
			if err != nil || observed.retired == nil || observed.payload != nil {
				t.Fatal("retired partial state not recognized", err)
			}
			if err := purgeRetiredCatalogPayload(path, retired); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(path, "payload")); !os.IsNotExist(err) {
				t.Fatal("payload survived cleanup", err)
			}
			if err := purgeRetiredCatalogPayload(path, retired); err != nil {
				t.Fatal("repeat cleanup not idempotent", err)
			}
			after, err := os.ReadFile(filepath.Join(path, "request", "request.json"))
			if err != nil || string(after) != string(requestBefore) {
				t.Fatal("request changed")
			}
			after, err = os.ReadFile(filepath.Join(path, "result", "result.json"))
			if err != nil || string(after) != string(resultBefore) {
				t.Fatal("result changed")
			}
			if observed.retired.Marked < observed.retired.Expires {
				t.Fatal("premature retirement")
			}
		})
	}
}
func TestCatalogRetirementRejectsChangedFieldsAndForeignPayload(t *testing.T) {
	path, proof, claim, retired := retirementFixture(t)
	for _, change := range []func(*catalogRetirementRecord){func(r *catalogRetirementRecord) { r.Actor = "agent" }, func(r *catalogRetirementRecord) { r.Format = 2 }, func(r *catalogRetirementRecord) { r.RequestDigest = strings.Repeat("f", 64) }, func(r *catalogRetirementRecord) { r.ResultDigest = strings.Repeat("f", 64) }, func(r *catalogRetirementRecord) { r.PayloadDigest = strings.Repeat("f", 64) }, func(r *catalogRetirementRecord) { r.PayloadBytes++ }, func(r *catalogRetirementRecord) { r.StateDigest = "invalid" }, func(r *catalogRetirementRecord) { r.Expires-- }, func(r *catalogRetirementRecord) { r.Marked = r.Expires - 1 }} {
		candidate := retired
		change(&candidate)
		dir := filepath.Join(testsupport.TempDir(t), "marker")
		if err := writeRestoreBundle(dir, "restic-catalog-retired-v1", "retired.json", candidate); err != nil {
			t.Fatal(err)
		}
		if _, err := readCatalogRetirement(dir, proof.request, *proof.result); err == nil {
			t.Fatal("changed retirement accepted")
		}
	}
	for _, change := range []func(*state.Claim){func(c *state.Claim) { c.State = "running" }, func(c *state.Claim) { c.Reference = strings.Repeat("f", 64) }, func(c *state.Claim) { c.ExecutionID = strings.Repeat("f", 32) }, func(c *state.Claim) { c.Kind = "backup" }, func(c *state.Claim) { c.PolicyID = "foreign" }} {
		c := claim
		change(&c)
		if catalogRetirementAuthority(c, proof) {
			t.Fatal("foreign or active authority accepted")
		}
	}
	if err := writeRestoreBundle(filepath.Join(path, "retired"), "restic-catalog-retired-v1", "retired.json", retired); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(path, "payload", "foreign")
	if err := os.WriteFile(foreign, []byte("must remain"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := purgeRetiredCatalogPayload(path, retired); err == nil {
		t.Fatal("foreign member deleted")
	}
	if raw, err := os.ReadFile(foreign); err != nil || string(raw) != "must remain" {
		t.Fatal("foreign member lost")
	}
	if _, err := os.Stat(filepath.Join(path, "payload", "catalog.json")); err != nil {
		t.Fatal("failure partially erased original payload")
	}
}
func TestCatalogRetirementLinkAndHardlinkRefusal(t *testing.T) {
	for _, mode := range []string{"symlink", "hardlink"} {
		t.Run(mode, func(t *testing.T) {
			path, _, _, retired := retirementFixture(t)
			file := filepath.Join(path, "payload", "catalog.json")
			original := filepath.Join(path, "saved-original")
			if err := os.Rename(file, original); err != nil {
				t.Fatal(err)
			}
			var err error
			if mode == "symlink" {
				err = os.Symlink(original, file)
			} else {
				err = os.Link(original, file)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := purgeRetiredCatalogPayload(path, retired); err == nil {
				t.Fatal("aliased payload accepted")
			}
			if _, err := os.Stat(original); err != nil {
				t.Fatal("original alias target lost")
			}
		})
	}
}
func TestCatalogRetirementCrashHelper(t *testing.T) {
	path := os.Getenv("URBACKUPOS_CATALOG_RETIRE_CRASH")
	if path == "" {
		return
	}
	phase := os.Getenv("URBACKUPOS_CATALOG_RETIRE_PHASE")
	proof, err := readCatalogJournal(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	claim := state.Claim{Job: state.Job{ID: proof.request.Request.JobID, PolicyID: proof.request.Request.PolicyID, Kind: state.CatalogJob, State: "succeeded"}, ExecutionID: proof.request.Request.ExecutionID, Attempt: proof.request.Request.Attempt, Reference: objectDigest(*proof.result)}
	retired := makeCatalogRetirement(proof.request, *proof.result, claim, proof.result.PayloadDigest, proof.result.PayloadBytes, time.Unix(proof.result.Created, 0).Add(catalogMaxAge))
	if phase == "partial-stage" {
		if err := os.Mkdir(filepath.Join(path, "retiring"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "retiring", "retired.json"), []byte(`{"format":`), 0600); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	if err := writeRestoreBundle(filepath.Join(path, "retiring"), "restic-catalog-retired-v1", "retired.json", retired); err != nil {
		t.Fatal(err)
	}
	if phase == "stage" {
		os.Exit(0)
	}
	if err := promoteCatalogRetirement(path); err != nil {
		t.Fatal(err)
	}
	if phase == "renamed" {
		os.Exit(0)
	}
	if err := removeCatalogFiles(filepath.Join(path, "payload"), []string{"catalog.json"}, maxRestoreMetadata); err != nil {
		t.Fatal(err)
	}
	if phase == "data-unlinked" {
		os.Exit(0)
	}
	if err := removeCatalogFiles(filepath.Join(path, "payload"), []string{".complete"}, maxRestoreMetadata); err != nil {
		t.Fatal(err)
	}
	if phase == "marker-unlinked" {
		os.Exit(0)
	}
	if err := purgeRetiredCatalogPayload(path, retired); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
func TestCatalogRetirementActualProcessLossBoundaries(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"partial-stage", "stage", "renamed", "data-unlinked", "marker-unlinked", "root-removed"} {
		t.Run(phase, func(t *testing.T) {
			path, proof, _, retired := retirementFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, self, "-test.run=^TestCatalogRetirementCrashHelper$")
			cmd.Env = append(os.Environ(), "URBACKUPOS_CATALOG_RETIRE_CRASH="+path, "URBACKUPOS_CATALOG_RETIRE_PHASE="+phase)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("crash helper %s: %v %s", phase, err, output)
			}
			if phase == "partial-stage" {
				if _, err := readCatalogPayload(context.Background(), path, proof.result); err != nil {
					t.Fatal("unpublished stage lost original payload", err)
				}
				if err := discardPartialCatalogRetirement(path); err != nil {
					t.Fatal(err)
				}
				if _, err := readCatalogJournal(context.Background(), path); err != nil {
					t.Fatal("partial stage rollback not readable", err)
				}
				return
			}
			if phase == "stage" {
				if _, err := readCatalogRetirement(filepath.Join(path, "retiring"), proof.request, *proof.result); err != nil {
					t.Fatal(err)
				}
				if err := promoteCatalogRetirement(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := purgeRetiredCatalogPayload(path, retired); err != nil {
				t.Fatal("resume cleanup", err)
			}
			after, err := readCatalogJournal(context.Background(), path)
			if err != nil || after.retired == nil || after.payload != nil || after.request != proof.request || *after.result != *proof.result {
				t.Fatal("retirement resume changed evidence", err)
			}
		})
	}
}
func FuzzCatalogRetirement(f *testing.F) {
	request := catalogRequestRecord{Request: requestRecord{1, strings.Repeat("a", 32), "catalog-job", "daily", strings.Repeat("b", 32), 1, strings.Repeat("c", 64)}, IntentDigest: strings.Repeat("d", 64), RuntimeDigest: strings.Repeat("e", 64)}
	result := catalogResultRecord{Format: 1, RequestDigest: objectDigest(request), Status: "committed", SnapshotID: strings.Repeat("a", 64), SnapshotDigest: strings.Repeat("b", 64), SnapshotTime: time.Unix(1793577600, 0).UTC(), PayloadDigest: strings.Repeat("c", 64), PayloadBytes: 24, Created: 1793577600, Quiescent: true}
	claim := state.Claim{Job: state.Job{ID: "catalog-job", PolicyID: "daily", Kind: state.CatalogJob, State: "succeeded"}, ExecutionID: request.Request.ExecutionID, Attempt: 1, Reference: objectDigest(result)}
	retired := makeCatalogRetirement(request, result, claim, result.PayloadDigest, result.PayloadBytes, time.Unix(result.Created, 0).Add(catalogMaxAge))
	raw, _ := json.Marshal(retired)
	f.Add(raw)
	f.Add([]byte(`{"format":1}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		r, err := decodeCatalogRetirement(raw, request, result)
		if err != nil {
			return
		}
		if r.StateDigest == "" || r.Marked < r.Expires || r.ResultDigest != objectDigest(result) || r.PayloadDigest != result.PayloadDigest {
			t.Fatal("accepted unbound retirement")
		}
		encoded, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		again, err := decodeCatalogRetirement(encoded, request, result)
		if err != nil || r != again {
			t.Fatal("retirement did not survive strict encoding", err)
		}
		rebound := result
		rebound.Created++
		if _, err := decodeCatalogRetirement(encoded, request, rebound); err == nil {
			t.Fatal("retirement rebound to changed result")
		}
	})
}
