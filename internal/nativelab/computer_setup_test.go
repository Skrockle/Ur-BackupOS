//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/load"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

// TestComputerSetupVomFormularBisZumRestore walks the way of an administrator:
// prepare on the computer, the form of the console, the root helper, the two
// downloads, install, a backup by the real agent into RustFS and its restore.
// The rescue bundle then opens the repository without the server.
func TestComputerSetupVomFormularBisZumRestore(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	l := newLab(t)
	launcher := os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN")
	if launcher == "" {
		t.Skip("explicit qualified source launcher build required")
	}
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	at := func(name string) string { return filepath.Join(l.root, name) }
	seed := make([]byte, 4)
	rand.Read(seed)
	name := "pc-" + hex.EncodeToString(seed)
	for _, command := range []string{"urbackupos-pool-source", "urbackupos-agent"} {
		if out, e := exec.Command("go", "build", "-o", at(command), "ur-backupos/cmd/"+command).CombinedOutput(); e != nil {
			t.Fatalf("build %s: %v %s", command, e, out)
		}
	}
	must(os.Mkdir(at("programs"), 0o700))
	for program, from := range map[string]string{"restic": l.bin, "urbackupos-source-exec": launcher} {
		data, e := os.ReadFile(from)
		must(e)
		must(os.WriteFile(filepath.Join(at("programs"), program), data, 0o700))
	}
	must(os.MkdirAll(at("source/letters"), 0o755))
	must(os.WriteFile(at("source/letters/one.txt"), []byte("synthetic letter"), 0o640))
	must(os.WriteFile(at("source/picture.bin"), bytes.Repeat([]byte{7, 9}, 900_000), 0o600))
	want, e := manifest(at("source"))
	must(e)

	// The appliance after its first start.
	store, e := state.Initialize(ctx, at("state"))
	must(e)
	must(store.EnsureVault(ctx, state.LocalVaultCaller(), at("vault")))
	must(store.Close())
	for _, identity := range []string{"recovery", "appliance"} {
		must(secrets.InitializeIdentity(at(identity)))
	}
	must(pki.InitializeRoot(at("root-ca"), at("recovery/recipient.txt")))
	must(pki.CreateIntermediateRequest(at("intermediate-request"), at("appliance/recipient.txt")))
	must(pki.IssueIntermediate(at("root-ca"), at("recovery/identity.txt"), at("intermediate-request/request.pem"), at("intermediate")))
	rootPEM, e := os.ReadFile(at("root-ca/ca.pem"))
	must(e)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(rootPEM)
	issuer, e := pki.LoadIntermediate(at("intermediate-request"), at("appliance/identity.txt"), at("intermediate/intermediate.pem"), roots, time.Now())
	must(e)
	adminKey, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(e)
	adminChain, e := issuer.IssueClient(adminKey.Public(), pki.MaxLeafLifetime, time.Now())
	must(e)
	adminCert, e := access.VerifyClientPEM(adminChain, roots, time.Now())
	must(e)
	must(pki.InitializeServerCA(at("server-ca"), time.Now()))
	certPEM, keyPEM, e := pki.IssueServer(at("server-ca"), netip.MustParseAddr("127.0.0.1"), nil, time.Now())
	must(e)
	must(os.WriteFile(at("server.pem"), certPEM, 0o600))
	must(os.WriteFile(at("server-key.pem"), keyPEM, 0o600))
	must(os.WriteFile(at("maintenance.key"), []byte(env.access+"\n"+env.secret+"\n"), 0o600))
	must(os.Mkdir(at("spool"), 0o700))
	port := func() string {
		listener, e := net.Listen("tcp", "127.0.0.1:0")
		must(e)
		defer listener.Close()
		return listener.Addr().String()
	}
	api, web := port(), port()
	plans := server.AgentPlans{Directory: at("plans"), RuntimeDirectory: at("plan-runtime"), ProgramDirectory: at("programs"), VaultIdentity: at("vault/identity.txt"),
		Setup: &server.PoolSetup{SpoolDirectory: at("spool"), Endpoint: env.endpoint, CACertPath: env.caPath, RecoveryRecipient: at("recovery/recipient.txt")}}
	must(server.InitializeAgentPlans(plans))
	cfg := server.Config{Listen: api, WebListen: web, BrowserOrigin: "https://" + web, CertificateFile: at("server.pem"), KeyFile: at("server-key.pem"), ClientCAFile: at("root-ca/ca.pem"), ServerCAFile: at("server-ca/ca.pem"), StateDir: at("state"), ManagedIdentities: true,
		Clients:           []server.Client{{ID: "admin", Role: "administrator", Fingerprint: adminCert.Fingerprint()}},
		TestPasswordLogin: &server.TestPasswordLogin{Username: "admin", Password: "synthetic-login", ClientFingerprint: adminCert.Fingerprint()},
		ClientIssuer:      &server.ClientIssuer{RequestDir: at("intermediate-request"), IdentityFile: at("appliance/identity.txt"), CertificateFile: at("intermediate/intermediate.pem")},
		AgentPlans:        &plans}

	// systemd: the server comes back after a takeover, the root helper runs
	// for every request in its spool.
	serving, stop := context.WithCancel(ctx)
	restarts, ended := 0, make(chan error, 1)
	serve := func(serving context.Context) {
		for {
			listener, e := net.Listen("tcp", api)
			if e == nil {
				var s *server.Server
				if s, e = server.New(cfg); e == nil {
					e = s.Serve(serving, listener)
				}
				listener.Close()
			}
			if !errors.Is(e, server.ErrRestart) {
				ended <- e
				return
			}
			restarts++
		}
	}
	go serve(serving)
	go func() {
		for serving.Err() == nil {
			if _, e := os.Lstat(at("spool/request.json")); e == nil {
				_ = exec.CommandContext(serving, at("urbackupos-pool-source"), "handle", at("spool"), env.endpoint, env.caPath, at("maintenance.key")).Run()
			}
			time.Sleep(300 * time.Millisecond)
		}
	}()
	defer stop()

	// The browser of the administrator.
	serverRoots := x509.NewCertPool()
	caPEM, e := os.ReadFile(at("server-ca/ca.pem"))
	must(e)
	serverRoots.AppendCertsFromPEM(caPEM)
	browser := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: serverRoots}, DisableKeepAlives: true}, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) (int, string) {
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		r, e := http.NewRequest(method, "https://"+web+path, body)
		must(e)
		if form != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", "https://"+web)
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		response, e := browser.Do(r)
		if e != nil {
			return 0, ""
		}
		defer response.Body.Close()
		if path == "/admin/login" {
			cookies = response.Cookies()
		}
		if to := response.Header.Get("Location"); to != "" {
			return response.StatusCode, to
		}
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		return response.StatusCode, string(data)
	}
	login := func() {
		t.Helper()
		for until := time.Now().Add(time.Minute); ; time.Sleep(200 * time.Millisecond) {
			if code, _ := request("POST", "/admin/login", url.Values{"username": {"admin"}, "password": {"synthetic-login"}}); code == 303 {
				return
			}
			if time.Now().After(until) {
				t.Fatal("console not reachable")
			}
		}
	}
	post := func(path string, form url.Values) (int, string) {
		for _, c := range cookies {
			if strings.HasSuffix(c.Name, "-csrf") {
				form.Set("csrf", c.Value)
			}
		}
		return request("POST", path, form)
	}
	await := func(path, text string) string {
		t.Helper()
		var body string
		for until := time.Now().Add(3 * time.Minute); time.Now().Before(until); time.Sleep(300 * time.Millisecond) {
			var code int
			if code, body = request("GET", path, nil); code == 0 || code == 303 || code == 401 || code == 403 {
				login() // the server restarted
			} else if strings.Contains(body, text) {
				return body
			} else if strings.Contains(body, "Einrichtung unterbrochen") {
				status, _ := os.ReadFile(at("spool/status.json"))
				t.Fatalf("setup interrupted: %s", status)
			}
		}
		t.Fatalf("%s never showed %q", path, text)
		return ""
	}

	began := time.Now()
	step := func(name string) { t.Logf("%s after %s", name, time.Since(began).Round(time.Second)) }
	agent := func(args ...string) (string, error) {
		out, e := exec.CommandContext(ctx, at("urbackupos-agent"), args...).CombinedOutput()
		return string(out), e
	}
	out, e := agent("prepare", "--dir", at("computer"))
	must(e)
	block, fingerprint, _ := strings.Cut(out, "Fingerprint: ")
	login()
	if code, body := post("/admin/agents/setup", url.Values{"name": {name}, "request": {block}, "path": {at("source")}, "retention": {"1"}, "quota": {"2"}, "unit": {"GB"}, "time": {"02:00"}, "zone": {"Europe/Berlin"}}); code != 303 {
		t.Fatal("form refused", code, strings.Contains(body, "field-error"))
	}
	if body := await("/admin/agents/setup", "Rettungsbündel fehlt"); !strings.Contains(body, strings.TrimSpace(fingerprint)) {
		t.Fatal("fingerprint not shown")
	}
	step("storage, repository and plan created")
	if code, _ := post("/admin/agents/setup/file", url.Values{"id": {name}}); code != 409 {
		t.Fatal("setup file before the rescue bundle", code)
	}
	var sealed string
	for range 2 { // the takeover may end the first session
		var code int
		if code, sealed = post("/admin/agents/setup/rescue", url.Values{"id": {name}}); code == 200 {
			break
		}
		login()
	}
	await("/admin/plans", "Agent nicht angebunden")
	step("plan taken over")
	code, setup := post("/admin/agents/setup/file", url.Values{"id": {name}})
	if code != 200 {
		t.Fatal("setup file refused", code)
	}
	must(os.WriteFile(at("setup.json"), []byte(setup), 0o600))
	if out, e = agent("install", "--dir", at("computer"), "--programs", at("programs"), at("setup.json")); e != nil {
		t.Fatal("install: ", out)
	}
	running := exec.CommandContext(ctx, at("urbackupos-agent"), "--config", at("computer/agent.json"))
	var agentOutput bytes.Buffer
	running.Stdout, running.Stderr = &agentOutput, &agentOutput
	must(running.Start())
	defer func() { _ = running.Process.Signal(os.Interrupt); _ = running.Wait() }()
	// The plan's own first run starts at once; this one waits behind it.
	code, location := post("/admin/plans/run", url.Values{"id": {name}})
	if code != 303 {
		t.Fatal("backup not queued", code)
	}
	// Committed by the server only after its own check of the repository.
	adminKeyDER, e := x509.MarshalPKCS8PrivateKey(adminKey)
	must(e)
	pair, e := tls.X509KeyPair(adminChain, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: adminKeyDER}))
	must(e)
	apiClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: serverRoots, Certificates: []tls.Certificate{pair}}, DisableKeepAlives: true}, Timeout: 20 * time.Second}
	outcome := func(id string) state.Job {
		t.Helper()
		var job state.Job
		seen := ""
		for until := time.Now().Add(4 * time.Minute); time.Now().Before(until); time.Sleep(500 * time.Millisecond) {
			response, e := apiClient.Get("https://" + api + "/api/v1/jobs/" + id)
			if e != nil {
				continue
			}
			e = json.NewDecoder(response.Body).Decode(&job)
			response.Body.Close()
			if e != nil || response.StatusCode != 200 {
				t.Fatal("job unavailable", response.StatusCode, e)
			}
			if job.State != seen {
				seen = job.State
				t.Logf("%s %s %s %s", job.Kind, job.State, job.FailureStage, job.FailureClass)
			}
			if job.State == "failed" || job.State == "succeeded" {
				break
			}
		}
		return job
	}
	finished := func(id string) {
		t.Helper()
		if job := outcome(id); job.State != "succeeded" {
			t.Fatal(job.Kind, " ", job.State, " ", job.FailureStage, " ", job.FailureClass, "\n", agentOutput.String())
		}
	}
	remoteLocks := func() string {
		t.Helper()
		identity, e := secrets.ReadIdentity(at("recovery/identity.txt"))
		must(e)
		plain, e := secrets.Unseal([]byte(sealed), identity)
		must(e)
		var rescue struct{ Endpoint, Bucket, Prefix, Password string }
		must(json.Unmarshal(plain, &rescue))
		list := exec.CommandContext(ctx, l.bin, "--no-cache", "--no-lock", "--cacert", env.caPath, "-r", "s3:"+rescue.Endpoint+"/"+rescue.Bucket+"/"+rescue.Prefix, "list", "locks")
		list.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + at("tmp"), "TMPDIR=" + at("tmp"), "RESTIC_PASSWORD=" + rescue.Password, "AWS_ACCESS_KEY_ID=" + env.access, "AWS_SECRET_ACCESS_KEY=" + env.secret}
		out, e := list.Output()
		must(e)
		return strings.TrimSpace(string(out))
	}
	point := strings.TrimPrefix(location, "/admin/jobs/detail?id=")
	finished(point)
	step("backup committed")
	restore := func(id string) {
		t.Helper()
		pattern := filepath.Join(plans.Directory, name, "restore-target", "restore-*")
		before, e := filepath.Glob(pattern)
		must(e)
		body, e := json.Marshal(map[string]any{"id": id, "point_job_id": point, "destination_id": "restore-" + name, "paths": []string{"."}})
		must(e)
		response, e := apiClient.Post("https://"+api+"/api/v1/restores", "application/json", bytes.NewReader(body))
		must(e)
		response.Body.Close()
		if response.StatusCode != http.StatusAccepted {
			t.Fatal("restore refused", response.StatusCode)
		}
		finished(id)
		boxes, e := filepath.Glob(pattern)
		must(e)
		boxes = slices.DeleteFunc(boxes, func(box string) bool { return slices.Contains(before, box) })
		if len(boxes) != 1 {
			t.Fatal("restore boxes", len(boxes))
		}
		got, e := manifest(boxes[0])
		must(e)
		if !reflect.DeepEqual(got, want) {
			t.Fatal("restored files differ", len(got), len(want))
		}
	}
	restore("back")
	step("restore finished")

	// The computer reaches its storage limit: one attempt, a named cause, no
	// lock left, and the backup after raising the limit succeeds.
	storage, e := rustfsiam.NewAdmin(env.endpoint, env.caPath, []byte(env.access), []byte(env.secret), nil)
	must(e)
	bucket := rustfsiam.SourceBucket(name)
	must(storage.SetBucketQuota(ctx, bucket, 4<<20))
	large := make([]byte, 40<<20)
	rand.Read(large)
	must(os.WriteFile(at("source/large.bin"), large, 0o600))
	run := func() string {
		t.Helper()
		code, location := post("/admin/plans/run", url.Values{"id": {name}})
		if code != 303 {
			t.Fatal("backup not queued", code)
		}
		return strings.TrimPrefix(location, "/admin/jobs/detail?id=")
	}
	started := time.Now()
	if job := outcome(run()); job.State != "failed" || job.FailureClass != "quota" || time.Since(started) > 90*time.Second {
		t.Fatalf("full limit after %s: %+v\n%s", time.Since(started), job, agentOutput.String())
	}
	step("full limit reported")
	await("/admin/agents/setup", "Speicherlimit erreicht")
	await("/admin/agents/setup", "/admin/targets/detail?id=pool-"+name)
	if locks := remoteLocks(); locks != "" {
		t.Fatal("lock left behind: ", locks)
	}
	restore("full")
	step("restore with a full limit finished")
	must(storage.SetBucketQuota(ctx, bucket, 1<<30))
	finished(run())
	step("backup after raising the limit committed")
	if body := await("/admin/agents/setup", name); strings.Contains(body, "Speicherlimit erreicht") {
		t.Fatal("raised limit still shown")
	}
	stop()
	if e := <-ended; e != nil {
		t.Fatal(e)
	}

	// A new system disk: state, plan and registration are back, the restore
	// directories are not, and a restore was running when they were saved.
	if store, e = state.Open(ctx, at("state")); e != nil {
		t.Fatal(e)
	}
	planDir := filepath.Join(plans.Directory, name)
	destinations, e := restorebinding.Open(filepath.Join(planDir, "restore-registry"), []string{store.Directory(), plans.VaultIdentity, plans.RuntimeDirectory, cfg.KeyFile, filepath.Join(planDir, "registry"), filepath.Join(planDir, "restore-runtime"), filepath.Join(planDir, "restore-scratch")})
	must(e)
	destination, e := destinations.Lookup("restore-"+name, name)
	must(e)
	must(store.CreateRestoreSelection(ctx, state.LocalVaultCaller(), "open", point, []string{"."}, destination))
	open, e := store.ClaimNextObservedScoped(ctx, time.Now().UTC(), 1, time.Minute, load.Sample{}, state.ClaimScope{PolicyIDs: []string{name}, Kinds: []string{"restore"}})
	must(e)
	must(store.Resolve(ctx, open, time.Now().UTC(), state.Outcome{JobID: open.ID, ExecutionID: open.ExecutionID, Status: state.Unknown}))
	must(store.Close())
	for _, lost := range []string{"restore-registry", "restore-target", "restore-runtime", "restore-scratch"} {
		must(os.RemoveAll(filepath.Join(planDir, lost)))
	}
	must(os.RemoveAll(filepath.Join(plans.RuntimeDirectory, "completion")))
	rebuilt, e := server.RebuildPlanRestore(ctx, cfg, name)
	must(e)
	if len(rebuilt.Open) != 1 || rebuilt.Open[0].JobID != "open" {
		t.Fatal("open restore not named", rebuilt)
	}
	if _, e := server.RebuildPlanRestore(ctx, cfg, name); e == nil {
		t.Fatal("finished rebuild repeated")
	}
	if left, e := server.AbandonRestore(ctx, cfg, "open", open.ExecutionID, "new system disk"); e != nil || left.Server != "ready-to-start" {
		t.Fatal(left, e)
	}
	serving, stop = context.WithCancel(ctx)
	defer stop()
	go serve(serving)
	login()
	restore("again")
	step("restore on the new system disk finished")
	stop()
	if e := <-ended; e != nil {
		t.Fatal(e)
	}

	// Without the server: the recovery key and the storage are enough.
	identity, e := secrets.ReadIdentity(at("recovery/identity.txt"))
	must(e)
	plain, e := secrets.Unseal([]byte(sealed), identity)
	must(e)
	var rescue struct{ Endpoint, Bucket, Prefix, Password string }
	must(json.Unmarshal(plain, &rescue))
	if rescue.Bucket != rustfsiam.SourceBucket(name) || strings.Contains(setup+agentOutput.String(), rescue.Password) {
		t.Fatal("rescue bundle does not match or password left the vault")
	}
	native := exec.CommandContext(ctx, l.bin, "--no-cache", "--no-lock", "--cacert", env.caPath, "-r", "s3:"+rescue.Endpoint+"/"+rescue.Bucket+"/"+rescue.Prefix, "check", "--read-data")
	native.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + at("tmp"), "TMPDIR=" + at("tmp"), "RESTIC_PASSWORD=" + rescue.Password, "AWS_ACCESS_KEY_ID=" + env.access, "AWS_SECRET_ACCESS_KEY=" + env.secret}
	if e := native.Run(); e != nil {
		t.Fatal("rescue bundle does not open the repository", e)
	}
	must(os.RemoveAll(filepath.Join(plans.RuntimeDirectory, "tools")))
	must(os.RemoveAll(at("computer/tools"))) // copies of the public release programs
	for _, root := range []string{at("state"), plans.Directory, plans.RuntimeDirectory, at("computer"), at("spool")} {
		scanTreeForMarker(t, root, []byte(rescue.Password), 1)
	}
	t.Logf("form to restore: %d takeover, %d files, repository opened with the rescue bundle", restarts, len(want))
}
