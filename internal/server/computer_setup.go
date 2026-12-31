package server

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/poolsource"
	"ur-backupos/internal/privatefs"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// PoolSetup connects the setup of a computer with the root helper that owns
// the storage (docs/architecture/2026-12-27-pool-source-helper.md).
type PoolSetup struct {
	SpoolDirectory string `json:"spool_directory"`
	Endpoint       string `json:"endpoint"`
	CACertPath     string `json:"ca_cert_path"`
	// RecoveryRecipient is the public half of the recovery key on paper.
	RecoveryRecipient string `json:"recovery_recipient"`
}

// ComputerSetup is what an administrator chose for one computer. All names
// derive from Name; the request block holds public keys only.
type ComputerSetup struct {
	Format        int    `json:"format"`
	Name          string `json:"name"`
	Platform      string `json:"platform"`
	Request       string `json:"request"`
	SourcePath    string `json:"source_path"`
	RetentionDays int    `json:"retention_days"`
	QuotaBytes    uint64 `json:"quota_bytes"`
	Hour          int    `json:"hour"`
	Minute        int    `json:"minute"`
	Zone          string `json:"zone"`
}

func (c ComputerSetup) source() string     { return c.Name }
func (c ComputerSetup) repository() string { return "pool-" + c.Name }
func (c ComputerSetup) policy() string     { return c.Name }
func (c ComputerSetup) agent() string      { return "agent-" + c.Name }
func (c ComputerSetup) password() string   { return "restic-" + c.Name }

func (c ComputerSetup) schedule() state.Schedule {
	return state.Schedule{ID: c.policy(), PolicyID: c.policy(), Zone: c.Zone, Hour: c.Hour, Minute: c.Minute}
}

const (
	maxComputerRetentionDays = 365
	minComputerQuota         = 1_000_000_000
	maxComputerQuota         = 1_000_000_000_000_000
	computerSetupLimit       = 15 * time.Minute
)

// invalidField names the first field that cannot be used, "" if none.
func (c ComputerSetup) invalidField() string {
	if field := c.invalidChoice(); field != "" {
		return field
	}
	if _, err := agentsetup.DecodeRequest(c.Request); err != nil {
		return "request"
	}
	return ""
}

// invalidChoice checks everything but the request, which a computer that is
// paired by a command sends later.
func (c ComputerSetup) invalidChoice() string {
	if !identifiers.Valid(c.Name) || !identifiers.Valid(restoreDestinationID(c.policy())) {
		return "name"
	}
	if !strings.HasPrefix(c.SourcePath, "/") || filepath.ToSlash(filepath.Clean(c.SourcePath)) != c.SourcePath || c.SourcePath == "/" || len(c.SourcePath) > 4096 || strings.ContainsFunc(c.SourcePath, func(r rune) bool { return r < 32 || r == 127 }) {
		return "path"
	}
	if c.RetentionDays < 1 || c.RetentionDays > maxComputerRetentionDays {
		return "retention"
	}
	if c.QuotaBytes < minComputerQuota || c.QuotaBytes > maxComputerQuota {
		return "quota"
	}
	if c.Hour < 0 || c.Hour > 23 || c.Minute < 0 || c.Minute > 59 {
		return "time"
	}
	if _, err := c.schedule().DueOn("2026-12-27"); err != nil {
		return "zone"
	}
	if c.Format != 1 || c.Platform != "linux" {
		return "platform"
	}
	return ""
}

// ComputerStep is the step a setup is at; the page translates it.
type ComputerStep string

const (
	ComputerRegister   ComputerStep = "register"
	ComputerStorage    ComputerStep = "storage"
	ComputerRepository ComputerStep = "repository"
	ComputerPlan       ComputerStep = "plan"
	ComputerPrepared   ComputerStep = "prepared"
)

// ComputerStatus is one setup as the console may show it. Reason is a fixed
// text of the pool helper or empty.
type ComputerStatus struct {
	Setup           ComputerSetup
	Step            ComputerStep
	Running, Failed bool
	Rescued         bool // the rescue bundle was downloaded
	Reason          string
	Began           time.Time // of a running step chain
}

