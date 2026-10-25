package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ur-backupos/internal/storage"
)

const poolJSON = `{"disks":[{"id":"a","physical_id":"pa","usable_bytes":4},{"id":"b","physical_id":"pb","usable_bytes":4},{"id":"c","physical_id":"pc","usable_bytes":8},{"id":"d","physical_id":"pd","usable_bytes":8},{"id":"e","physical_id":"pe","usable_bytes":8},{"id":"f","physical_id":"pf","usable_bytes":8}]}`
const archiveJSON = `{"points":[{"id":"delta","committed":true,"depends_on":["base"]},{"id":"base","committed":true}],"requested":["delta"]}`
const clientJSON = `{"report":{"protocol_version":1,"os":"linux","arch":"amd64","capabilities":["encrypted_transport","encrypted_content","deduplication","compression","file_backup","source_access"]},"qualification":{"approved":true,"required":["file_backup","source_access"]}}`

func inputFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStoragePlanUsesRealPlannerWithoutChangingInput(t *testing.T) {
	path := inputFile(t, poolJSON)
	var out, diagnostics bytes.Buffer
	if code := Run([]string{"storage-plan", path}, &out, &diagnostics); code != 0 {
		t.Fatalf("exit %d: %s", code, diagnostics.String())
	}
	var plan storage.Plan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.UsableBytes != 24 || plan.ParityBytes != 16 || len(plan.Groups) != 2 {
		t.Fatalf("wrong capacity: %+v", plan)
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != poolJSON {
		t.Fatalf("input was modified: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("command wrote additional files: %v %v", entries, err)
	}
	if diagnostics.Len() != 0 {
		t.Fatalf("successful command wrote diagnostics: %s", diagnostics.String())
	}
}

func TestArchiveClosureUsesRealDependencies(t *testing.T) {
	var out, diagnostics bytes.Buffer
	code := Run([]string{"archive-closure", inputFile(t, archiveJSON)}, &out, &diagnostics)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, diagnostics.String())
	}
	var result struct {
		RequiredPoints []string `json:"required_points"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.RequiredPoints, []string{"base", "delta"}) {
		t.Fatalf("lost archive dependencies: %v", result.RequiredPoints)
	}
}

func TestClientCheckRequiresActualPolicy(t *testing.T) {
	var out, diagnostics bytes.Buffer
	if code := Run([]string{"client-check", inputFile(t, clientJSON)}, &out, &diagnostics); code != 0 {
		t.Fatalf("exit %d: %s", code, diagnostics.String())
	}
	var result struct {
		Ready bool `json:"ready"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || !result.Ready {
		t.Fatalf("wrong client result: %s %v", out.String(), err)
	}
	unqualifiedMac := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(clientJSON, `"linux"`, `"darwin"`), `"amd64"`, `"arm64"`), `"approved":true`, `"approved":false`)
	out.Reset()
	diagnostics.Reset()
	if code := Run([]string{"client-check", inputFile(t, unqualifiedMac)}, &out, &diagnostics); code != 1 || out.Len() != 0 {
		t.Fatalf("unqualified Mac yielded success: exit=%d out=%s err=%s", code, out.String(), diagnostics.String())
	}
}

func TestCommandsFailClosedForInvalidJSON(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"unknown field", strings.TrimSuffix(poolJSON, "}") + `,"format_disk":true}`},
		{"unknown nested field", strings.Replace(poolJSON, `"id":"a"`, `"id":"a","mount":true`, 1)},
		{"multiple JSON values", poolJSON + " {}"},
		{"trailing garbage", poolJSON + " invalid"},
		{"oversized", poolJSON + strings.Repeat(" ", 1<<20)},
		{"invalid JSON", "{"},
		{"null input", "null"},
		{"wrong field type", `{"disks":"not an inventory"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			code := Run([]string{"storage-plan", inputFile(t, tc.body)}, &out, &diagnostics)
			if code != 1 || out.Len() != 0 || diagnostics.Len() == 0 {
				t.Fatalf("invalid input did not fail closed: exit=%d out=%s err=%s", code, out.String(), diagnostics.String())
			}
		})
	}
}

func TestCommandRejectsInvalidArchive(t *testing.T) {
	var out, diagnostics bytes.Buffer
	code := Run([]string{"archive-closure", inputFile(t, `{"points":[{"id":"delta","committed":true,"depends_on":["lost"]}],"requested":["delta"]}`)}, &out, &diagnostics)
	if code != 1 || out.Len() != 0 || diagnostics.Len() == 0 {
		t.Fatalf("incomplete archive accepted: %d %s %s", code, out.String(), diagnostics.String())
	}
}

func TestDuplicateAndAliasedFieldsCannotEraseArchiveDependencies(t *testing.T) {
	for _, body := range []string{
		`{"points":[{"id":"delta","committed":true,"depends_on":["missing-base"],"depends_on":[]}],"requested":["delta"]}`,
		`{"points":[{"id":"delta","committed":true,"depends_on":["missing-base"],"DEPENDS_ON":[]}],"requested":["delta"]}`,
		`{"points":[{"id":"delta","committed":true}],"requested":["missing-base"],"requested":["delta"]}`,
	} {
		var out, diagnostics bytes.Buffer
		if code := Run([]string{"archive-closure", inputFile(t, body)}, &out, &diagnostics); code != 1 || out.Len() != 0 || diagnostics.Len() == 0 {
			t.Fatalf("ambiguous input accepted: exit=%d out=%s err=%s", code, out.String(), diagnostics.String())
		}
	}
}

func TestUsageAndFileErrorsHaveDistinctExitCodes(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown", "input.json"}, {"storage-plan"}, {"storage-plan", "a", "b"}} {
		var out, diagnostics bytes.Buffer
		if code := Run(args, &out, &diagnostics); code != 2 || out.Len() != 0 || diagnostics.Len() == 0 {
			t.Fatalf("wrong usage result for %v: %d %s %s", args, code, out.String(), diagnostics.String())
		}
	}
	var out, diagnostics bytes.Buffer
	if code := Run([]string{"storage-plan", filepath.Join(t.TempDir(), "missing.json")}, &out, &diagnostics); code != 1 || out.Len() != 0 {
		t.Fatalf("missing file result: %d %s %s", code, out.String(), diagnostics.String())
	}
	if code := Run([]string{"storage-plan", t.TempDir()}, &out, &diagnostics); code != 1 {
		t.Fatalf("directory must not be read as JSON: %d", code)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed output") }

func TestOutputFailureIsNotReportedAsSuccess(t *testing.T) {
	var diagnostics bytes.Buffer
	if code := Run([]string{"storage-plan", inputFile(t, poolJSON)}, brokenWriter{}, &diagnostics); code != 1 || diagnostics.Len() == 0 {
		t.Fatalf("output failure not reported: %d %s", code, diagnostics.String())
	}
}
