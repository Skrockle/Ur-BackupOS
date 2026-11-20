//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"crypto/rand"
	"encoding/json"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/server"
	"ur-backupos/internal/state"
)

// newS3AdapterFixture constructs the private controller state the S3 backend
// adapter requires: a managed store with an s3 target, a vault with the
// per-source repository password and the opaque S3 credential references, and
// a private source directory. The S3 endpoint itself stays synthetic: this
// fixture proves the binding/manifest contract, not the network path.
func newS3AdapterFixture(t *testing.T, endpoint string) (native.Config, string) {
	t.Helper()
	l := newLab(t)
	ctx := context.Background()
	store, e := state.Initialize(ctx, filepath.Join(l.root, "controller"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	for _, e := range []error{
		store.CreateSource(ctx, state.Source{ID: "s3-source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "s3-repo", Kind: "s3"}),
		store.CreatePolicy(ctx, state.Policy{ID: "s3-daily", SourceID: "s3-source", TargetID: "s3-repo"}),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	key := filepath.Join(l.root, "vault-key")
	if e = secrets.InitializeIdentity(key); e != nil {
		t.Fatal(e)
	}
	if e = store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(key, "recipient.txt")); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "restic-password"}, 0, []byte("synthetic-repository-password")); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-access", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "s3-access-key"}, 0, []byte("synthetic-s3-access-key")); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-secret", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "s3-secret-key"}, 0, []byte("synthetic-s3-secret-key")); e != nil {
		t.Fatal(e)
	}
	caPath := filepath.Join(l.root, "lab-ca.pem")
	if e = os.WriteFile(caPath, []byte("synthetic-lab-certificate"), 0o600); e != nil {
		t.Fatal(e)
	}
	binding := native.Binding{
		PolicyID:           "s3-daily",
		SourceID:           "s3-source",
		RepositoryID:       "s3-repo",
		NativeRepositoryID: strings.Repeat("a", 64),
		NativeConfigSHA256: strings.Repeat("b", 64),
		SourcePath:         filepath.Join(l.root, "source"),
		RepositoryKind:     "s3",
		Endpoint:           endpoint,
		Bucket:             "s3-source-backups",
		Prefix:             "restic",
		CACertPath:         caPath,
		Password:           state.VaultReference{ID: "repository-password", Version: 1},
		S3AccessKey:        &state.VaultReference{ID: "s3-access", Version: 1},
		S3SecretKey:        &state.VaultReference{ID: "s3-secret", Version: 1},
	}
	cfg := native.Config{
		Store:            store,
		Binary:           l.bin,
		RuntimeDirectory: filepath.Join(l.root, "native-runtime"),
		VaultIdentity:    filepath.Join(key, "identity.txt"),
		Bindings:         []native.Binding{binding},
	}
	return cfg, caPath
}

// The S3 repository binding is part of the immutable runtime manifest: the
// adapter accepts it, reopening the same runtime directory with the identical
// manifest succeeds, and a manifest change (backend endpoint) without a new
// runtime binding fails with the exact immutable-binding error.
func TestS3BindingManifestwechselErfordertNeueRuntimeBindung(t *testing.T) {
	ctx := context.Background()
	cfg, _ := newS3AdapterFixture(t, "https://127.0.0.1:9110")
	adapter, e := native.Initialize(ctx, cfg)
	if e != nil {
		t.Fatal("adapter initialization", e)
	}
	if e = adapter.Close(); e != nil {
		t.Fatal("adapter close", e)
	}
	reopened, e := native.Open(ctx, cfg)
	if e != nil {
		t.Fatal("adapter reopen with identical manifest", e)
	}
	if e = reopened.Close(); e != nil {
		t.Fatal("adapter close", e)
	}
	changed := cfg
	changed.Bindings = append([]native.Binding(nil), cfg.Bindings...)
	changed.Bindings[0].Endpoint = "https://127.0.0.1:9111"
	if _, e = native.Open(ctx, changed); e == nil || e.Error() != "native runtime binding changed" {
		t.Fatalf("manifest change without a new runtime binding must fail with \"native runtime binding changed\", got %v", e)
	}
}