var (
	errComputerBusy    = errors.New("another computer is being set up")
	errComputerLimit   = errors.New("no further computer possible")
	errComputerExists  = errors.New("name already in use")
	errComputerUnknown = errors.New("computer setup not found")

	errComputerConnected = errors.New("computer is already connected")
	errInvitationOpen    = errors.New("the last invitation is still valid")
)

// computerSetupOwner carries one setup at a time through its steps. Every step
// checks what already exists, so an interrupted setup is continued by calling
// it again. Nothing it created is ever removed.
type computerSetupOwner struct {
	cfg        Config
	store      *state.Store
	plans      *agentPlanOwner
	issuer     *pki.Intermediate
	roots      *x509.CertPool
	storage    func(context.Context, state.VaultCaller, poolsource.Plan, bool) (poolsource.Progress, error)
	repository func(context.Context, native.Binding) (native.CreatedRepository, error)
	poll       time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup
	mu     sync.Mutex
	active string
	last   map[string]ComputerStatus // of this process
}

func newComputerSetupOwner(cfg Config, store *state.Store, plans *agentPlanOwner, issuer *pki.Intermediate, roots *x509.CertPool) *computerSetupOwner {
	c := *cfg.AgentPlans
	vault := filepath.Dir(c.VaultIdentity)
	client := &poolsource.Client{Dir: c.Setup.SpoolDirectory, Endpoint: c.Setup.Endpoint, VaultDir: vault}
	o := &computerSetupOwner{cfg: cfg, store: store, plans: plans, issuer: issuer, roots: roots, poll: time.Second, last: map[string]ComputerStatus{}}
	o.ctx, o.cancel = context.WithCancel(context.Background())
	o.storage = func(ctx context.Context, caller state.VaultCaller, p poolsource.Plan, retry bool) (poolsource.Progress, error) {
		return client.Advance(ctx, store, caller, p, retry)
	}
	o.repository = func(ctx context.Context, b native.Binding) (native.CreatedRepository, error) {
		if err := c.installTool(engineProgram, "restic", nativeexec.ResticLinuxAMD64Digest); err != nil {
			return native.CreatedRepository{}, err
		}
		runtime := filepath.Join(c.RuntimeDirectory, "repository")
		for _, p := range []string{runtime, filepath.Join(runtime, "tmp")} {
			if err := os.Mkdir(p, 0o700); err != nil && !os.IsExist(err) {
				return native.CreatedRepository{}, errors.New("repository runtime unavailable")
			}
		}
		return native.CreateObjectRepository(ctx, store, c.engine(), runtime, c.VaultIdentity, b)
	}
	plans.busy = o.busy
	return o
}

// close stops a running step and waits for it.
func (o *computerSetupOwner) close() {
	if o == nil {
		return
	}
	o.cancel()
	o.work.Wait()
}

func (o *computerSetupOwner) directory() string {
	return filepath.Join(o.cfg.AgentPlans.RuntimeDirectory, "computers")
}

func (o *computerSetupOwner) file(name string) string {
	return filepath.Join(o.directory(), name+".json")
}

func (o *computerSetupOwner) read(name string) (ComputerSetup, error) {
	var c ComputerSetup
	if !identifiers.Valid(name) {
		return c, errComputerUnknown
	}
	data, err := privatefs.ReadPrivate(o.file(name), 32<<10)
	if err != nil || strictjson.Decode(data, &c) != nil || c.Name != name || c.invalidField() != "" {
		return ComputerSetup{}, errComputerUnknown
	}
	return c, nil
}

// chosenQuota is the limit a computer was set up with. It says nothing about a
// later change.
func (o *computerSetupOwner) chosenQuota(target string) (uint64, bool) {
	name, ok := strings.CutPrefix(target, "pool-")
	if o == nil || !ok {
		return 0, false
	}
	c, err := o.read(name)
	return c.QuotaBytes, err == nil && c.repository() == target
}

