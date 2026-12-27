//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/testsupport"
)

type setupFixture struct {
	paths    setupPaths
	programs string
	engine   string
	setup    agentsetup.Setup
	issue    func(agentsetup.Request) string
	enrolled map[string]bool
	loseNext bool
	enrolls  int
	away     int // requests that get no answer first
}

func newSetupFixture(t *testing.T) *setupFixture {
	t.Helper()
	base := testsupport.TempDir(t)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	at := func(name string) string { return filepath.Join(base, name) }
	f := &setupFixture{paths: setupPaths{at("agent")}, programs: at("programs"), enrolled: map[string]bool{}}
	must(secrets.InitializeIdentity(at("offline")))
	must(secrets.InitializeIdentity(at("appliance")))
	must(pki.InitializeRoot(at("root"), at("offline/recipient.txt")))
	must(pki.CreateIntermediateRequest(at("inter-request"), at("appliance/recipient.txt")))
	must(pki.IssueIntermediate(at("root"), at("offline/identity.txt"), at("inter-request/request.pem"), at("inter")))
	rootPEM, e := os.ReadFile(at("root/ca.pem"))
	must(e)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(rootPEM)
	issuer, e := pki.LoadIntermediate(at("inter-request"), at("appliance/identity.txt"), at("inter/intermediate.pem"), roots, time.Now())
	must(e)
	f.issue = func(r agentsetup.Request) string {
		key, e := r.PublicKey()
		must(e)
		chain, e := issuer.IssueClient(key, pki.MaxLeafLifetime, time.Now())
		must(e)
		return string(chain)
	}
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256(r.TLS.PeerCertificates[0].Raw)
		peer := hex.EncodeToString(sum[:])
		if f.away > 0 {
			f.away--
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/identities/enroll":
			var body struct{ Token string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Token != "one-time-token" || f.enrolled[peer] {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			f.enrolls++
			f.enrolled[peer] = true
			if f.loseNext {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = io.WriteString(w, `{"id":"agent-pc","role":"agent"}`)
		case "/api/v1/agent/offers":
			if !f.enrolled[peer] {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, "[]")
		}
	}))
	front.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS13}
	front.Config.ErrorLog = log.New(io.Discard, "", 0)
	front.StartTLS()
	t.Cleanup(front.Close)
	// Installed programs belong to root and everybody may run them.
	must(os.Mkdir(f.programs, 0o755))
	must(os.WriteFile(filepath.Join(f.programs, "restic"), []byte("engine"), 0o755))
	must(os.WriteFile(filepath.Join(f.programs, "urbackupos-source-exec"), []byte("launcher"), 0o755))
	sum := func(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:]) }
	f.engine = sum("engine")
	must(os.Mkdir(at("documents"), 0o755))
	request, e := prepareComputer(f.paths)
	must(e)
	f.setup = agentsetup.Setup{
		Format: 1, Fingerprint: request.Fingerprint(), ControllerURLs: []string{front.URL},
		ServerCA: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw})), ClientCA: string(rootPEM),
		Certificate: f.issue(request), Token: "one-time-token", AgentID: "agent-pc", Instance: strings.Repeat("a", 32),
		Binding:            agentwire.Binding{SourceID: "pc", RepositoryID: "pool-pc", PolicyIDs: []string{"daily-pc"}},
		NativeRepositoryID: strings.Repeat("1", 64), NativeConfigSHA256: strings.Repeat("2", 64), SourcePath: at("documents"), LauncherSHA256: sum("launcher"),
	}
	return f
}

func (f *setupFixture) install(t *testing.T) error {
	t.Helper()
	data, err := json.Marshal(f.setup)
	if err != nil {
		t.Fatal(err)
	}
	setup, err := agentsetup.DecodeSetup(data)
	if err != nil {
		t.Fatal(err)
	}
	return installComputer(context.Background(), f.paths, f.programs, f.engine, setup)
}