// s3AdapterlaufEnv ist die Opt-in-Umgebung des Adapterlaufs: der gepinnte
// TLS-Endpunkt, die RustFS-Zugangsdaten, die CA und der per-Source-Bucket.
type s3AdapterlaufEnv struct {
	endpoint, access, secret, caPath, bucket string
}

func newS3AdapterlaufEnv(t *testing.T) s3AdapterlaufEnv {
	t.Helper()
	env := s3AdapterlaufEnv{
		endpoint: os.Getenv("URBACKUPOS_S3_ADAPTER_ENDPOINT"),
		access:   os.Getenv("URBACKUPOS_S3_ADAPTER_ACCESS_KEY"),
		secret:   os.Getenv("URBACKUPOS_S3_ADAPTER_SECRET_KEY"),
		caPath:   os.Getenv("URBACKUPOS_S3_ADAPTER_CA"),
		bucket:   os.Getenv("URBACKUPOS_S3_ADAPTER_BUCKET"),
	}
	if env.endpoint == "" || env.access == "" || env.secret == "" || env.caPath == "" || env.bucket == "" {
		t.Skip("explicit S3 adapterlauf opt-in required")
	}
	return env
}

// s3EnsureBucket creates the per-source bucket idempotently (AWS SigV4,
// stdlib only): a 200 or an already-owned response accepts the bucket.
func s3EnsureBucket(t *testing.T, env s3AdapterlaufEnv) {
	t.Helper()
	caPool := x509.NewCertPool()
	pem, e := os.ReadFile(env.caPath)
	if e != nil {
		t.Fatal(e)
	}
	if !caPool.AppendCertsFromPEM(pem) {
		t.Fatal("adapterlauf CA rejected")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: caPool}}}
	s3EnsureBucketRequest(t, client, env, "PUT", "/"+env.bucket)
}

// s3EnsureBucketRequest signs and sends one SigV4 request against the
// adapterlauf endpoint; the payload is always empty.
func s3EnsureBucketRequest(t *testing.T, client *http.Client, env s3AdapterlaufEnv, method, path string) {
	t.Helper()
	host := strings.TrimPrefix(strings.TrimPrefix(env.endpoint, "https://"), "http://")
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	hash := sha256.Sum256(nil)
	payloadHash := hex.EncodeToString(hash[:])
	canonical := method + "\n" + path + "\n\n" + "host:" + host + "\nx-amz-content-sha256:" + payloadHash + "\nx-amz-date:" + amzDate + "\n\nhost;x-amz-content-sha256;x-amz-date\n" + payloadHash
	sum := sha256.Sum256([]byte(canonical))
	scope := date + "/us-east-1/s3/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	hmacFn := func(key, data []byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write(data)
		return mac.Sum(nil)
	}
	kDate := hmacFn([]byte("AWS4"+env.secret), []byte(date))
	kRegion := hmacFn(kDate, []byte("us-east-1"))
	kService := hmacFn(kRegion, []byte("s3"))
	kSigning := hmacFn(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacFn(kSigning, []byte(stringToSign)))
	request, e := http.NewRequest(method, env.endpoint+path, nil)
	if e != nil {
		t.Fatal(e)
	}
	request.Host = host
	request.Header.Set("X-Amz-Date", amzDate)
	request.Header.Set("X-Amz-Content-Sha256", payloadHash)
	request.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+env.access+"/"+scope+", SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature="+signature)
	response, e := client.Do(request)
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 && response.StatusCode != 409 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		t.Fatalf("bucket %s: %s %s", path, response.Status, body)
	}
}

// s3ResticRun runs the pinned engine directly against the S3 repository: the
// repository address, the password pipe and the credential environment mirror
// the adapter's own invocation. Provisioning (init) is explicit lab work.
func s3ResticRun(t *testing.T, env s3AdapterlaufEnv, l nativeLab, repoArg string, args ...string) []byte {
	t.Helper()
	r, w, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = w.Write(l.password); e != nil {
		t.Fatal(e)
	}
	w.Close()
	defer r.Close()
	options := []string{"--repo", repoArg, "--password-file", "/proc/self/fd/3", "--cacert", env.caPath, "--json", "--no-cache"}
	options = append(options, args...)
	cmd := exec.CommandContext(context.Background(), l.bin, options...)
	cmd.Dir = l.root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + l.root, "TMPDIR=" + filepath.Join(l.root, "tmp"), "GOMAXPROCS=2", "AWS_ACCESS_KEY_ID=" + env.access, "AWS_SECRET_ACCESS_KEY=" + env.secret}
	cmd.ExtraFiles = []*os.File{r}
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("s3 %s: %v (output withheld)", args[0], e)
	}
	if bytes.Contains(output, l.password) || bytes.Contains(output, []byte(env.access)) || bytes.Contains(output, []byte(env.secret)) {
		t.Fatal("credential in s3 output")
	}
	return output
}