// save publishes the record once; a name is never reused for other values.
func (o *computerSetupOwner) save(c ComputerSetup) error {
	failed := errors.New("computer setup not saved")
	if err := os.Mkdir(o.directory(), 0o700); err != nil && !os.IsExist(err) {
		return failed
	}
	info, err := os.Lstat(o.directory())
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return failed
	}
	data, err := json.Marshal(c)
	if err != nil {
		return failed
	}
	f, err := os.CreateTemp(o.directory(), ".new-")
	if err != nil {
		return failed
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	if closeErr := f.Close(); writeErr != nil || syncErr != nil || closeErr != nil {
		return failed
	}
	// Link refuses an existing name, so a crash never leaves half a record.
	if err = os.Link(f.Name(), o.file(c.Name)); err != nil {
		if os.IsExist(err) {
			return errComputerExists
		}
		return failed
	}
	return privatefs.SyncDirectory(o.directory())
}

// begin saves a new setup and starts it. The caller has checked the session.
func (o *computerSetupOwner) begin(ctx context.Context, caller state.VaultCaller, c ComputerSetup) error {
	if !caller.Principal.Allows(access.ManageConfiguration, access.Scope{}) {
		return errors.New("computer setup requires an administrator")
	}
	if c.invalidField() != "" {
		return errors.New("computer setup rejected")
	}
	if err := o.free(ctx, caller, c); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.active != "" {
		return errComputerBusy
	}
	// Not status: it takes the lock itself.
	if known, err := o.saved(); err != nil {
		return err
	} else if len(known) >= maxAgentPlans {
		return errComputerLimit
	}
	if err := o.save(c); err != nil {
		return err
	}
	o.startLocked(caller, c)
	return nil
}

// running is the one setup at work now.
func (o *computerSetupOwner) running() (ComputerStatus, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.last[o.active], o.active != ""
}

func (o *computerSetupOwner) busy() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.active != ""
}

// free reports whether nothing else uses the names of this setup.
func (o *computerSetupOwner) free(ctx context.Context, caller state.VaultCaller, c ComputerSetup) error {
	snapshot, err := o.store.Snapshot(ctx)
	if err != nil {
		return errors.New("stored plans unavailable")
	}
	for _, v := range snapshot.Sources {
		// A registered computer may be set up; a second agent may not join it.
		if v.ID == c.source() && v.Kind != c.Platform {
			return errComputerExists
		}
	}
	identities, err := o.store.ListIdentities(ctx, caller)
	if err != nil {
		return errors.New("identities unavailable")
	}
	for _, m := range identities {
		if m.ID == c.agent() || (m.Role == access.Agent && m.State != "revoked" && contains(m.SourceIDs, c.source())) {
			return errComputerExists
		}
	}
	for _, v := range snapshot.Targets {
		if v.ID == c.repository() {
			return errComputerExists
		}
	}
	for _, v := range snapshot.Policies {
		if v.ID == c.policy() {
			return errComputerExists
		}
	}
	return nil
}

// resume continues a saved setup after a failure or a restart.
func (o *computerSetupOwner) resume(caller state.VaultCaller, name string) error {
	if !caller.Principal.Allows(access.ManageConfiguration, access.Scope{}) {
		return errors.New("computer setup requires an administrator")
	}
	c, err := o.read(name)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.active != "" {
		return errComputerBusy
	}
	if o.prepared(name) {
		return nil
	}
	o.startLocked(caller, c)
	return nil
}

func (o *computerSetupOwner) startLocked(caller state.VaultCaller, c ComputerSetup) {
	if o.ctx.Err() != nil {
		return
	}
	o.active = c.Name
	o.last[c.Name] = ComputerStatus{Setup: c, Step: ComputerRegister, Running: true, Began: time.Now()}
	o.work.Add(1)
	go func() {
		defer o.work.Done()
		ctx, cancel := context.WithTimeout(o.ctx, computerSetupLimit)
		defer cancel()
		reason, err := o.advance(ctx, caller, c)
		o.mu.Lock()
		defer o.mu.Unlock()
		st := o.last[c.Name]
		st.Running, st.Failed, st.Reason = false, err != nil, reason
		o.last[c.Name], o.active = st, ""
	}()
}

func (o *computerSetupOwner) step(name string, s ComputerStep) {
	o.mu.Lock()
	defer o.mu.Unlock()
	st := o.last[name]
	st.Step = s
	o.last[name] = st
}

