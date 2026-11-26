package restic

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/load"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// backendFixture constructs the private controller state a binding validation
// requires: a managed store, a vault identity, a private source/repository
// directory pair and the matching policy and vault secrets.
type backendFixture struct {
	root       string
	store      *state.Store
	vaultKey   string
	sourcePath string
	repoPath   string
	repoConfig []byte
	nativeID   string
}

func newBackendFixture(t *testing.T) backendFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("controller state storage is not qualified on Windows (fail-closed)")
	}
	ctx := context.Background()
	root := testsupport.TempDir(t)
	if e := os.Mkdir(filepath.Join(root, "source"), 0o700); e != nil {
		t.Fatal(e)
	}
	repo := filepath.Join(root, "repository")
	if e := os.Mkdir(repo, 0o700); e != nil {
		t.Fatal(e)
	}
	seed := make([]byte, 32)
	if _, e := rand.Read(seed); e != nil {
		t.Fatal(e)
	}
	nativeID := hex.EncodeToString(seed)
	repoConfig := bytes.Repeat([]byte("synthetic-repository-config\n"), 2)
	if e := os.WriteFile(filepath.Join(repo, "config"), repoConfig, 0o600); e != nil {
		t.Fatal(e)
	}
	controller := filepath.Join(root, "controller")
	store, e := state.Initialize(ctx, controller)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { store.Close() })
	for _, e := range []error{
		store.CreateSource(ctx, state.Source{ID: "lab-source", Kind: "linux"}),
		store.CreateTarget(ctx, state.Target{ID: "lab-repo", Kind: "local"}),
		store.CreatePolicy(ctx, state.Policy{ID: "lab-daily", SourceID: "lab-source", TargetID: "lab-repo"}),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	vaultKey := filepath.Join(root, "vault-key")
	if e := secrets.InitializeIdentity(vaultKey); e != nil {
		t.Fatal(e)
	}
	if e := store.InitializeVault(ctx, state.LocalVaultCaller(), filepath.Join(vaultKey, "recipient.txt")); e != nil {
		t.Fatal(e)
	}
	password := state.VaultSecret{ID: "repository-password", SourceID: "lab-source", RepositoryID: "lab-repo", Purpose: "restic-password"}
	if e := store.PutVaultSecret(ctx, state.LocalVaultCaller(), password, 0, []byte("synthetic-repository-password")); e != nil {
		t.Fatal(e)
	}
	return backendFixture{root: root, store: store, vaultKey: vaultKey, sourcePath: filepath.Join(root, "source"), repoPath: repo, repoConfig: repoConfig, nativeID: nativeID}
}

func (f backendFixture) config() Config {
	return Config{
		Store:            f.store,
		RuntimeDirectory: filepath.Join(f.root, "runtime"),
		VaultIdentity:    filepath.Join(f.vaultKey, "identity.txt"),
	}
}

func (f backendFixture) localBinding() Binding {
	digest := sha256.Sum256(f.repoConfig)
	return Binding{
		PolicyID:           "lab-daily",
		SourceID:           "lab-source",
		RepositoryID:       "lab-repo",
		NativeRepositoryID: f.nativeID,
		NativeConfigSHA256: hex.EncodeToString(digest[:]),
		SourcePath:         f.sourcePath,
		RepositoryPath:     f.repoPath,
		Password:           state.VaultReference{ID: "repository-password", Version: 1},
	}
}

// An unknown repository backend must be rejected fail-closed: a binding whose
// RepositoryKind is neither the local path model, the pinned REST backend nor
// the S3 backend never silently degrades to the local repository path.
func TestUnknownRepositoryBackendRejected(t *testing.T) {
	f := newBackendFixture(t)
	binding := f.localBinding()
	binding.RepositoryKind = "nfs"
	cfg := f.config()
	cfg.Bindings = []Binding{binding}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrUnavailable {
		t.Fatalf("unknown repository backend must fail with ErrUnavailable, got %v", err)
	}
}

