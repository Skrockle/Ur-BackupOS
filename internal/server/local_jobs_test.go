package server

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

// symlinkPrivilegeErrno is ERROR_PRIVILEGE_NOT_HELD (1314) from
// CreateSymbolicLink without the SeCreateSymbolicLinkPrivilege on Windows.
const symlinkPrivilegeErrno = syscall.Errno(1314)

type modelJobOwner struct {
	done chan struct{}
	once sync.Once
	hold bool
	fail bool
}

func (a *modelJobOwner) Recover(context.Context, []state.Claim) error {
	if a.fail {
		return errors.New("inventory conflict")
	}
	return nil
}
func (a *modelJobOwner) Inspect(context.Context, state.Claim) (state.Outcome, error) {
	return state.Outcome{}, errors.New("no native model execution")
}
func (a *modelJobOwner) Execute(context.Context, state.Claim) error {
	return errors.New("model cannot execute")
}
func (a *modelJobOwner) Done() <-chan struct{} { return a.done }
func (a *modelJobOwner) Close() error {
	if a.hold {
		return jobs.ErrShutdown
	}
	a.once.Do(func() { close(a.done) })
	return nil
}
func modelJobStore(t *testing.T) *state.Store {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private state unsupported")
	}
	s, err := state.Initialize(context.Background(), filepath.Join(testsupport.TempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func TestLocalJobServiceStartupShutdownAndOneShot(t *testing.T) {
	s := modelJobStore(t)
	owner := &modelJobOwner{done: make(chan struct{})}
	service := &localJobService{runner: &jobs.Runner{Store: s, Adapter: owner, Workers: 1, OperationTimeout: time.Second}, adapter: owner}
	if err := service.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := service.start(context.Background()); err == nil {
		t.Fatal("owner started twice")
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	if !service.stopped() {
		t.Fatal("owner not joined")
	}
	if err := service.start(context.Background()); err == nil {
		t.Fatal("closed owner restarted")
	}
}
func TestLocalJobServiceFailedInventoryNeverReady(t *testing.T) {
	s := modelJobStore(t)
	owner := &modelJobOwner{done: make(chan struct{}), fail: true}
	service := &localJobService{runner: &jobs.Runner{Store: s, Adapter: owner, Workers: 1, OperationTimeout: time.Second}, adapter: owner}
	if err := service.start(context.Background()); err == nil {
		t.Fatal("failed inventory started server jobs")
	}
	select {
	case <-service.runner.Ready():
		t.Fatal("failure published ready")
	default:
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
}
func TestServerCloseRetainsStoreUntilOwnerCallbacksJoined(t *testing.T) {
	store := modelJobStore(t)
	owner := &modelJobOwner{done: make(chan struct{}), hold: true}
	service := &localJobService{adapter: owner}
	server := &Server{http: &http.Server{}, state: store, jobs: service}
	if err := server.Close(); !errors.Is(err, jobs.ErrShutdown) {
		t.Fatal("unconfirmed close hidden", err)
	}
	if _, err := store.Snapshot(context.Background()); err != nil {
		t.Fatal("store closed under live owner", err)
	}
	owner.hold = false
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Snapshot(context.Background()); err == nil {
		t.Fatal("joined server retained store")
	}
}
func TestLocalJobBoundsRejectOverflowAndMissingSourceProcess(t *testing.T) {
	valid := LocalJobs{Workers: 1, OperationMillis: 1000, LeaseMillis: 1000, RecoveryMillis: 1000, SourceProcess: &native.SourceProcessConfig{}}
	if !validLocalJobLimits(valid) {
		t.Fatal("bounded config rejected")
	}
	for _, change := range []func(*LocalJobs){func(c *LocalJobs) { c.SourceProcess = nil }, func(c *LocalJobs) { c.Workers = 9 }, func(c *LocalJobs) { c.OperationMillis = 1 << 62 }, func(c *LocalJobs) { c.LeaseMillis = 999 }, func(c *LocalJobs) { c.RecoveryMillis = 300001 }} {
		c := valid
		change(&c)
		if validLocalJobLimits(c) {
			t.Fatal("unbounded config accepted")
		}
	}
}

// Listener entry is observable without opening a network port or accepting TLS.
type observedJobListener struct {
	entered chan struct{}
	closed  chan struct{}
	enter   sync.Once
	stop    sync.Once
}

func (l *observedJobListener) Accept() (net.Conn, error) {
	l.enter.Do(func() { close(l.entered) })
	<-l.closed
	return nil, net.ErrClosed
}
func (l *observedJobListener) Close() error   { l.stop.Do(func() { close(l.closed) }); return nil }
func (l *observedJobListener) Addr() net.Addr { return &net.TCPAddr{} }

type gatedJobOwner struct {
	*modelJobOwner
	recovering chan struct{}
	release    chan struct{}
}

func (a *gatedJobOwner) Recover(ctx context.Context, _ []state.Claim) error {
	close(a.recovering)
	select {
	case <-a.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestServerInventoryBarrierAndUnexpectedJobOwnerStop(t *testing.T) {
	store := modelJobStore(t)
	owner := &gatedJobOwner{modelJobOwner: &modelJobOwner{done: make(chan struct{})}, recovering: make(chan struct{}), release: make(chan struct{})}
	service := &localJobService{runner: &jobs.Runner{Store: store, Adapter: owner, Workers: 1, OperationTimeout: time.Second}, adapter: owner}
	server := &Server{http: &http.Server{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}}, state: store, jobs: service}
	listener := &observedJobListener{entered: make(chan struct{}), closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, listener) }()
	select {
	case <-owner.recovering:
	case <-time.After(3 * time.Second):
		t.Fatal("inventory not entered")
	}
	select {
	case <-listener.entered:
		t.Fatal("HTTP accepted before inventory")
	default:
	}
	close(owner.release)
	select {
	case <-listener.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP not started after inventory")
	}
	// End only the runner's child context. The server context remains live.
	service.mu.Lock()
	stop := service.cancel
	service.mu.Unlock()
	stop()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "local job owner stopped unexpectedly") {
			t.Fatal("owner failure hidden", err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("owner failure did not stop server")
	}
	if ctx.Err() != nil {
		t.Fatal("test cancelled server rather than supervising owner")
	}
	if !service.stopped() {
		t.Fatal("adapter not joined")
	}
	if _, err := store.Snapshot(context.Background()); err == nil {
		t.Fatal("server retained store after joined stop")
	}
}

func TestLocalJobsRejectServerTrustInsideAnyWorkerRoot(t *testing.T) {
	base := testsupport.TempDir(t)
	dir := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	trust := dir("trust")
	file := func(name string) string {
		p := filepath.Join(trust, name)
		if err := os.WriteFile(p, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := Config{CertificateFile: file("cert"), KeyFile: file("key"), ClientCAFile: file("ca"), AuditWitnessFile: file("witness")}
	c := LocalJobs{RuntimeDirectory: dir("runtime"), SourceProcess: &native.SourceProcessConfig{ScratchDirectory: dir("scratch")}, Bindings: []native.Binding{{SourcePath: dir("source"), RepositoryPath: dir("repo"), SourceProfileDirectory: dir("profile")}}}
	if err := protectLocalJobs(cfg, c, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"runtime", "scratch", "source", "repo", "profile"} {
		t.Run(name, func(t *testing.T) {
			copy := c
			source := *c.SourceProcess
			copy.SourceProcess = &source
			copy.Bindings = append([]native.Binding(nil), c.Bindings...)
			switch name {
			case "runtime":
				copy.RuntimeDirectory = trust
			case "scratch":
				copy.SourceProcess.ScratchDirectory = trust
			case "source":
				copy.Bindings[0].SourcePath = trust
			case "repo":
				copy.Bindings[0].RepositoryPath = trust
			case "profile":
				copy.Bindings[0].SourceProfileDirectory = trust
			}
			if err := protectLocalJobs(cfg, copy, nil, nil); err == nil {
				t.Fatal("server trust exposed to local worker")
			}
		})
	}
	c.Restores = &LocalRestores{Destinations: []LocalRestoreDestination{{Registry: c.Bindings[0].SourcePath}}}
	if err := protectLocalJobs(cfg, c, nil, nil); err == nil {
		t.Fatal("restore registry exposed to source worker")
	}
	c.Restores = nil
	alias := filepath.Join(base, "source-alias")
	if err := os.Symlink(c.Bindings[0].SourcePath, alias); err != nil {
		// Windows without the SeCreateSymbolicLinkPrivilege cannot create the
		// fixture; the alias assertion stays covered by the Linux CI leg.
		if errors.Is(err, symlinkPrivilegeErrno) {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	c.Bindings[0].SourcePath = alias
	if err := protectLocalJobs(cfg, c, nil, nil); err == nil {
		t.Fatal("noncanonical source accepted")
	}
}

func TestRestoreServerProtectionAllowsOnlyMissingCanonicalSource(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("native private profiles required")
	}
	base := testsupport.TempDir(t)
	dir := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	file := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.WriteFile(p, []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := Config{CertificateFile: file("cert"), KeyFile: file("key"), ClientCAFile: file("ca")}
	source := filepath.Join(base, "absent-source")
	c := LocalJobs{RuntimeDirectory: dir("runtime"), SourceProcess: &native.SourceProcessConfig{ScratchDirectory: dir("scratch")}, Bindings: []native.Binding{{SourcePath: source, RepositoryPath: dir("repo"), SourceProfileDirectory: dir("profile")}}, Restores: &LocalRestores{}}
	if err := protectLocalJobs(cfg, c, nil, nil); err != nil {
		t.Fatal("canonical absent source blocked restore restart", err)
	}
	c.Restores = nil
	if err := protectLocalJobs(cfg, c, nil, nil); err == nil {
		t.Fatal("backup-only default changed")
	}
	c.Restores = &LocalRestores{}
	if err := os.Symlink(filepath.Join(base, "not-present"), source); err != nil {
		t.Fatal(err)
	}
	if err := protectLocalJobs(cfg, c, nil, nil); err == nil {
		t.Fatal("dangling source link accepted")
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	c.Bindings[0].RepositoryPath = filepath.Join(base, "missing-repo")
	if err := protectLocalJobs(cfg, c, nil, nil); err == nil {
		t.Fatal("missing repository accepted")
	}
}

// The S3 job section is a separate adapter behind the common router: it
// carries only S3 bindings (the source-process path is not qualified for S3),
// its own runtime directory and policies disjoint from the local adapter's.
func TestLocalJobsS3SectionContract(t *testing.T) {
	base := testsupport.TempDir(t)
	dir := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	trust := dir("trust")
	file := func(name string) string {
		p := filepath.Join(trust, name)
		if err := os.WriteFile(p, []byte("synthetic"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cfg := Config{CertificateFile: file("cert"), KeyFile: file("key"), ClientCAFile: file("ca")}
	c := LocalJobs{
		RuntimeDirectory: dir("runtime"),
		SourceProcess:    &native.SourceProcessConfig{ScratchDirectory: dir("scratch")},
		Bindings:         []native.Binding{{PolicyID: "local-daily", SourcePath: dir("source"), RepositoryPath: dir("repo"), SourceProfileDirectory: dir("profile")}},
		S3: &LocalS3Jobs{
			RuntimeDirectory: dir("s3-runtime"),
			Bindings:         []native.Binding{{PolicyID: "s3-daily", RepositoryKind: "s3", Endpoint: "https://127.0.0.1:9110", Bucket: "s3-source-backups", CACertPath: filepath.Join(base, "s3-ca.pem"), SourcePath: dir("s3-source")}},
		},
	}
	if err := os.WriteFile(c.S3.Bindings[0].CACertPath, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The S3 section is protected like the local one and its trust anchor is
	// not exposed to any worker root.
	if err := protectLocalJobs(cfg, c, nil, nil); err != nil {
		t.Fatal("s3 section protection rejected", err)
	}
	s3Runtime := *c.S3
	s3Runtime.Bindings = append([]native.Binding(nil), c.S3.Bindings...)
	s3Runtime.RuntimeDirectory = trust
	unsafe := c
	unsafe.S3 = &s3Runtime
	if err := protectLocalJobs(cfg, unsafe, nil, nil); err == nil {
		t.Fatal("server trust exposed to the s3 worker root")
	}
	unsafeS3 := *c.S3
	unsafeS3.Bindings = append([]native.Binding(nil), c.S3.Bindings...)
	unsafeS3.Bindings[0].SourcePath = trust
	unsafe = c
	unsafe.S3 = &unsafeS3
	if err := protectLocalJobs(cfg, unsafe, nil, nil); err == nil {
		t.Fatal("server trust exposed to the s3 source root")
	}

	// Fail-closed contract: only S3 bindings, no source profile, policies
	// disjoint from the local adapter's.
	localKind := *c.S3
	localKind.Bindings = append([]native.Binding(nil), c.S3.Bindings...)
	localKind.Bindings[0].RepositoryKind = ""
	if validLocalS3Jobs(&localKind, c.Bindings) {
		t.Fatal("s3 section with a local-kind binding accepted")
	}
	profiled := *c.S3
	profiled.Bindings = append([]native.Binding(nil), c.S3.Bindings...)
	profiled.Bindings[0].SourceProfileDirectory = c.Bindings[0].SourceProfileDirectory
	if validLocalS3Jobs(&profiled, c.Bindings) {
		t.Fatal("s3 section with a source profile accepted")
	}
	shared := *c.S3
	shared.Bindings = append([]native.Binding(nil), c.S3.Bindings...)
	shared.Bindings[0].PolicyID = c.Bindings[0].PolicyID
	if validLocalS3Jobs(&shared, c.Bindings) {
		t.Fatal("s3 section sharing a local policy accepted")
	}
	if !validLocalS3Jobs(c.S3, c.Bindings) {
		t.Fatal("coherent s3 section rejected")
	}
}