func (o *computerSetupOwner) advance(ctx context.Context, caller state.VaultCaller, c ComputerSetup) (reason string, err error) {
	if err = o.store.EnsureVault(ctx, caller, filepath.Dir(o.cfg.AgentPlans.VaultIdentity)); err != nil {
		return "", err
	}
	if err = o.register(ctx, caller, c); err != nil {
		return "", err
	}
	o.step(c.Name, ComputerStorage)
	plan := poolsource.Plan{SourceID: c.source(), RepositoryID: c.repository(), RetentionDays: c.RetentionDays, QuotaBytes: c.QuotaBytes}
	var p poolsource.Progress
	for retry := true; ; retry = false {
		if p, err = o.storage(ctx, caller, plan, retry); err != nil {
			return "", err
		}
		if p.Failed {
			return p.Reason, errors.New("pool helper failed")
		}
		if p.Done {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(o.poll):
		}
	}
	o.step(c.Name, ComputerRepository)
	password, err := o.ensurePassword(ctx, caller, c)
	if err != nil {
		return "", err
	}
	b := native.Binding{PolicyID: c.policy(), SourceID: c.source(), RepositoryID: c.repository(), SourcePath: c.SourcePath, RepositoryKind: "s3", CACertPath: o.cfg.AgentPlans.Setup.CACertPath, Endpoint: p.Result.Endpoint, Bucket: p.Result.Bucket, Password: password, S3AccessKey: &p.Result.AccessKey, S3SecretKey: &p.Result.SecretKey}
	created, err := o.repository(ctx, b)
	if err != nil {
		return "", err
	}
	o.step(c.Name, ComputerPlan)
	request, err := agentsetup.DecodeRequest(c.Request)
	if err != nil {
		return "", err
	}
	if !o.prepared(c.Name) {
		if err = o.plans.add(ctx, caller, AgentPlan{PolicyID: c.policy(), AgentID: c.agent(), AgentRecipient: request.Recipient, SourcePath: c.SourcePath, Endpoint: b.Endpoint, CACertPath: b.CACertPath, Bucket: b.Bucket, Prefix: created.Prefix, Password: password, AccessKey: p.Result.AccessKey, SecretKey: p.Result.SecretKey, NativeRepositoryID: created.NativeRepositoryID, NativeConfigSHA256: created.NativeConfigSHA256}); err != nil {
			return "", err
		}
	}
	o.step(c.Name, ComputerPrepared)
	return "", nil
}

// register creates source, target and plan through the audited owner. What
// exists must be exactly what this setup would create.
func (o *computerSetupOwner) register(ctx context.Context, caller state.VaultCaller, c ComputerSetup) error {
	snapshot, err := o.store.Snapshot(ctx)
	if err != nil {
		return errors.New("stored plans unavailable")
	}
	conflict := errors.New("stored source, target or plan differs from the setup")
	var source, target, policy bool
	for _, v := range snapshot.Sources {
		if v.ID == c.source() {
			if source = v.Kind == c.Platform; !source {
				return conflict
			}
		}
	}
	for _, v := range snapshot.Targets {
		if v.ID == c.repository() {
			if target = v.Kind == "s3"; !target {
				return conflict
			}
		}
	}
	for _, v := range snapshot.Policies {
		if v.ID == c.policy() {
			if policy = v.SourceID == c.source() && v.TargetID == c.repository(); !policy {
				return conflict
			}
		}
	}
	var changes []state.Configuration
	if !source {
		changes = append(changes, state.Configuration{Source: &state.Source{ID: c.source(), Kind: c.Platform}})
	}
	if !target {
		changes = append(changes, state.Configuration{Target: &state.Target{ID: c.repository(), Kind: "s3"}})
	}
	if !policy {
		schedule := c.schedule()
		changes = append(changes, state.Configuration{Policy: &state.Policy{ID: c.policy(), SourceID: c.source(), TargetID: c.repository()}, Schedule: &schedule})
	}
	for _, change := range changes {
		if err := o.store.CreateConfiguration(ctx, caller, change); err != nil {
			return err
		}
	}
	return nil
}

