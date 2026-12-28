package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ur-backupos/internal/agentbinding"
	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/objectrepo"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restgateway"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// AgentPlans is the private directory of plan bundles. Each bundle carries one
// computer's backup into the pool and the restore of the same plan. Bundles
// are read at start only (docs/architecture/2026-12-27-pool-plan-takeover.md).
type AgentPlans struct {
	// Directory holds one directory per plan, named like the plan.
	Directory string `json:"directory"`
	// RuntimeDirectory holds "completion" and the private program copies.
	RuntimeDirectory string `json:"runtime_directory"`
	// ProgramDirectory holds restic and urbackupos-source-exec of this release.
	ProgramDirectory string `json:"program_directory"`
	VaultIdentity    string `json:"vault_identity"`
	// Setup enables setting up computers in the console.
	Setup *PoolSetup `json:"setup,omitempty"`
}

const (
	// maxAgentPlans is the child limit of the job router.
	maxAgentPlans   = 8
	planBundleKind  = "agent-plan-v1"
	planBundleFile  = "plan.json"
	planAsidePrefix = ".incomplete-"

	planBackups  = 2 // computers backing up at the same time
	planRestores = 1 // restores next to them
	planPoll     = 500 * time.Millisecond
	planLease    = 30 * time.Second
	planMaxRun   = 24 * time.Hour
	planVerify   = time.Hour
	planRecovery = 5 * time.Minute // all plans together at the start, then each slow plan
	// planPresence is far above the poll interval of a set-up computer.
	planPresence = 5 * time.Minute
)

// planRecord is the content of one bundle: identifiers, digests, the storage
// address and vault references, never a key.
type planRecord struct {
	Format             int                  `json:"format"`
	PolicyID           string               `json:"policy_id"`
	SourceID           string               `json:"source_id"`
	RepositoryID       string               `json:"repository_id"`
	AgentID            string               `json:"agent_id"`
	SourcePath         string               `json:"source_path"`
	Endpoint           string               `json:"endpoint"`
	CACertPath         string               `json:"ca_cert_path"`
	Bucket             string               `json:"bucket"`
	Prefix             string               `json:"prefix"`
	Password           state.VaultReference `json:"password"`
	AccessKey          state.VaultReference `json:"access_key"`
	SecretKey          state.VaultReference `json:"secret_key"`
	NativeRepositoryID string               `json:"native_repository_id"`
	NativeConfigSHA256 string               `json:"native_config_sha256"`
	LauncherSHA256     string               `json:"launcher_sha256"`
	// ServiceOwner: restored files belong to the service user. Plans from
	// before keep a launcher that does not know it and stay without.
	ServiceOwner bool `json:"service_owner,omitempty"`
}

func (r planRecord) binding() native.Binding {
	return native.Binding{PolicyID: r.PolicyID, SourceID: r.SourceID, RepositoryID: r.RepositoryID, NativeRepositoryID: r.NativeRepositoryID, NativeConfigSHA256: r.NativeConfigSHA256, SourcePath: r.SourcePath, RepositoryKind: "s3", CACertPath: r.CACertPath, Endpoint: r.Endpoint, Bucket: r.Bucket, Prefix: r.Prefix, Password: r.Password, S3AccessKey: &r.AccessKey, S3SecretKey: &r.SecretKey, ServiceOwner: r.ServiceOwner}
}

func restoreDestinationID(policy string) string { return "restore-" + policy }

type planPaths struct{ base string }

func (p planPaths) at(name string) string { return filepath.Join(p.base, name) }
func (p planPaths) bundle() string        { return p.at("plan") }
func (p planPaths) registry() string      { return p.at("registry") }
func (p planPaths) destinations() string  { return p.at("restore-registry") }
func (p planPaths) runtime() string       { return p.at("restore-runtime") }
func (p planPaths) scratch() string       { return p.at("restore-scratch") }
func (p planPaths) rebuild() string       { return p.at("restore-rebuild") }
func (p planPaths) target() string        { return p.at("restore-target") }