// s3Binding returns the S3 repository binding for the fixture: the pinned TLS
// endpoint, the per-source append-only bucket, the repository prefix, the CA
// and the opaque vault credential references.
func (f backendFixture) s3Binding() Binding {
	digest := sha256.Sum256(f.repoConfig)
	return Binding{
		PolicyID:           "s3-daily",
		SourceID:           "lab-source",
		RepositoryID:       "s3-repo",
		NativeRepositoryID: f.nativeID,
		NativeConfigSHA256: hex.EncodeToString(digest[:]),
		SourcePath:         f.sourcePath,
		RepositoryKind:     "s3",
		Endpoint:           "https://127.0.0.1:9110",
		Bucket:             "lab-source-backups",
		Prefix:             "restic",
		CACertPath:         filepath.Join(f.root, "lab-ca.pem"),
		Password:           state.VaultReference{ID: "s3-repository-password", Version: 1},
		S3AccessKey:        &state.VaultReference{ID: "s3-access", Version: 1},
		S3SecretKey:        &state.VaultReference{ID: "s3-secret", Version: 1},
	}
}

// s3VaultSecrets adds the separate S3 backend set: an s3 target, its policy
// and the per-source repository password plus the two opaque S3 credential
// secrets. The vault schema binds s3 purposes to an s3 target kind.
func (f backendFixture) s3VaultSecrets() {
	ctx := context.Background()
	for _, e := range []error{
		f.store.CreateTarget(ctx, state.Target{ID: "s3-repo", Kind: "s3"}),
		f.store.CreatePolicy(ctx, state.Policy{ID: "s3-daily", SourceID: "lab-source", TargetID: "s3-repo"}),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-repository-password", SourceID: "lab-source", RepositoryID: "s3-repo", Purpose: "restic-password"}, 0, []byte("synthetic-s3-repository-password")),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-access", SourceID: "lab-source", RepositoryID: "s3-repo", Purpose: "s3-access-key"}, 0, []byte("synthetic-s3-access-key")),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-secret", SourceID: "lab-source", RepositoryID: "s3-repo", Purpose: "s3-secret-key"}, 0, []byte("synthetic-s3-secret-key")),
	} {
		if e != nil {
			panic(e)
		}
	}
}

// The S3 credentials run as opaque vault bindings: a binding without both
// credential references is rejected (fail-closed), and references absent from
// the vault are rejected. Only matching vault secrets accept the binding.
func TestS3BindingRequiresCredentialVaultBindings(t *testing.T) {
	f := newBackendFixture(t)
	f.s3VaultSecrets()
	cfg := f.config()

	withoutRefs := f.s3Binding()
	withoutRefs.S3AccessKey = nil
	withoutRefs.S3SecretKey = nil
	cfg.Bindings = []Binding{withoutRefs}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrIdentity {
		t.Fatalf("S3 binding without credential references must fail with ErrIdentity, got %v", err)
	}

	accessOnly := f.s3Binding()
	accessOnly.S3SecretKey = nil
	cfg.Bindings = []Binding{accessOnly}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrIdentity {
		t.Fatalf("S3 binding without the secret-key reference must fail with ErrIdentity, got %v", err)
	}

	foreign := f.s3Binding()
	foreign.S3AccessKey = &state.VaultReference{ID: "absent-access", Version: 1}
	cfg.Bindings = []Binding{foreign}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrIdentity {
		t.Fatalf("S3 binding with an access key absent from the vault must fail with ErrIdentity, got %v", err)
	}

	wrongPurpose := f.s3Binding()
	wrongPurpose.S3SecretKey = &state.VaultReference{ID: "repository-password", Version: 1}
	cfg.Bindings = []Binding{wrongPurpose}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrIdentity {
		t.Fatalf("S3 secret-key reference pointing at a restic-password secret must fail with ErrIdentity, got %v", err)
	}

	cfg.Bindings = []Binding{f.s3Binding()}
	if _, err := validateConfig(context.Background(), cfg, true); err != nil {
		t.Fatalf("S3 binding with matching vault credentials must be accepted, got %v", err)
	}
}