// ensurePassword stores the repository password before the repository exists;
// a stored one is used and never replaced.
func (o *computerSetupOwner) ensurePassword(ctx context.Context, caller state.VaultCaller, c ComputerSetup) (state.VaultReference, error) {
	stored, err := o.store.ListVault(ctx, caller)
	if err != nil {
		return state.VaultReference{}, err
	}
	for _, s := range stored {
		if s.ID == c.password() {
			if s.SourceID != c.source() || s.RepositoryID != c.repository() || s.Purpose != "restic-password" {
				return state.VaultReference{}, errors.New("vault entry belongs to another source")
			}
			return state.VaultReference{ID: s.ID, Version: s.Version}, nil
		}
	}
	seed := make([]byte, 32)
	if _, err = rand.Read(seed); err != nil {
		return state.VaultReference{}, errors.New("password not generated")
	}
	password := make([]byte, 64)
	hex.Encode(password, seed)
	clear(seed)
	defer clear(password)
	if err = o.store.PutVaultSecret(ctx, caller, state.VaultSecret{ID: c.password(), SourceID: c.source(), RepositoryID: c.repository(), Purpose: "restic-password"}, 0, password); err != nil {
		return state.VaultReference{}, err
	}
	return state.VaultReference{ID: c.password(), Version: 1}, nil
}

// prepared reports a complete, readable plan bundle.
func (o *computerSetupOwner) prepared(name string) bool {
	_, reason := readAgentPlan(*o.cfg.AgentPlans, name)
	return reason == ""
}

// saved lists the names of all saved setups.
func (o *computerSetupOwner) saved() ([]string, error) {
	entries, err := os.ReadDir(o.directory())
	if err != nil && !os.IsNotExist(err) {
		return nil, errors.New("computer setups unreadable")
	}
	var out []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".json"); ok && !strings.HasPrefix(name, ".") {
			out = append(out, name)
		}
	}
	return out, nil
}

// status lists all saved setups. One without a running step and without a plan
// was interrupted.
func (o *computerSetupOwner) status() ([]ComputerStatus, error) {
	names, err := o.saved()
	if err != nil {
		return nil, err
	}
	var out []ComputerStatus
	for _, name := range names {
		c, err := o.read(name)
		if err != nil {
			out = append(out, ComputerStatus{Setup: ComputerSetup{Name: name}, Failed: true})
			continue
		}
		o.mu.Lock()
		st, known := o.last[name]
		o.mu.Unlock()
		if !known {
			st = ComputerStatus{Setup: c, Step: ComputerRegister, Failed: true}
		}
		if !st.Running && o.prepared(name) {
			st = ComputerStatus{Setup: c, Step: ComputerPrepared, Rescued: o.rescued(name)}
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Setup.Name < out[j].Setup.Name })
	return out, nil
}

// invite issues the first certificate for the key of the saved request and a
// single-use token for exactly this certificate. Name, role and rights come
// from the setup, never from the request. An invitation that can still be used
// is not doubled; after its ten minutes a new one may be created. A connected
// computer is refused.
func (o *computerSetupOwner) invite(ctx context.Context, caller state.VaultCaller, name string, now time.Time) (chain []byte, token string, err error) {
	if !caller.Principal.Allows(access.ManageIdentities, access.Scope{}) {
		return nil, "", errors.New("computer setup requires an administrator")
	}
	if o.issuer == nil || o.roots == nil {
		return nil, "", errors.New("client certificates cannot be issued here")
	}
	c, err := o.read(name)
	if err != nil {
		return nil, "", err
	}
	if !o.prepared(name) {
		return nil, "", errors.New("setup is not finished")
	}
	request, err := agentsetup.DecodeRequest(c.Request)
	if err != nil {
		return nil, "", err
	}
	key, err := request.PublicKey()
	if err != nil {
		return nil, "", err
	}
	if chain, err = o.issuer.IssueAgent(key, now); err != nil {
		return nil, "", err
	}
	cert, err := access.VerifyAgentPEM(chain, o.roots, now)
	if err != nil {
		return nil, "", errors.New("issued certificate rejected")
	}
	principal := access.Principal{ID: c.agent(), Role: access.Agent, SourceIDs: []string{c.source()}, RepositoryIDs: []string{c.repository()}}
	if token, err = o.store.InviteIdentity(ctx, principal, cert, now); err != nil {
		if ids, listErr := o.store.ListIdentities(ctx, caller); listErr == nil {
			for _, m := range ids {
				if m.ID == principal.ID && m.State == "pending" {
					return nil, "", errInvitationOpen
				}
			}
		}
		return nil, "", errComputerConnected
	}
	return chain, token, nil
}