func TestPrepareKeepsKeysAndPrintsNoSecret(t *testing.T) {
	dir := filepath.Join(testsupport.TempDir(t), "agent")
	var first, second bytes.Buffer
	for _, out := range []*bytes.Buffer{&first, &second} {
		if err := run(context.Background(), []string{"prepare", "--dir", dir}, out); err != nil {
			t.Fatal(err)
		}
	}
	if first.String() != second.String() {
		t.Fatal("repeated prepare changed the keys")
	}
	if _, err := agentsetup.DecodeRequest(first.String()); err != nil {
		t.Fatal("the form refuses the complete output", err)
	}
	block, fingerprint, ok := strings.Cut(first.String(), "Fingerprint: ")
	request, err := agentsetup.DecodeRequest(block)
	if !ok || err != nil || request.Fingerprint() != strings.TrimSpace(fingerprint) {
		t.Fatal("printed block not usable", err)
	}
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, _ error) error {
		if filepath.Base(path) == "identity.txt" {
			data, _ := os.ReadFile(path)
			if len(data) == 0 || strings.Contains(first.String(), strings.TrimSpace(string(data))) {
				t.Fatal("private key printed")
			}
		}
		return nil
	})
	// An interrupted key bundle is reported, never replaced.
	if err := os.Remove(filepath.Join(dir, "client-request", ".complete")); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"prepare", "--dir", dir}, io.Discard); err == nil {
		t.Fatal("incomplete key bundle accepted")
	}
}

// The server starts again when it takes over the plan of a new computer, which
// is just when its setup file is used.
func TestInstallWaitsForTheServerToComeBack(t *testing.T) {
	f := newSetupFixture(t)
	f.away = 4
	if err := f.install(t); err != nil || f.enrolls != 1 || f.away != 0 {
		t.Fatal(err, f.enrolls, f.away)
	}
	defer func(before time.Duration) { connectPatience = before }(connectPatience)
	connectPatience = 0
	f = newSetupFixture(t)
	f.away = 1000
	if err := f.install(t); err == nil {
		t.Fatal("connected without a server")
	}
}

func TestInstallConnectsAndMayBeRepeated(t *testing.T) {
	f := newSetupFixture(t)
	f.loseNext = true // the server accepted, its answer never arrived
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	cfg, err := readAgentConfig(f.paths.config())
	if err != nil || !cfg.Launcher.Remote || !cfg.CertificateRenewal || cfg.AgentID != "agent-pc" {
		t.Fatal("configuration not usable", err)
	}
	for path, digest := range map[string]string{cfg.Launcher.EnginePath: f.engine, cfg.Launcher.LauncherPath: f.setup.LauncherSHA256} {
		program, err := nativeexec.OpenBinary(path, digest)
		if err != nil {
			t.Fatal("agent cannot start its program", path, err)
		}
		program.Close()
	}
	before, _ := os.ReadFile(cfg.CertificateFile)
	// The same or an older file must not replace a working certificate.
	request, _ := readRequest(f.paths)
	f.setup.Certificate = f.issue(request)
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(cfg.CertificateFile); !bytes.Equal(before, after) || f.enrolls != 1 {
		t.Fatal("working certificate replaced")
	}
	// A new address of the same server is taken over without a new enrollment.
	f.setup.ControllerURLs = append(f.setup.ControllerURLs, "https://127.0.0.1:1")
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	if cfg, err := readAgentConfig(f.paths.config()); err != nil || len(cfg.ControllerURLs) != 2 || f.enrolls != 1 {
		t.Fatal("new address not saved", err)
	}
	// After a long absence a new invitation replaces only the certificate.
	clear(f.enrolled)
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(cfg.CertificateFile); bytes.Equal(before, after) || f.enrolls != 2 {
		t.Fatal("new invitation not used")
	}
}