// secondS3Set adds a second coherent S3 backend set (its own source, s3
// target, policy and credential secrets) for the per-source bucket scoping.
func (f backendFixture) secondS3Set() {
	ctx := context.Background()
	second := filepath.Join(f.root, "source-two")
	if err := os.Mkdir(second, 0o700); err != nil {
		panic(err)
	}
	for _, e := range []error{
		f.store.CreateSource(ctx, state.Source{ID: "lab-source-two", Kind: "linux"}),
		f.store.CreateTarget(ctx, state.Target{ID: "s3-repo-two", Kind: "s3"}),
		f.store.CreatePolicy(ctx, state.Policy{ID: "s3-weekly", SourceID: "lab-source-two", TargetID: "s3-repo-two"}),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-repository-password-two", SourceID: "lab-source-two", RepositoryID: "s3-repo-two", Purpose: "restic-password"}, 0, []byte("synthetic-s3-repository-password-two")),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-access-two", SourceID: "lab-source-two", RepositoryID: "s3-repo-two", Purpose: "s3-access-key"}, 0, []byte("synthetic-s3-access-two")),
		f.store.PutVaultSecret(ctx, state.LocalVaultCaller(), state.VaultSecret{ID: "s3-secret-two", SourceID: "lab-source-two", RepositoryID: "s3-repo-two", Purpose: "s3-secret-key"}, 0, []byte("synthetic-s3-secret-two")),
	} {
		if e != nil {
			panic(e)
		}
	}
}

func (f backendFixture) secondS3Binding() Binding {
	binding := f.s3Binding()
	binding.PolicyID = "s3-weekly"
	binding.SourceID = "lab-source-two"
	binding.RepositoryID = "s3-repo-two"
	binding.SourcePath = filepath.Join(f.root, "source-two")
	binding.NativeRepositoryID = strings.Repeat("c", 64)
	binding.NativeConfigSHA256 = strings.Repeat("d", 64)
	binding.Password = state.VaultReference{ID: "s3-repository-password-two", Version: 1}
	binding.S3AccessKey = &state.VaultReference{ID: "s3-access-two", Version: 1}
	binding.S3SecretKey = &state.VaultReference{ID: "s3-secret-two", Version: 1}
	return binding
}

// The per-source scoping binds one append-only bucket to one source: two S3
// bindings sharing a bucket would merge two sources into one append-only
// scope and are rejected.
func TestS3BindingRejectsSharedBucketAcrossSources(t *testing.T) {
	f := newBackendFixture(t)
	f.s3VaultSecrets()
	f.secondS3Set()
	cfg := f.config()
	first, second := f.s3Binding(), f.secondS3Binding()
	second.Bucket = first.Bucket
	cfg.Bindings = []Binding{first, second}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrUnavailable {
		t.Fatalf("two S3 bindings sharing one bucket must fail with ErrUnavailable, got %v", err)
	}
	second.Bucket = "lab-source-two-backups"
	cfg.Bindings = []Binding{first, second}
	if _, err := validateConfig(context.Background(), cfg, true); err != nil {
		t.Fatalf("two S3 bindings with one bucket per source must be accepted, got %v", err)
	}
}

// Sources hold no storage credentials (SEC-008): the S3 backend runs from the
// appliance. The source-process contract already rejects the combination
// fail-closed — every source-process binding requires a local source profile,
// which an S3 binding does not carry — and this test pins that boundary.
func TestS3BindingRejectsSourceProcessConfiguration(t *testing.T) {
	f := newBackendFixture(t)
	f.s3VaultSecrets()
	cfg := f.config()
	cfg.SourceProcess = &SourceProcessConfig{
		Binary:           filepath.Join(f.root, "source-worker"),
		SHA256:           strings.Repeat("e", 64),
		ScratchDirectory: filepath.Join(f.root, "scratch"),
		MaximumMillis:    60000,
	}
	cfg.Bindings = []Binding{f.s3Binding()}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrUnavailable {
		t.Fatalf("S3 binding with a managed source process must fail with ErrUnavailable, got %v", err)
	}
}

