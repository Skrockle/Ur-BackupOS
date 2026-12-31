package server

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/testsupport"
)

func writeAgentPrograms(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range agentPrograms {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("program "+name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAgentPackageHoldsOnlyTheProgramsWithTheirRights(t *testing.T) {
	dir := testsupport.TempDir(t)
	writeAgentPrograms(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "urbackupos-server"), []byte("not for computers"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := &agentPackage{directory: dir}
	sum, size, err := p.facts()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := p.write(&out); err != nil {
		t.Fatal(err)
	}
	if got := sha256.Sum256(out.Bytes()); hex.EncodeToString(got[:]) != sum || int64(out.Len()) != size {
		t.Fatal("shown checksum or size differs from the download")
	}
	want := map[string]int64{"": 0o755, "restic": 0o755, "urbackupos-agent": 0o755, "urbackupos-source-exec": 0o755, "urbackupos-agent@.service": 0o644, "LICENSE-restic.txt": 0o644}
	for archive := tar.NewReader(&out); ; {
		h, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimPrefix(h.Name, "urbackupos-agent/")
		if mode, ok := want[name]; !ok || h.Mode != mode || h.Uid != 0 || h.Gid != 0 || (name != "" && h.Typeflag != tar.TypeReg) {
			t.Fatal("unexpected entry", h.Name, h.Mode, h.Uid)
		}
		data, _ := io.ReadAll(archive)
		if strings.HasPrefix(name, "urbackupos-agent") && !strings.Contains(name, "@") && string(data) != "program "+name {
			t.Fatal("wrong content", name)
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Fatal("missing", want)
	}
	// An exchanged program gives a new checksum, a missing or linked one no package.
	replaced := filepath.Join(dir, "urbackupos-agent")
	if err := os.WriteFile(replaced, []byte("another program"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replaced, time.Time{}, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if again, _, err := p.facts(); err != nil || again == sum {
		t.Fatal("old checksum kept", err)
	}
	if err := os.Remove(replaced); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.facts(); err == nil {
		t.Fatal("package without the agent")
	}
	if err := os.Symlink(filepath.Join(dir, "urbackupos-server"), replaced); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.facts(); err == nil {
		t.Fatal("link followed")
	}
}

func TestAgentPackageDownload(t *testing.T) {
	f, admin, root := computerConsole(t)
	const button = `href="` + agentPackagePath + `"`
	if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/agents/setup", nil); code != 200 || strings.Contains(body, button) {
		t.Fatal("button without programs", code)
	}
	if code, _ := catalogBrowserCall(t, f, admin, "GET", agentPackagePath, nil); code != 404 {
		t.Fatal("download without programs", code)
	}
	writeAgentPrograms(t, filepath.Join(root, "programs"))
	if err := os.WriteFile(filepath.Join(root, "ca.pem"), []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, body := catalogBrowserCall(t, f, admin, "GET", agentPackagePath, nil)
	if code != 200 {
		t.Fatal("download", code)
	}
	sum := sha256.Sum256([]byte(body))
	if _, page := catalogBrowserCall(t, f, admin, "GET", "/admin/agents/setup", nil); !strings.Contains(page, button) || !strings.Contains(page, hex.EncodeToString(sum[:])) || !strings.Contains(page, "amd64") || !strings.Contains(page, "urbackupos-agent prepare") {
		t.Fatal("button, checksum or processor missing")
	}
	if code, _ := catalogBrowserCall(t, f, admin, "GET", agentPackagePath+"?x=1", nil); code != 405 {
		t.Fatal("query accepted", code)
	}
}

func TestOlderAgentIsPointedOut(t *testing.T) {
	store := agentDispatchEvidenceStore(t)
	agentDispatchEnroll(t, store)
	registry, _ := agentDispatchRegistry(t, agentDispatchDailyRegistration("agent"))
	service := agentDispatchTestService(t, store, registry, 0)
	service.presence, service.built = time.Minute, time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	seen := func(header string) bool {
		service.present("agent")
		service.reported("agent", header)
		return service.outdated("daily")
	}
	if service.outdated("daily") {
		t.Fatal("agent never seen called older")
	}
	service.reported("agent", "")
	if service.outdated("daily") {
		t.Fatal("agent without presence counted")
	}
	if !seen("Go-http-client/1.1") || !seen(agentwire.UserAgent(service.built.Add(-time.Second))) {
		t.Fatal("older agent not recognised")
	}
	if seen(agentwire.UserAgent(service.built)) || seen(agentwire.UserAgent(service.built.Add(time.Hour))) {
		t.Fatal("current agent called older")
	}
	row := computerRow(browserView{Language: "en"}, ComputerStatus{Setup: ComputerSetup{Name: "laptop"}, Step: ComputerPrepared, Rescued: true}, planRunFacts{Outdated: map[string]bool{"laptop": true}})
	if !row.Outdated {
		t.Fatal("row hides the older agent")
	}
	service.built = time.Time{}
	if seen("") {
		t.Fatal("compared without a known version of the server")
	}
}