// After an update of the server a computer keeps its programs until the same
// ones are installed on it, and then takes both.
func TestInstallTakesNewProgramsOnlyTogether(t *testing.T) {
	f := newSetupFixture(t)
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	before, err := readAgentConfig(f.paths.config())
	if err != nil {
		t.Fatal(err)
	}
	sum := func(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:]) }
	put := func(name string) {
		if err := os.WriteFile(filepath.Join(f.programs, name), []byte("new "+name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.engine, f.setup.LauncherSHA256 = sum("new restic"), sum("new urbackupos-source-exec")
	f.setup.ControllerURLs = append(f.setup.ControllerURLs, "https://127.0.0.1:1")
	for _, program := range []string{"", "restic"} {
		if program != "" {
			put(program)
		}
		if err := f.install(t); err != nil {
			t.Fatal(err)
		}
		if cfg, err := readAgentConfig(f.paths.config()); err != nil || !reflect.DeepEqual(cfg.Launcher, before.Launcher) || len(cfg.ControllerURLs) != 2 {
			t.Fatal("half a change of programs", err)
		}
	}
	put("urbackupos-source-exec")
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	cfg, err := readAgentConfig(f.paths.config())
	if err != nil {
		t.Fatal(err)
	}
	for path, digest := range map[string]string{cfg.Launcher.EnginePath: f.engine, cfg.Launcher.LauncherPath: f.setup.LauncherSHA256, before.Launcher.EnginePath: sum("engine")} {
		program, err := nativeexec.OpenBinary(path, digest)
		if err != nil {
			t.Fatal(path, err)
		}
		program.Close()
	}
	if cfg.Launcher.LauncherSHA256 != f.setup.LauncherSHA256 || f.enrolls != 1 {
		t.Fatal("new programs not used")
	}
}

func TestInstallRefusesWhatDoesNotBelongTogether(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *setupFixture){
		"other computer": func(t *testing.T, f *setupFixture) { f.setup.Fingerprint = "0000-0000" },
		"other launcher": func(t *testing.T, f *setupFixture) { f.setup.LauncherSHA256 = strings.Repeat("3", 64) },
		"other engine":   func(t *testing.T, f *setupFixture) { f.engine = strings.Repeat("3", 64) },
		"expired token":  func(t *testing.T, f *setupFixture) { f.setup.Token = "expired" },
		"missing source": func(t *testing.T, f *setupFixture) { f.setup.SourcePath += "-missing" },
		"source holds keys": func(t *testing.T, f *setupFixture) {
			f.setup.SourcePath = filepath.Dir(f.paths.base)
		},
		"certificate of another key": func(t *testing.T, f *setupFixture) {
			other, err := prepareComputer(setupPaths{f.paths.base + "-other"})
			if err != nil {
				t.Fatal(err)
			}
			f.setup.Certificate = f.issue(other)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			change(t, f)
			if err := f.install(t); err == nil {
				t.Fatal("accepted")
			}
			if _, err := os.Lstat(f.paths.config()); !os.IsNotExist(err) {
				t.Fatal("configuration published after a refusal")
			}
			if f.enrolls != 0 {
				t.Fatal("computer enrolled after a refusal")
			}
		})
	}
	f := newSetupFixture(t)
	if err := f.install(t); err != nil {
		t.Fatal(err)
	}
	f.setup.Binding.PolicyIDs = []string{"another-plan"}
	if err := f.install(t); err == nil {
		t.Fatal("existing setup replaced by another plan")
	}
}

// The launcher refuses to read files as root. Keys created by root would lead
// to an agent that connects and then fails every backup.
func TestPrepareRefusesRoot(t *testing.T) {
	dir := filepath.Join(testsupport.TempDir(t), "agent")
	defer func(before func() int) { effectiveUser = before }(effectiveUser)
	effectiveUser = func() int { return 0 }
	if e := runPrepare([]string{"--dir", dir}, io.Discard); e == nil || !strings.Contains(e.Error(), "root") {
		t.Fatal(e)
	}
	if _, e := os.Lstat(dir); !os.IsNotExist(e) {
		t.Fatal("directory created", e)
	}
	effectiveUser = func() int { return 1000 }
	if e := runPrepare([]string{"--dir", dir}, io.Discard); e != nil {
		t.Fatal(e)
	}
}
