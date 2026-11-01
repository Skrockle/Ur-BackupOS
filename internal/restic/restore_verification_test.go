package restic

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func TestRestoreVerificationJournalsRequireExplicitZeroFacts(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private journal unsupported")
	}
	check := restoreVerificationCheck{Format: 1, StartDigest: strings.Repeat("a", 64), ProcessDigest: strings.Repeat("b", 64), RootDigest: strings.Repeat("c", 64), CatalogDigest: strings.Repeat("d", 64)}
	result := restoreVerificationResult{1, objectDigest(check), strings.Repeat("e", 64), time.Now().UTC(), 0}
	for _, field := range []string{"entries", "files", "bytes", "verification_millis"} {
		t.Run(field, func(t *testing.T) {
			kind, member := "restic-restore-verify-check-v1", "check.json"
			var value any = check
			if field == "verification_millis" {
				kind, member, value = "restic-restore-verification-v1", "result.json", result
			}
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) != nil {
				t.Fatal("fixture")
			}
			delete(fields, field)
			path := filepath.Join(testsupport.TempDir(t), "incomplete")
			if err := writeRestoreBundle(path, kind, member, fields); err != nil {
				t.Fatal(err)
			}
			if field == "verification_millis" {
				if readRestoreVerificationResult(path, check, result) == nil {
					t.Fatal("missing explicit verification time accepted")
				}
			} else if readRestoreVerificationCheck(path, check) == nil {
				t.Fatal("missing explicit inventory counter accepted")
			}
		})
	}
}

func TestRestoreVerificationJournalsBindCheckAndRefuseOverwrite(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private journal unsupported")
	}
	base := testsupport.TempDir(t)
	check := restoreVerificationCheck{1, strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64), 1, 1, 7}
	checkPath := filepath.Join(base, "check")
	if writeRestoreBundle(checkPath, "restic-restore-verify-check-v1", "check.json", check) != nil || readRestoreVerificationCheck(checkPath, check) != nil {
		t.Fatal("check round trip failed")
	}
	changed := check
	changed.CatalogDigest = strings.Repeat("e", 64)
	if readRestoreVerificationCheck(checkPath, changed) == nil || writeRestoreBundle(checkPath, "restic-restore-verify-check-v1", "check.json", changed) == nil {
		t.Fatal("check rebound or overwritten")
	}
	result := restoreVerificationResult{1, objectDigest(check), strings.Repeat("f", 64), time.Now().UTC(), 123}
	resultPath := filepath.Join(base, "result")
	if writeRestoreBundle(resultPath, "restic-restore-verification-v1", "result.json", result) != nil || readRestoreVerificationResult(resultPath, check, result) != nil {
		t.Fatal("result round trip failed")
	}
	if readRestoreVerificationResult(resultPath, changed, result) == nil {
		t.Fatal("result accepted different check")
	}
	if writeRestoreBundle(resultPath, "restic-restore-verification-v1", "result.json", result) == nil {
		t.Fatal("verification result overwritten")
	}
}