// s3ResticRestore restores one snapshot from the S3 repository.
func s3ResticRestore(t *testing.T, env s3AdapterlaufEnv, l nativeLab, repoAddress, reference, target string) {
	t.Helper()
	if e := os.Mkdir(target, 0o700); e != nil {
		t.Fatal(e)
	}
	s3ResticRun(t, env, l, repoAddress, "restore", reference+":"+filepath.Join(l.root, "source"), "--target", target, "--verify", "--overwrite", "never")
}

// The adapterlauf against the RustFS instance with synthetic data: backup
// through the shared runner, byte-identical restore, abort mid-flight and
// restart — the journal reconciles the unknown outcome and the job completes
// without a false success.
func newS3JobFixture(t *testing.T, env s3AdapterlaufEnv) (adapterFixture, string) {
	t.Helper()
	l := newLab(t)
	s3EnsureBucket(t, env)
	seed := make([]byte, 8)
	if _, e := rand.Read(seed); e != nil {
		t.Fatal(e)
	}
	prefix := "adapterlauf-" + hex.EncodeToString(seed)
	repoAddress := "s3:" + strings.TrimPrefix(env.endpoint, "https://") + "/" + env.bucket + "/" + prefix
	ctx := context.Background()
	store, e := state.Initialize(ctx, filepath.Join(l.root, "controller"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	for _, e := range []error{
		store.CreateSource(ctx, state.Source{ID: "s3-source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "s3-repo", Kind: "s3"}),
		store.CreatePolicy(ctx, state.Policy{ID: "s3-daily", SourceID: "s3-source", TargetID: "s3-repo"}),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	key := filepath.Join(l.root, "vault-key")
	if e = secrets.InitializeIdentity(key); e != nil {
		t.Fatal(e)
	}
	if e = store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(key, "recipient.txt")); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "repository-password", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(l.password)); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-access", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "s3-access-key"}, 0, []byte(env.access)); e != nil {
		t.Fatal(e)
	}
	if e = store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-secret", SourceID: "s3-source", RepositoryID: "s3-repo", Purpose: "s3-secret-key"}, 0, []byte(env.secret)); e != nil {
		t.Fatal(e)
	}
	source := filepath.Join(l.root, "source")
	generateDataset(t, source)
	s3ResticRun(t, env, l, repoAddress, "init", "--repository-version", "2")
	var repoID struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(s3ResticRun(t, env, l, repoAddress, "cat", "config"), &repoID) != nil || len(repoID.ID) != 64 {
		t.Fatal("native repository UUID unavailable")
	}
	binding := native.Binding{
		PolicyID:           "s3-daily",
		SourceID:           "s3-source",
		RepositoryID:       "s3-repo",
		NativeRepositoryID: repoID.ID,
		NativeConfigSHA256: strings.Repeat("b", 64),
		SourcePath:         source,
		RepositoryKind:     "s3",
		Endpoint:           env.endpoint,
		Bucket:             env.bucket,
		Prefix:             prefix,
		CACertPath:         env.caPath,
		Password:           state.VaultReference{ID: "repository-password", Version: 1},
		S3AccessKey:        &state.VaultReference{ID: "s3-access", Version: 1},
		S3SecretKey:        &state.VaultReference{ID: "s3-secret", Version: 1},
	}
	cfg := native.Config{
		Store:            store,
		Binary:           l.bin,
		RuntimeDirectory: filepath.Join(l.root, "native-runtime"),
		VaultIdentity:    filepath.Join(key, "identity.txt"),
		Bindings:         []native.Binding{binding},
	}
	adapter, e := native.Initialize(ctx, cfg)
	if e != nil {
		t.Fatal("adapter initialization", e)
	}
	t.Cleanup(func() { adapter.Close() })
	return adapterFixture{lab: l, store: store, config: cfg, adapter: adapter}, repoAddress
}

func TestS3AdapterlaufBackupRestoreUndWiederanlauf(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	f, repoAddress := newS3JobFixture(t, env)
	ctx := context.Background()
	l, store, adapter, cfg := f.lab, f.store, f.adapter, f.config
	binding := cfg.Bindings[0]
	source := binding.SourcePath
	stop := runQualifiedNativeRunner(t, store, adapter)
	var e error

	// Backup through the shared runner: success only after the durably
	// confirmed native backend completion (SEC-012).
	if e = store.Enqueue(ctx, state.Job{ID: "s3-adapterlauf-first", PolicyID: binding.PolicyID}); e != nil {
		t.Fatal(e)
	}
	awaitNativeJob(t, store, "s3-adapterlauf-first", "succeeded")
	inventory, e := store.Inventory(ctx)
	if e != nil || len(inventory) != 1 || len(inventory[0].Reference) != 64 || inventory[0].Attempt != 1 {
		t.Fatal("no durable native reference", e)
	}
	reference := inventory[0].Reference

	// Restore through the same pinned engine and repository binding.
	target := filepath.Join(l.root, "adapterlauf-restore")
	s3ResticRestore(t, env, l, repoAddress, reference, target)
	want, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	got, e := manifest(target)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatal("s3 adapter backup restore differs")
	}

	// Abort mid-flight: the attempt is cancelled, never a false success, and
	// the journal reconciles the unknown outcome on the restarted owner.
	if e = store.Enqueue(ctx, state.Job{ID: "s3-adapterlauf-second", PolicyID: binding.PolicyID}); e != nil {
		t.Fatal(e)
	}
	awaitNativeJob(t, store, "s3-adapterlauf-second", "running")
	time.Sleep(300 * time.Millisecond)
	if e = adapter.Close(); e != nil && !errors.Is(e, native.ErrUncertain) {
		t.Log("adapter close during the abort:", e)
	}
	stop()
	adapter2, e := native.Open(ctx, cfg)
	if e != nil {
		t.Fatal("adapter reopen after the abort", e)
	}
	t.Cleanup(func() { adapter2.Close() })
	stop2 := runQualifiedNativeRunner(t, store, adapter2)
	awaitNativeJob(t, store, "s3-adapterlauf-second", "succeeded")
	stop2()
	left, e := store.Inventory(ctx)
	if e != nil || len(left) != 2 {
		t.Fatal("completed jobs missing after the restart", e)
	}
}