// The S3 bucket policy is append-only: deletion is denied at the storage
// layer. The adapter never runs the prune profile against an S3 binding — a
// prune claim for an S3 policy is rejected before any journal or native work.
func TestS3BindingPruneClaimRejectedBeforeNativeWork(t *testing.T) {
	f := newBackendFixture(t)
	f.s3VaultSecrets()
	if err := f.store.CreatePruneRequest(context.Background(), state.LocalVaultCaller(), "prune-job-s3", "s3-daily", time.Minute, 1); err != nil {
		t.Fatal(err)
	}
	binding := f.s3Binding()
	a := &Adapter{
		config:    Config{Store: f.store, PruneJobs: true},
		manifest:  runtimeManifest{PruneJobs: true},
		bindings:  map[string]Binding{binding.PolicyID: binding},
		ctx:       context.Background(),
		cancel:    func() {},
		closeDone: make(chan struct{}),
	}
	claim := state.Claim{ID: "prune-job-s3", PolicyID: binding.PolicyID, Kind: "prune", ExecutionID: strings.Repeat("a", 32), Attempt: 1}
	if _, err := a.pruneJobParameters(context.Background(), claim); err != ErrUnavailable {
		t.Fatalf("prune claim against an S3 binding must be rejected with ErrUnavailable, got %v", err)
	}
}

// The S3 repository address is s3:https://endpoint/bucket[/prefix]: the
// credentials run exclusively through the process environment, never inside
// the address (SEC-008).
func TestS3RepositoryAddressCarriesNoCredentials(t *testing.T) {
	b := Binding{RepositoryKind: "s3", Endpoint: "https://127.0.0.1:9110", Bucket: "lab-source-backups", Prefix: "restic"}
	if got := s3RepositoryAddress(b); got != "s3:https://127.0.0.1:9110/lab-source-backups/restic" {
		t.Fatalf("unexpected S3 repository address: %q", got)
	}
	b.Prefix = ""
	if got := s3RepositoryAddress(b); got != "s3:https://127.0.0.1:9110/lab-source-backups" {
		t.Fatalf("unexpected S3 repository address without prefix: %q", got)
	}
}

// The repository address follows the backend: the local path model, the
// pinned REST URL and the S3 endpoint form.
func TestRepositoryAddressFollowsBackend(t *testing.T) {
	local := Binding{RepositoryPath: "/srv/repository"}
	rest := Binding{RepositoryKind: "rest", RepositoryURL: "rest:https://127.0.0.1:18432/"}
	s3 := Binding{RepositoryKind: "s3", Endpoint: "https://127.0.0.1:9110", Bucket: "lab-source-backups"}
	if got := repositoryAddress(local); got != "/srv/repository" {
		t.Fatalf("local binding address: %q", got)
	}
	if got := repositoryAddress(rest); got != "rest:https://127.0.0.1:18432/" {
		t.Fatalf("rest binding address: %q", got)
	}
	if got := repositoryAddress(s3); got != "s3:https://127.0.0.1:9110/lab-source-backups" {
		t.Fatalf("s3 binding address: %q", got)
	}
}

// The S3 credential environment carries the AWS pair restic's S3 backend
// reads. The pair reaches the pinned engine through the process environment —
// never argv, the repository address or logs (SEC-008).
func TestS3CredentialEnvironmentCarriesValuesOutsideArgv(t *testing.T) {
	env := s3CredentialEnvironment([]byte("synthetic-access-key"), []byte("synthetic-secret-key"))
	if len(env) != 2 {
		t.Fatalf("unexpected S3 credential environment size: %d", len(env))
	}
	if env[0] != "AWS_ACCESS_KEY_ID=synthetic-access-key" {
		t.Fatalf("unexpected access key environment: %q", env[0])
	}
	if env[1] != "AWS_SECRET_ACCESS_KEY=synthetic-secret-key" {
		t.Fatalf("unexpected secret key environment: %q", env[1])
	}
}