func (c AgentPlans) plan(policy string) planPaths {
	return planPaths{filepath.Join(c.Directory, policy)}
}
func (c AgentPlans) completion() string { return filepath.Join(c.RuntimeDirectory, "completion") }
func (c AgentPlans) tool(name, digest string) string {
	return filepath.Join(c.RuntimeDirectory, "tools", name+"-"+digest)
}
func (c AgentPlans) engine() string { return c.tool("restic", nativeexec.ResticLinuxAMD64Digest) }

// programs are the engine and the launcher that restores of the plan run with:
// those its runtime names. The plan names the launcher of its setup; without a
// runtime a new one is created with that one and the current engine.
func (c AgentPlans) programs(r planRecord) native.RuntimePrograms {
	if p, err := native.ReadRuntimePrograms(c.plan(r.PolicyID).runtime()); err == nil {
		return p
	}
	return native.RuntimePrograms{Engine: nativeexec.ResticLinuxAMD64Digest, Launcher: r.LauncherSHA256}
}

const (
	engineProgram   = "restic"
	launcherProgram = "urbackupos-source-exec"
)

func validateAgentPlans(cfg Config) error {
	c := cfg.AgentPlans
	if c == nil {
		return nil
	}
	if !cfg.ManagedIdentities || cfg.StateDir == "" || cfg.AgentDispatch != nil || cfg.AgentCompletion != nil || cfg.LocalJobs != nil {
		return errors.New("agent plans require managed state and exclude separate job sections")
	}
	for _, p := range []string{c.Directory, c.RuntimeDirectory, c.ProgramDirectory, c.VaultIdentity} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return errors.New("agent plans require absolute private paths")
		}
	}
	if s := c.Setup; s != nil && (!filepath.IsAbs(s.SpoolDirectory) || filepath.Clean(s.SpoolDirectory) != s.SpoolDirectory || !filepath.IsAbs(s.RecoveryRecipient) || filepath.Clean(s.RecoveryRecipient) != s.RecoveryRecipient || !filepath.IsAbs(s.CACertPath) || filepath.Clean(s.CACertPath) != s.CACertPath || !strings.HasPrefix(s.Endpoint, "https://")) {
		return errors.New("computer setup requires private paths and a TLS endpoint")
	}
	return nil
}

// InitializeAgentPlans creates the empty directories once.
func InitializeAgentPlans(c AgentPlans) error {
	for _, p := range []string{c.Directory, c.RuntimeDirectory, c.completion(), filepath.Join(c.completion(), "tmp"), filepath.Join(c.RuntimeDirectory, "tools")} {
		if err := os.Mkdir(p, 0o700); err != nil {
			return errors.New("agent plan directory exists or cannot be created")
		}
	}
	return privatefs.SyncDirectory(filepath.Dir(c.Directory))
}

// installTool keeps a private copy of a release program under its digest. The
// native owners accept only their own files, and a bundle pins the launcher
// digest: the copy keeps an older plan usable after an update.
func (c AgentPlans) installTool(program, name, digest string) error {
	return nativeexec.InstallCopy(filepath.Join(c.ProgramDirectory, program), c.tool(name, digest), digest)
}

