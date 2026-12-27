//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

// TestAgentPlansTakeoverAusRustFS drives the plan bundles with the real engine
// and launcher: the server takes a plan over by restarting itself, restores a
// computer's point from RustFS, takes a second plan over after that finished
// restore and restores again.
func TestAgentPlansTakeoverAusRustFS(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	s3EnsureBucket(t, env)
	runAgentPointProductRestore(t, &env, true)
}

func runAgentPlansRestore(t *testing.T, f launcherFixture, store *state.Store, metadata productRestoreMetadata, first server.AgentPlan, vaultIdentity string) {
	ctx := context.Background()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	// A second computer with its own target; its repository is never read.
	second := first
	second.PolicyID, second.AgentID, second.Bucket = "second", "agent-second", first.Bucket+"-2"
	second.Password.ID, second.AccessKey.ID, second.SecretKey.ID = "second-password", "second-access", "second-secret"
	must(store.CreateSource(ctx, state.Source{ID: "second-pc", Kind: "linux"}))
	must(store.CreateTarget(ctx, state.Target{ID: "second-pool", Kind: "s3"}))
	must(store.CreatePolicy(ctx, state.Policy{ID: "second", SourceID: "second-pc", TargetID: "second-pool"}))
	for id, purpose := range map[string]string{"second-password": "restic-password", "second-access": "s3-access-key", "second-secret": "s3-secret-key"} {
		must(store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: id, SourceID: "second-pc", RepositoryID: "second-pool", Purpose: purpose}, 0, []byte("synthetic-second")))
	}
	directory := store.Directory()
	must(store.Close())

	programs := filepath.Join(f.l.root, "programs")
	must(os.Mkdir(programs, 0o700))
	for name, from := range map[string]string{"restic": f.l.bin, "urbackupos-source-exec": os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN")} {
		data, e := os.ReadFile(from)
		must(e)
		must(os.WriteFile(filepath.Join(programs, name), data, 0o700))
	}
	plans := server.AgentPlans{Directory: filepath.Join(f.l.root, "plans"), RuntimeDirectory: filepath.Join(f.l.root, "plan-runtime"), ProgramDirectory: programs, VaultIdentity: vaultIdentity}
	must(server.InitializeAgentPlans(plans))

	ca := issueNetworkCertificate(t, nil, 980, false)
	certificate := issueNetworkCertificate(t, &ca, 981, true)
	admin := issueNetworkCertificate(t, &ca, 982, false)
	roots := x509.NewCertPool()
	roots.AddCert(ca.parsed)
	credential, e := access.VerifyClientCertificate(admin.parsed, roots, nil, time.Now())
	must(e)
	write := func(name string, data []byte) string {
		p := filepath.Join(f.l.root, name)
		must(os.WriteFile(p, data, 0o600))
		return p
	}
	cfg := server.Config{
		Listen:            "127.0.0.1:0",
		CertificateFile:   write("plans-server.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.parsed.Raw})),
		KeyFile:           write("plans-server.key", certificate.pem),
		ClientCAFile:      write("plans-ca.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.parsed.Raw})),
		StateDir:          directory,
		ManagedIdentities: true,
		Clients:           []server.Client{{ID: "admin", Role: "administrator", Fingerprint: credential.Fingerprint()}},
		AgentPlans:        &plans,
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{admin.certificate}, MinVersion: tls.VersionTLS13}, DisableKeepAlives: true}
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}

	type running struct {
		*server.Server
		origin string
		cancel context.CancelFunc
		done   chan error
	}
	start := func(active ...string) running {
		t.Helper()
		listener, e := net.Listen("tcp", "127.0.0.1:0")
		must(e)
		s, e := server.New(cfg)
		must(e)
		runCtx, cancel := context.WithCancel(ctx)
		r := running{s, "https://" + listener.Addr().String(), cancel, make(chan error, 1)}
		go func() { r.done <- s.Serve(runCtx, listener) }()
		t.Cleanup(cancel)
		for until := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
			status, ok := s.PlanStatus()
			if ok && status.Phase == server.PlansActive && len(status.Blocked) == 0 && reflect.DeepEqual(status.Active, active) {
				return r
			}
			if !ok || status.Phase == server.PlansStopped || len(status.Blocked) != 0 || time.Now().After(until) {
				t.Fatalf("plans not active: %+v", status)
			}
		}
	}
	add := func(r running, plan server.AgentPlan) {
		t.Helper()
		must(r.AddAgentPlan(ctx, state.LocalVaultCaller(), plan))
		select {
		case e := <-r.done:
			if !errors.Is(e, server.ErrRestart) {
				t.Fatal("server did not ask for a restart:", e)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("takeover did not happen")
		}
	}
	jobState := func(r running, id string) string {
		t.Helper()
		response, e := client.Get(r.origin + "/api/v1/jobs/" + id)
		must(e)
		defer response.Body.Close()
		var job state.Job
		if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 8192)).Decode(&job) != nil {
			t.Fatal("job state unavailable", id, response.StatusCode)
		}
		return job.State
	}
	restore := func(r running, id, path string) {
		t.Helper()
		body, e := json.Marshal(map[string]any{"id": id, "point_job_id": "job", "destination_id": "restore-daily", "paths": []string{path}})
		must(e)
		response, e := client.Post(r.origin+"/api/v1/restores", "application/json", bytes.NewReader(body))
		must(e)
		response.Body.Close()
		if response.StatusCode != http.StatusAccepted {
			t.Fatal("restore refused", id, response.StatusCode)
		}
		for until := time.Now().Add(2 * time.Minute); ; time.Sleep(100 * time.Millisecond) {
			got := jobState(r, id)
			if got == "succeeded" {
				return
			}
			if got == "failed" || time.Now().After(until) {
				t.Fatal("restore", id, got)
			}
		}
	}

	// The fixture queues a backup for a computer that never asks for work. It
	// must stay queued and hold no lock against the restores.
	began := time.Now()
	step := func(name string) { t.Logf("%s after %s", name, time.Since(began).Round(time.Second)) }
	r := start()
	add(r, first)
	step("first plan written")
	r = start("daily")
	step("first plan active")
	restore(r, "whole", ".")
	step("whole restore finished")
	add(r, second)
	step("second plan written")
	r = start("daily", "second")
	step("second plan active")
	if got := jobState(r, "whole"); got != "succeeded" {
		t.Fatal("finished restore lost by the takeover:", got)
	}
	restore(r, "one-file", "kept.txt")
	step("selected restore finished")
	r.cancel()
	if e := <-r.done; e != nil {
		t.Fatal(e)
	}

	final, e := state.Open(ctx, directory)
	must(e)
	inventory, e := final.Inventory(ctx)
	must(e)
	must(final.Close())
	boxes := map[string]string{}
	for _, job := range inventory {
		if job.Kind == "restore" {
			boxes[job.ID] = filepath.Join(plans.Directory, "daily", "restore-target", "restore-"+job.ExecutionID)
		}
	}
	metadata.check(t, boxes["whole"])
	want := metadata.files["kept.txt"]
	got, e := manifest(boxes["one-file"])
	must(e)
	if len(got) != 1 || got["kept.txt"].Hash != want.Hash {
		t.Fatal("selected restore differs", len(got))
	}
	for _, job := range inventory {
		if job.ID == "agent-queued-backup" && (job.State != "queued" || job.Attempt != 0) {
			t.Fatal("backup offered to a computer that never asked", job.State, job.Attempt)
		}
	}
	// The private program copies are public builds and exceed the scan budget.
	must(os.RemoveAll(filepath.Join(plans.RuntimeDirectory, "tools")))
	var files, scanned int64
	for _, root := range []string{directory, plans.Directory, plans.RuntimeDirectory} {
		n, size := scanTreeForMarker(t, root, f.l.password, 1)
		files, scanned = files+n, scanned+size
	}
	t.Logf("two takeovers, whole and selected restore; no repository password in %d files (%d bytes)", files, scanned)
}