// The S3 credentials resolve as opaque values from the vault under the held
// claim (SEC-008): the pair never appears in the manifest, the repository
// address or logs, and a binding without both vault secrets fails closed.
func TestS3VaultCredentialsResolveUnderHeldClaim(t *testing.T) {
	f := newBackendFixture(t)
	f.s3VaultSecrets()
	binding := f.s3Binding()
	ctx := context.Background()
	if err := f.store.Enqueue(ctx, state.Job{ID: "s3-credential-claim", PolicyID: binding.PolicyID}); err != nil {
		t.Fatal(err)
	}
	admissionAt := time.Now().UTC()
	if err := f.store.CreateJobPool(ctx, state.LocalVaultCaller(), state.JobPool{ID: "s3-pool", Zone: "UTC", Hour: admissionAt.Hour(), Minute: admissionAt.Minute(), WindowMinutes: 5, MaxParallel: 1, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 5, PolicyIDs: []string{binding.PolicyID}}); err != nil {
		t.Fatal(err)
	}
	claim, err := f.store.ClaimNextObserved(ctx, admissionAt, 1, time.Minute, load.Sample{At: admissionAt, CPU: 20, Memory: 20, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	a := &Adapter{
		config:    Config{Store: f.store, VaultIdentity: filepath.Join(f.vaultKey, "identity.txt")},
		bindings:  map[string]Binding{binding.PolicyID: binding},
		ctx:       context.Background(),
		cancel:    func() {},
		closeDone: make(chan struct{}),
	}
	creds, err := a.s3VaultCredentials(ctx, claim, binding)
	if err != nil {
		t.Fatal("s3 credential resolution", err)
	}
	if string(creds.AccessKey) != "synthetic-s3-access-key" || string(creds.SecretKey) != "synthetic-s3-secret-key" {
		t.Fatal("resolved S3 credentials do not match the vault pair")
	}
	for _, value := range [][]byte{creds.AccessKey, creds.SecretKey} {
		if bytes.Contains(value, []byte("\x00")) || bytes.Contains(value, []byte("\r")) || bytes.Contains(value, []byte("\n")) {
			t.Fatal("resolved credential carries control characters")
		}
	}
}

// The S3 object-lock contract belongs to the S3 backend and carries the
// qualified protection: GOVERNANCE is rejected (bypassable), the retention
// window is at least one day, and a contract on another repository model is
// rejected fail-closed.
func TestS3ObjectLockContractValidation(t *testing.T) {
	f := newBackendFixture(t)
	f.s3VaultSecrets()
	cfg := f.config()

	governance := f.s3Binding()
	governance.S3ObjectLock = &S3ObjectLockContract{Mode: "GOVERNANCE", Days: 1}
	cfg.Bindings = []Binding{governance}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrIdentity {
		t.Fatalf("GOVERNANCE contract must fail with ErrIdentity, got %v", err)
	}

	zeroDays := f.s3Binding()
	zeroDays.S3ObjectLock = &S3ObjectLockContract{Mode: "COMPLIANCE", Days: 0}
	cfg.Bindings = []Binding{zeroDays}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrIdentity {
		t.Fatalf("zero-day contract must fail with ErrIdentity, got %v", err)
	}

	onLocal := f.localBinding()
	onLocal.S3ObjectLock = &S3ObjectLockContract{Mode: "COMPLIANCE", Days: 1}
	cfg.Bindings = []Binding{onLocal}
	if _, err := validateConfig(context.Background(), cfg, true); err != ErrUnavailable {
		t.Fatalf("object-lock contract on the local model must fail with ErrUnavailable, got %v", err)
	}

	cfg.Bindings = []Binding{f.s3Binding()}
	if _, err := validateConfig(context.Background(), cfg, true); err != nil {
		t.Fatalf("binding without a contract must stay accepted, got %v", err)
	}

	withContract := f.s3Binding()
	withContract.S3ObjectLock = &S3ObjectLockContract{Mode: "COMPLIANCE", Days: 1}
	cfg.Bindings = []Binding{withContract}
	if _, err := validateConfig(context.Background(), cfg, true); err != nil {
		t.Fatalf("valid COMPLIANCE/1 contract must be accepted, got %v", err)
	}
}