func (c AgentPlans) launcherDigest() (string, error) {
	f, err := os.Open(filepath.Join(c.ProgramDirectory, launcherProgram))
	if err != nil {
		return "", errors.New("release program unavailable")
	}
	defer f.Close()
	sum := sha256.New()
	if n, err := io.Copy(sum, io.LimitReader(f, nativeexec.MaxProgramBytes+1)); err != nil || n > nativeexec.MaxProgramBytes {
		return "", errors.New("release program unavailable")
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// profile is the server configuration of exactly one plan. Every check of the
// separately configured sections applies to it unchanged.
func (c AgentPlans) profile(cfg Config, r planRecord) Config {
	paths, programs := c.plan(r.PolicyID), c.programs(r)
	restore := r.binding()
	restore.RestoreOnly = true
	cfg.AgentPlans = nil
	cfg.AgentDispatch = c.dispatch(paths.registry())
	cfg.AgentCompletion = c.completionJobs([]native.Binding{r.binding()})
	cfg.LocalJobs = &LocalJobs{
		Binary: c.tool("restic", programs.Engine), RuntimeDirectory: paths.runtime(), VaultIdentity: c.VaultIdentity, Bindings: []native.Binding{restore},
		SourceProcess: &native.SourceProcessConfig{Binary: c.tool(launcherProgram, programs.Launcher), SHA256: programs.Launcher, ScratchDirectory: paths.scratch(), MaximumMillis: planMaxRun.Milliseconds()},
		Workers:       planBackups + planRestores, OperationMillis: planMaxRun.Milliseconds(), LeaseMillis: planLease.Milliseconds(), RecoveryMillis: planRecovery.Milliseconds(),
		Restores: &LocalRestores{Automatic: true, LiteralV2: true, Destinations: []LocalRestoreDestination{{Registry: paths.destinations(), DestinationID: restoreDestinationID(r.PolicyID), PolicyID: r.PolicyID}}},
	}
	return cfg
}

func (c AgentPlans) dispatch(registry string) *AgentDispatch {
	return &AgentDispatch{RegistryDirectory: registry, Workers: planBackups, PollMillis: planPoll.Milliseconds(), LeaseMillis: planLease.Milliseconds(), MaxRunMillis: planMaxRun.Milliseconds(), VaultIdentity: c.VaultIdentity}
}

func (c AgentPlans) completionJobs(bindings []native.Binding) *AgentCompletionJobs {
	return &AgentCompletionJobs{Binary: c.engine(), RuntimeDirectory: c.completion(), VaultIdentity: c.VaultIdentity, Bindings: bindings, PollMillis: planPoll.Milliseconds(), OperationMillis: planVerify.Milliseconds(), LeaseMillis: planLease.Milliseconds()}
}

// PlanReason names why a plan is blocked. It carries no path and no detail.
type PlanReason string

const (
	PlanIncomplete PlanReason = "incomplete" // setup was interrupted
	PlanDamaged    PlanReason = "damaged"    // bundle unreadable or changed
	PlanMismatch   PlanReason = "mismatch"   // contradicts the stored plan or another bundle
	PlanUnusable   PlanReason = "unusable"   // keys, programs or restore runtime rejected
	PlanDirectory  PlanReason = "directory"  // the restore directory is another one
	PlanTooMany    PlanReason = "too-many"
	PlanUnreadable PlanReason = "unreadable" // the plan directory itself
	PlanSlow       PlanReason = "slow"       // startup check out of time, will be repeated
	PlanTooSlow    PlanReason = "too-slow"   // out of time in every check of this start
)

// planRetries are the pauses before a slow plan is checked again.
var planRetries = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

// BlockedPlan is one plan that does not run. ID is empty when the whole
// directory is affected.
type BlockedPlan struct {
	ID     string
	Reason PlanReason
}

type planAdapter interface {
	ownedJobAdapter
	jobs.ScopedAdapter
}

type loadedPlan struct {
	record       planRecord
	registry     *agentbinding.Registry
	destinations []restorebinding.Binding
	repository   *objectrepo.Repository
	restore      planAdapter
}

func (p *loadedPlan) close() {
	if p.repository != nil {
		p.repository.Close()
	}
	if p.restore != nil {
		_ = p.restore.Close()
	}
}

// planOpener opens the native owners. Tests replace it, because the engine and
// the launcher exist only on a prepared host.
type planOpener struct {
	tools      func(AgentPlans, planRecord) error
	restore    func(native.Config) (planAdapter, error)
	completion func(Config, *state.Store, *auditnet.Client) (*agentCompletionService, error)
}

var nativePlanOpener = planOpener{
	tools: func(c AgentPlans, r planRecord) error {
		// An engine of the release before is no longer part of this one; its
		// private copy has to be there already.
		programs := c.programs(r)
		return errors.Join(c.installTool(engineProgram, "restic", nativeexec.ResticLinuxAMD64Digest), c.installTool(engineProgram, "restic", programs.Engine), c.installTool(launcherProgram, launcherProgram, programs.Launcher))
	},
	restore: func(c native.Config) (planAdapter, error) { return native.Open(context.Background(), c) },
	completion: func(cfg Config, store *state.Store, witness *auditnet.Client) (*agentCompletionService, error) {
		return newAgentCompletion(cfg, store, witness, false)
	},
}

// planServices are the job owners built from all usable bundles.
type planServices struct {
	records    []planRecord
	blocked    []BlockedPlan
	jobs       *localJobService
	router     *jobs.Router
	completion *agentCompletionService
	dispatch   *agentDispatchService
	gateway    *restgateway.Gateway
	objects    []*objectrepo.Repository
	restores   []planAdapter // like records
}

// openAgentPlans never fails: a fault blocks its plan and stays visible, the
// console starts in any case.
func openAgentPlans(cfg Config, store *state.Store, witness *auditnet.Client, open planOpener) *planServices {
	out := &planServices{}
	c := *cfg.AgentPlans
	records, blocked := readAgentPlans(c)
	out.blocked = blocked
	var plans []*loadedPlan
	for _, r := range records {
		p, reason := openAgentPlan(cfg, r, store, witness, open)
		if reason != "" {
			out.blocked = append(out.blocked, BlockedPlan{r.PolicyID, reason})
			continue
		}
		plans = append(plans, p)
	}
	if len(plans) > 0 && out.assemble(cfg, store, witness, open, plans) != nil {
		// Each plan qualified alone, so the fault lies in what they share.
		for _, p := range plans {
			out.blocked = append(out.blocked, BlockedPlan{p.record.PolicyID, PlanUnusable})
		}
		out.records = nil
	}
	sort.Slice(out.blocked, func(i, j int) bool { return out.blocked[i].ID < out.blocked[j].ID })
	return out
}

// agentPlanNames lists the plan directories, complete or not.
func agentPlanNames(c AgentPlans) ([]string, error) {
	info, err := os.Lstat(c.Directory)
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return nil, errors.New("agent plan directory unavailable")
	}
	entries, err := os.ReadDir(c.Directory)
	if err != nil || len(entries) > 256 {
		return nil, errors.New("agent plan directory unavailable")
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), planAsidePrefix) {
			continue
		}
		if !e.IsDir() || !identifiers.Valid(e.Name()) {
			return nil, errors.New("agent plan directory holds a foreign entry")
		}
		names = append(names, e.Name())
	}
	return names, nil
}