// The productive registration: the S3 job section registers at the common
// router — one runner, disjoint policies, each owner inventories its own
// native resources. A backup on the S3 policy completes through the server
// and commits its durable reference (SEC-012).
func TestNativeServerOwnsS3SourceJobsViaRouter(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	f := newSourceAdapterFixture(t, false)
	ctx := context.Background()
	s3EnsureBucket(t, env)
	seed := make([]byte, 8)
	if _, e := rand.Read(seed); e != nil {
		t.Fatal(e)
	}
	prefix := "router-" + hex.EncodeToString(seed)
	repoAddress := "s3:" + strings.TrimPrefix(env.endpoint, "https://") + "/" + env.bucket + "/" + prefix
	s3ResticRun(t, env, f.lab, repoAddress, "init", "--repository-version", "2")
	var repoID struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(s3ResticRun(t, env, f.lab, repoAddress, "cat", "config"), &repoID) != nil || len(repoID.ID) != 64 {
		t.Fatal("native repository UUID unavailable")
	}
	source := filepath.Join(f.lab.root, "s3-source")
	if e := os.Mkdir(source, 0o700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(source, "file.txt"), bytes.Repeat([]byte("s3-router-fixture\n"), 4096), 0o600); e != nil {
		t.Fatal(e)
	}
	for _, e := range []error{
		f.store.CreateTarget(ctx, state.Target{ID: "s3-repo", Kind: "s3"}),
		f.store.CreatePolicy(ctx, state.Policy{ID: "s3-daily", SourceID: "lab-source", TargetID: "s3-repo"}),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-repository-password", SourceID: "lab-source", RepositoryID: "s3-repo", Purpose: "restic-password"}, 0, bytes.TrimSpace(f.lab.password)),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-access", SourceID: "lab-source", RepositoryID: "s3-repo", Purpose: "s3-access-key"}, 0, []byte(env.access)),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-secret", SourceID: "lab-source", RepositoryID: "s3-repo", Purpose: "s3-secret-key"}, 0, []byte(env.secret)),
		f.store.Enqueue(ctx, state.Job{ID: "s3-router-first", PolicyID: "s3-daily"}),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	s3Binding := native.Binding{
		PolicyID:           "s3-daily",
		SourceID:           "lab-source",
		RepositoryID:       "s3-repo",
		NativeRepositoryID: repoID.ID,
		NativeConfigSHA256: strings.Repeat("b", 64),
		SourcePath:         source,
		RepositoryKind:     "s3",
		Endpoint:           env.endpoint,
		Bucket:             env.bucket,
		Prefix:             prefix,
		CACertPath:         env.caPath,
		Password:           state.VaultReference{ID: "s3-repository-password", Version: 1},
		S3AccessKey:        &state.VaultReference{ID: "s3-access", Version: 1},
		S3SecretKey:        &state.VaultReference{ID: "s3-secret", Version: 1},
	}
	// Provision the S3 runtime explicitly: the server opens it, never
	// initializes or migrates it.
	s3Runtime := filepath.Join(f.lab.root, "s3-native-runtime")
	s3Adapter, e := native.Initialize(ctx, native.Config{Store: f.store, Binary: f.config.Binary, RuntimeDirectory: s3Runtime, VaultIdentity: f.config.VaultIdentity, Bindings: []native.Binding{s3Binding}})
	if e != nil {
		t.Fatal("s3 runtime provisioning", e)
	}
	if e = s3Adapter.Close(); e != nil {
		t.Fatal(e)
	}
	if e = f.adapter.Close(); e != nil {
		t.Fatal(e)
	}
	if e = f.store.Close(); e != nil {
		t.Fatal(e)
	}
	cfg, roots, admin := managedJobServerConfig(t, f)
	localJobs := *cfg.LocalJobs
	localJobs.S3 = &server.LocalS3Jobs{RuntimeDirectory: s3Runtime, Bindings: []native.Binding{s3Binding}}
	cfg.LocalJobs = &localJobs

	// Negative first: server trust inside the S3 runtime is rejected before
	// any runner can start.
	unsafe := filepath.Join(s3Runtime, "synthetic-unsafe-server-key.pem")
	keyBytes, err := os.ReadFile(cfg.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(unsafe, keyBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := cfg
	bad.KeyFile = unsafe
	if candidate, err := server.New(bad); err == nil {
		candidate.Close()
		t.Fatal("s3 runtime exposed server trust")
	}
	if err = os.Remove(unsafe); err != nil {
		t.Fatal(err)
	}
	frontend, err := server.New(cfg)
	if err != nil {
		t.Fatal("s3 router registration", err)
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		frontend.Close()
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- frontend.Serve(runCtx, listener) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error("managed job server shutdown", err)
			}
		case <-time.After(12 * time.Second):
			t.Error("managed job server did not stop")
			frontend.Close()
		}
	}
	t.Cleanup(stop)
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{admin.certificate}, MinVersion: tls.VersionTLS13}, MaxConnsPerHost: 1}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	origin := "https://" + listener.Addr().String()
	until := time.Now().Add(90 * time.Second)
	completed := false
	for time.Now().Before(until) {
		response, err := client.Get(origin + "/api/v1/jobs/s3-router-first")
		if err != nil {
			t.Fatal("s3 router job mTLS request failed", err)
		}
		raw, err := io.ReadAll(io.LimitReader(response.Body, 8192))
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		var job state.Job
		if response.StatusCode != 200 || json.Unmarshal(raw, &job) != nil {
			t.Fatal("s3 router job status unavailable")
		}
		if job.State == "succeeded" {
			completed = true
			break
		}
		if job.State == "failed" {
			t.Fatal("s3 router job failed")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !completed {
		t.Fatal("s3 router job did not complete")
	}
	stop()
	controller, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		t.Fatal("server did not release shared store after owner join", err)
	}
	defer controller.Close()
	inventory, err := controller.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].State != "succeeded" || len(inventory[0].Reference) != 64 {
		t.Fatal("s3 router lost native commit", err)
	}
}