func readAgentPlans(c AgentPlans) (records []planRecord, blocked []BlockedPlan) {
	names, err := agentPlanNames(c)
	if err != nil {
		return nil, []BlockedPlan{{"", PlanUnreadable}}
	}
	if len(names) > maxAgentPlans {
		for _, name := range names {
			blocked = append(blocked, BlockedPlan{name, PlanTooMany})
		}
		return nil, blocked
	}
	used := map[string]int{}
	keys := func(r planRecord) []string {
		return []string{"source:" + r.SourceID, "repository:" + r.RepositoryID, "agent:" + r.AgentID, "bucket:" + r.Endpoint + "/" + r.Bucket}
	}
	for _, name := range names {
		r, reason := readAgentPlan(c, name)
		if reason != "" {
			blocked = append(blocked, BlockedPlan{name, reason})
			continue
		}
		records = append(records, r)
		for _, key := range keys(r) {
			used[key]++
		}
	}
	// Two plans that claim the same object: neither is known to be the right one.
	kept := records[:0]
	for _, r := range records {
		conflict := false
		for _, key := range keys(r) {
			conflict = conflict || used[key] > 1
		}
		if conflict {
			blocked = append(blocked, BlockedPlan{r.PolicyID, PlanMismatch})
			continue
		}
		kept = append(kept, r)
	}
	return kept, blocked
}

func readAgentPlan(c AgentPlans, name string) (planRecord, PlanReason) {
	paths := c.plan(name)
	if _, err := os.Lstat(filepath.Join(paths.bundle(), ".complete")); os.IsNotExist(err) {
		return planRecord{}, PlanIncomplete
	}
	files, err := privatefs.ReadBundle(paths.bundle(), planBundleKind, []string{planBundleFile})
	var r planRecord
	if err != nil || strictjson.Decode(files[planBundleFile], &r) != nil || r.Format != 1 || r.PolicyID != name || !validPlanDigest(r.LauncherSHA256) {
		return planRecord{}, PlanDamaged
	}
	return r, ""
}

func validPlanDigest(value string) bool {
	data, err := hex.DecodeString(value)
	return err == nil && len(data) == sha256.Size && hex.EncodeToString(data) == value
}

// matchesPlan compares the registration with the bundle next to it.
func matchesPlan(registry *agentbinding.Registry, r planRecord) bool {
	b, err := registry.Lookup(r.AgentID, r.PolicyID)
	return err == nil && len(registry.Policies()) == 1 && b.SourceID() == r.SourceID && b.RepositoryID() == r.RepositoryID && b.SecretID() == r.Password.ID && b.SecretVersion() == r.Password.Version && b.NativeRepositoryID() == r.NativeRepositoryID && b.NativeConfigSHA256() == r.NativeConfigSHA256
}

func openAgentPlan(cfg Config, r planRecord, store *state.Store, witness *auditnet.Client, open planOpener) (plan *loadedPlan, reason PlanReason) {
	c := *cfg.AgentPlans
	own := c.profile(cfg, r)
	p := &loadedPlan{record: r}
	defer func() {
		if reason != "" {
			p.close()
		}
	}()
	var err error
	if p.registry, err = agentbinding.Open(own.AgentDispatch.RegistryDirectory); err != nil {
		return nil, PlanDamaged
	}
	if !matchesPlan(p.registry, r) || !storedPolicy(store, r) {
		return nil, PlanMismatch
	}
	if _, err := os.Lstat(c.plan(r.PolicyID).rebuild()); !os.IsNotExist(err) {
		return nil, PlanUnusable // creating the restore directories anew was interrupted
	}
	// A record prepared for a newer engine is put in place before the runtime
	// opens. If that fails the old one still counts, and the plan keeps running.
	_ = native.TakeSuccessor(c.plan(r.PolicyID).runtime())
	own = c.profile(cfg, r)
	if open.tools(c, r) != nil {
		return nil, PlanUnusable
	}
	if validateAgentDispatchProfile(own) != nil || protectAgentCompletion(own, *own.AgentCompletion, store, witness) != nil {
		return nil, PlanUnusable
	}
	if native.CheckAgentCompletion(context.Background(), completionConfig(*own.AgentCompletion, store)) != nil {
		return nil, PlanUnusable
	}
	restore, err := localJobsNativeConfig(own, store, witness, nil, false, false)
	if errors.Is(err, restorebinding.ErrRoot) {
		return nil, PlanDirectory
	}
	if err != nil {
		return nil, PlanUnusable
	}
	p.destinations = restore.RestoreDestinations
	if finishAbandoned(context.Background(), store, restore, r.PolicyID) != nil {
		return nil, PlanUnusable
	}
	if p.repository, err = native.OpenAgentRepository(context.Background(), store, c.VaultIdentity, r.binding()); err != nil {
		return nil, PlanUnusable
	}
	if p.restore, err = open.restore(restore); err != nil {
		p.restore = nil
		return nil, PlanUnusable
	}
	return p, ""
}

func storedPolicy(store *state.Store, r planRecord) bool {
	snapshot, err := store.Snapshot(context.Background())
	if err != nil {
		return false
	}
	for _, p := range snapshot.Policies {
		if p.ID == r.PolicyID {
			return p.SourceID == r.SourceID && p.TargetID == r.RepositoryID
		}
	}
	return false
}

func (out *planServices) assemble(cfg Config, store *state.Store, witness *auditnet.Client, open planOpener, plans []*loadedPlan) (err error) {
	defer func() {
		if err != nil {
			if out.completion != nil {
				_ = out.completion.Close()
			}
			if out.gateway != nil {
				out.gateway.Close()
			}
			for _, p := range plans {
				p.close()
			}
			*out = planServices{blocked: out.blocked}
		}
	}()
	c := *cfg.AgentPlans
	var bindings []native.Binding
	var registries []*agentbinding.Registry
	var backends []restgateway.Backend
	var adapters []jobs.Adapter
	var owned []ownedJobAdapter
	service := &localJobService{restoreAutomatic: true, restoreLiteralV2: true}
	for _, p := range plans {
		bindings = append(bindings, p.record.binding())
		registries = append(registries, p.registry)
		backends = append(backends, restgateway.Backend{Binding: restgateway.Binding{SourceID: p.record.SourceID, RepositoryID: p.record.RepositoryID}, Handler: p.repository.Handler(objectrepo.Append)})
		p.repository.Full = func() { out.dispatch.limitReached(p.record.PolicyID) }
		adapters = append(adapters, p.restore)
		owned = append(owned, p.restore)
		service.restoreDestinations = append(service.restoreDestinations, p.destinations...)
	}
	router, err := jobs.NewRouter(adapters...)
	if err != nil {
		return err
	}
	for _, b := range out.blocked {
		// The agent, not this router, runs the backups of a blocked plan. An
		// unfinished restore of it still stops all jobs.
		if b.ID != "" {
			router.AgentPolicies(b.ID)
		}
	}
	router.RetrySlow(planRetries...)
	registry, err := agentbinding.Merge(registries...)
	if err != nil {
		return err
	}
	shared := cfg
	shared.AgentPlans = nil
	shared.AgentCompletion = c.completionJobs(bindings)
	shared.AgentDispatch = c.dispatch(c.plan(plans[0].record.PolicyID).registry())
	if out.completion, err = open.completion(shared, store, witness); err != nil {
		return err
	}
	if out.gateway, err = restgateway.NewBackends(backends); err != nil {
		return err
	}
	if out.dispatch, err = newAgentDispatchFrom(shared, store, registry); err != nil {
		return err
	}
	out.dispatch.presence = planPresence
	out.router, out.dispatch.held, out.completion.held = router, router.Held, router.Held
	out.dispatch.interrupts, out.gateway.Admit, out.completion.shutOut = true, out.dispatch.admit, out.dispatch.shutOut
	out.completion.closeAccess = out.dispatch.closeAccess
	limits := c.profile(cfg, plans[0].record).LocalJobs
	service.adapter = newRoutedJobAdapter(router, owned...)
	service.runner = &jobs.Runner{Store: store, Adapter: router, Workers: limits.Workers, OperationTimeout: time.Duration(limits.OperationMillis) * time.Millisecond, LeaseDuration: time.Duration(limits.LeaseMillis) * time.Millisecond, RecoveryTimeout: time.Duration(limits.RecoveryMillis) * time.Millisecond}
	out.jobs = service
	for _, p := range plans {
		out.records = append(out.records, p.record)
		out.objects = append(out.objects, p.repository)
		out.restores = append(out.restores, p.restore)
	}
	return nil
}

// AgentPlan is a prepared source: bucket, keys and repository already exist.
type AgentPlan struct {
	PolicyID, AgentID, AgentRecipient      string
	SourcePath                             string
	Endpoint, CACertPath, Bucket, Prefix   string
	Password, AccessKey, SecretKey         state.VaultReference
	NativeRepositoryID, NativeConfigSHA256 string
}

// createAgentPlan writes one bundle; plan/ is published last and makes it
// complete. Leftovers of an interrupted attempt never ran, so they are moved
// aside, not reused and not deleted.
func createAgentPlan(ctx context.Context, cfg Config, store *state.Store, witness *auditnet.Client, v AgentPlan, initialize func(context.Context, native.Config) error, tools func(AgentPlans, planRecord) error) error {
	c := *cfg.AgentPlans
	r := planRecord{Format: 1, PolicyID: v.PolicyID, AgentID: v.AgentID, SourcePath: v.SourcePath, Endpoint: v.Endpoint, CACertPath: v.CACertPath, Bucket: v.Bucket, Prefix: v.Prefix, Password: v.Password, AccessKey: v.AccessKey, SecretKey: v.SecretKey, NativeRepositoryID: v.NativeRepositoryID, NativeConfigSHA256: v.NativeConfigSHA256}
	if !identifiers.Valid(v.PolicyID) || !identifiers.Valid(restoreDestinationID(v.PolicyID)) {
		return errors.New("plan name not usable")
	}
	snapshot, err := store.Snapshot(ctx)
	if err != nil {
		return errors.New("stored plans unavailable")
	}
	for _, p := range snapshot.Policies {
		if p.ID == v.PolicyID {
			r.SourceID, r.RepositoryID = p.SourceID, p.TargetID
		}
	}
	if r.SourceID == "" {
		return errors.New("plan is not registered")
	}
	names, err := agentPlanNames(c)
	if err != nil {
		return err
	}
	others := 0
	for _, name := range names {
		if name != v.PolicyID {
			others++
			if o, reason := readAgentPlan(c, name); reason == "" && (o.SourceID == r.SourceID || o.RepositoryID == r.RepositoryID || o.AgentID == r.AgentID || o.Endpoint == r.Endpoint && o.Bucket == r.Bucket) {
				return errors.New("computer or target already belongs to another plan")
			}
		}
	}
	if others >= maxAgentPlans {
		return errors.New("all plan places are in use")
	}
	paths := c.plan(v.PolicyID)
	if contains(names, v.PolicyID) {
		if _, reason := readAgentPlan(c, v.PolicyID); reason != PlanIncomplete {
			return errors.New("plan is already set up")
		}
		aside := filepath.Join(c.Directory, planAsidePrefix+v.PolicyID+"-"+time.Now().UTC().Format("20060102T150405.000000000"))
		if os.Rename(paths.base, aside) != nil || privatefs.SyncDirectory(c.Directory) != nil {
			return errors.New("interrupted setup not moved aside")
		}
	}
	r.ServiceOwner = true
	if r.LauncherSHA256, err = c.launcherDigest(); err != nil {
		return err
	}
	if err = tools(c, r); err != nil {
		return err
	}
	for _, p := range []string{paths.base, paths.target()} {
		if os.Mkdir(p, 0o700) != nil {
			return errors.New("plan directory not created")
		}
	}
	if agentbinding.Initialize(paths.registry(), []agentbinding.Registration{{AgentID: r.AgentID, PolicyID: r.PolicyID, SourceID: r.SourceID, RepositoryID: r.RepositoryID, SecretID: r.Password.ID, SecretVersion: r.Password.Version, Recipient: v.AgentRecipient, NativeRepositoryID: r.NativeRepositoryID, NativeConfigSHA256: r.NativeConfigSHA256}}) != nil {
		return errors.New("agent registration rejected")
	}
	if err = c.createRestoreDirectories(ctx, cfg, store, witness, r, initialize); err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if privatefs.CreateBundle(paths.bundle(), planBundleKind, map[string][]byte{planBundleFile: data}) != nil {
		return errors.New("plan bundle not confirmed")
	}
	return errors.Join(privatefs.SyncDirectory(paths.base), privatefs.SyncDirectory(c.Directory))
}

// createRestoreDirectories creates the destination profile, the runtime and the
// scratch directory of one plan. The empty target directory exists already; the
// profile pins that very directory.
func (c AgentPlans) createRestoreDirectories(ctx context.Context, cfg Config, store *state.Store, witness *auditnet.Client, r planRecord, initialize func(context.Context, native.Config) error) error {
	paths, own := c.plan(r.PolicyID), c.profile(cfg, r)
	protected := []string{store.Directory(), c.VaultIdentity, c.RuntimeDirectory, cfg.KeyFile, paths.registry(), paths.runtime(), paths.scratch()}
	if restorebinding.Initialize(paths.destinations(), []restorebinding.Registration{{ID: restoreDestinationID(r.PolicyID), PolicyID: r.PolicyID, SourceID: r.SourceID, RepositoryID: r.RepositoryID, Root: paths.target()}}, protected) != nil {
		return errors.New("restore destination rejected")
	}
	if native.CheckAgentCompletion(ctx, completionConfig(*own.AgentCompletion, store)) != nil {
		return errors.New("storage or vault references rejected")
	}
	restore, err := localJobsNativeConfig(own, store, witness, nil, false, true)
	if err != nil {
		return errors.New("restore profile rejected")
	}
	if initialize(ctx, restore) != nil {
		return errors.New("restore runtime not created")
	}
	if validateAgentDispatchProfile(own) != nil {
		return errors.New("agent registration rejected")
	}
	return nil
}

func initializeNativePlan(ctx context.Context, c native.Config) error {
	adapter, err := native.Initialize(ctx, c)
	if err != nil {
		return err
	}
	return adapter.Close()
}
