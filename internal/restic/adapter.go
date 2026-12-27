package restic

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

// Adapter is a trusted local Linux executor. It is not an agent wire protocol
// and is not automatically registered as a qualified product backend.
type Adapter struct {
	config                Config
	manifest              runtimeManifest
	engine                *engine
	source                *sourceProcess
	uncertain             map[string]bool
	completedRestores     map[string]restoreEvidence
	rejectedRestores      map[string]restoreRejectionEvidence
	root                  *os.Root
	guard                 *os.File
	bindings              map[string]Binding
	s3Owner               map[string]*s3Credentials
	ownerPasswords        map[string][]byte
	ctx                   context.Context
	cancel                context.CancelFunc
	mu                    sync.Mutex
	catalogMu             sync.Mutex
	authenticatedCatalogs map[string]catalogResultRecord
	closed, recovered     bool
	calls                 sync.WaitGroup
	active                map[string]bool
	closeDone             chan struct{}
	closeError            error
}

func Initialize(ctx context.Context, c Config) (*Adapter, error) { return openAdapter(ctx, c, true) }
func Open(ctx context.Context, c Config) (*Adapter, error)       { return openAdapter(ctx, c, false) }
func openAdapter(ctx context.Context, c Config, create bool) (*Adapter, error) {
	if !platformSupported() {
		return nil, ErrUnavailable
	}
	manifest, err := validateConfig(ctx, c, create)
	if err != nil {
		return nil, err
	}
	e, err := openEngine(c.Binary, c.RuntimeDirectory, nil)
	if err != nil {
		return nil, err
	}
	root, guard, err := openRuntime(c, manifest, create)
	if err != nil {
		e.binary.Close()
		return nil, err
	}
	c.Bindings = append([]Binding(nil), manifest.Bindings...)
	c.RestoreDestinations = append([]restorebinding.Binding(nil), c.RestoreDestinations...)
	c.SourceProcess = manifest.SourceProcess
	source, err := openSourceProcess(c, create)
	if err != nil {
		e.binary.Close()
		guard.Close()
		root.Close()
		return nil, err
	}
	e.guard = guard
	lifetime, cancel := context.WithCancel(context.Background())
	a := &Adapter{config: c, manifest: manifest, engine: e, root: root, guard: guard, bindings: map[string]Binding{}, s3Owner: map[string]*s3Credentials{}, ownerPasswords: map[string][]byte{}, ctx: lifetime, cancel: cancel, active: map[string]bool{}, uncertain: map[string]bool{}, source: source, closeDone: make(chan struct{})}
	for _, b := range manifest.Bindings {
		a.bindings[b.PolicyID] = b
	}
	for _, b := range manifest.Bindings {
		// The repository password resolves once for the owner lifetime: the
		// startup inventory of a network repository opens it with the engine.
		var password []byte
		if err := c.Store.UseOwnerSecret(context.Background(), b.Password, c.VaultIdentity, func(reader io.Reader) error {
			value, e := io.ReadAll(io.LimitReader(reader, 1025))
			if e != nil {
				return ErrUnavailable
			}
			if len(value) < 1 || len(value) > 1024 || bytes.ContainsAny(value, "\r\n\x00") {
				return ErrUnavailable
			}
			password = append([]byte(nil), value...)
			return nil
		}); err != nil || len(password) < 1 {
			cancel()
			e.binary.Close()
			guard.Close()
			root.Close()
			return nil, ErrIdentity
		}
		a.ownerPasswords[b.PolicyID] = password
	}
	for _, b := range manifest.Bindings {
		if !s3Repository(b) {
			continue
		}
		// The adapter owner resolves the opaque S3 credentials once for its
		// lifetime: the startup inventory (Recover) reads the native snapshot
		// identity of every bound repository under the owner's authority.
		creds := &s3Credentials{}
		pairs := []struct {
			ref    state.VaultReference
			target *[]byte
		}{{*b.S3AccessKey, &creds.AccessKey}, {*b.S3SecretKey, &creds.SecretKey}}
		for _, pair := range pairs {
			err := c.Store.UseOwnerSecret(context.Background(), pair.ref, c.VaultIdentity, func(reader io.Reader) error {
				value, e := io.ReadAll(io.LimitReader(reader, maxS3CredentialBytes+1))
				if e != nil {
					return ErrUnavailable
				}
				if len(value) < 1 || len(value) > maxS3CredentialBytes || bytes.ContainsAny(value, "\r\n\x00") {
					return ErrUnavailable
				}
				*pair.target = append([]byte(nil), value...)
				return nil
			})
			if err != nil || len(*pair.target) < 1 {
				cancel()
				e.binary.Close()
				guard.Close()
				root.Close()
				return nil, ErrIdentity
			}
		}
		a.s3Owner[b.PolicyID] = creds
	}
	if create {
		for _, b := range manifest.Bindings {
			if !s3Repository(b) || b.S3ObjectLock == nil {
				continue
			}
			// The adapter owner provisions the per-source bucket with the
			// contracted object lock (REQ-RET-001, SEC-013): the adapter
			// identity carries the maintenance authority for bucket creation
			// (Nutzerentscheidung 15.11.). Fail-closed: a missing provision or
			// a protection mismatch aborts the initialization instead of
			// silently skipping the qualified protection.
			creds := a.s3Owner[b.PolicyID]
			provisioner, perr := newS3Provisioner(b, creds.AccessKey, creds.SecretKey)
			if perr != nil {
				cancel()
				e.binary.Close()
				guard.Close()
				root.Close()
				return nil, perr
			}
			if perr = provisioner.provision(lifetime, b.Bucket, b.S3ObjectLock); perr != nil {
				cancel()
				e.binary.Close()
				guard.Close()
				root.Close()
				return nil, perr
			}
		}
	}
	return a, nil
}
func (a *Adapter) enter(ctx context.Context) (context.Context, func(), error) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil, nil, ErrUnavailable
	}
	a.calls.Add(1)
	a.mu.Unlock()
	operation, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(a.ctx, cancel)
	return operation, func() { stop(); cancel(); a.calls.Done() }, nil
}
func (a *Adapter) Close() error {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		a.cancel()
		go func() {
			a.calls.Wait()
			for _, creds := range a.s3Owner {
				clear(creds.AccessKey)
				clear(creds.SecretKey)
			}
			for _, password := range a.ownerPasswords {
				clear(password)
			}
			a.mu.Lock()
			a.s3Owner = map[string]*s3Credentials{}
			a.ownerPasswords = map[string][]byte{}
			a.mu.Unlock()
			err := errors.Join(a.source.close(), a.engine.binary.Close(), a.guard.Close(), a.root.Close())
			if len(a.uncertain) > 0 {
				err = errors.Join(err, ErrUncertain)
			}
			a.mu.Lock()
			a.closeError = err
			a.mu.Unlock()
			close(a.closeDone)
		}()
	}
	done := a.closeDone
	a.mu.Unlock()
	select {
	case <-done:
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.closeError
	case <-time.After(5 * time.Second):
		return ErrUncertain
	}
}

// Done closes after callbacks joined and owned descriptors were closed, even
// when Close reports uncertainty. It grants no backend commit/quiescence.
func (a *Adapter) Done() <-chan struct{} { return a.closeDone }

func (a *Adapter) binding(ctx context.Context, c state.Claim) (Binding, error) {
	current, err := a.config.Store.InspectClaim(ctx, c, time.Now().UTC())
	if err != nil {
		return Binding{}, ErrUnavailable
	}
	b, ok := a.bindings[current.PolicyID]
	if !ok || b.RestoreOnly || current.Kind != "backup" || current.ArchiveTargetID != "" {
		// A restore-only binding never carries backup authority for its policy,
		// independent of any claim scope: the source is executed elsewhere.
		return Binding{}, ErrUnavailable
	}
	return b, nil
}
func (a *Adapter) withPassword(ctx context.Context, c state.Claim, b Binding, consume func([]byte, *s3Credentials) error) error {
	var startBefore time.Time
	if c.Kind == state.CatalogJob && !c.Reconciling {
		startBefore = c.StartBefore
	}
	return a.withPasswordBefore(ctx, c, b, startBefore, consume)
}
func (a *Adapter) withPasswordBefore(ctx context.Context, c state.Claim, b Binding, startBefore time.Time, consume func([]byte, *s3Credentials) error) error {
	var componentErr error
	err := a.config.Store.UseJobSecret(ctx, c, b.Password, a.config.VaultIdentity, func(reader io.Reader) error {
		password, e := io.ReadAll(io.LimitReader(reader, 1025))
		if e != nil {
			componentErr = ErrUnavailable
			return componentErr
		}
		defer clear(password)
		if len(password) < 1 || len(password) > 1024 || bytes.ContainsAny(password, "\r\n\x00") {
			componentErr = ErrUnavailable
			return componentErr
		}
		var creds *s3Credentials
		if s3Repository(b) {
			// The S3 credentials resolve under the held claim, opaque from the
			// vault; they are cleared when this consumer returns (SEC-008).
			creds, e = a.s3VaultCredentials(ctx, c, b)
			if e != nil {
				componentErr = ErrUnavailable
				return componentErr
			}
			defer clear(creds.AccessKey)
			defer clear(creds.SecretKey)
		}
		if e = a.engine.identityBefore(ctx, b, password, creds, startBefore); e != nil {
			componentErr = e
			return e
		}
		componentErr = consume(password, creds)
		return componentErr
	})
	if err == nil {
		return nil
	}
	for _, allowed := range []error{ErrProtocol, ErrEngine, ErrIdentity, ErrUnavailable, ErrStartWindow, ErrUncertain} {
		if errors.Is(componentErr, allowed) {
			return allowed
		}
	}
	return ErrUnavailable
}

// withRecoveryPassword releases the repository password to the local owner for
// the read-only startup inventory of a restore-only binding. It only exists
// before recovery finished and only for an execution without a live claim; it
// grants no start, target or commit authority. The vault audits the release.
func (a *Adapter) withRecoveryPassword(ctx context.Context, c state.Claim, b Binding, consume func([]byte, *s3Credentials) error) error {
	a.mu.Lock()
	recovering := !a.recovered && !a.closed && len(a.active) == 0
	a.mu.Unlock()
	if !recovering || c.Kind != "restore" || c.Token != "" || c.PolicyID != b.PolicyID || !b.RestoreOnly || networkRepository(b) {
		return ErrUnavailable
	}
	var componentErr error
	err := a.config.Store.UseOwnerSecret(ctx, b.Password, a.config.VaultIdentity, func(reader io.Reader) error {
		password, e := io.ReadAll(io.LimitReader(reader, 1025))
		defer clear(password)
		if e != nil || len(password) < 1 || len(password) > 1024 || bytes.ContainsAny(password, "\r\n\x00") {
			componentErr = ErrUnavailable
			return componentErr
		}
		if componentErr = a.engine.identityBefore(ctx, b, password, nil, time.Time{}); componentErr == nil {
			componentErr = consume(password, nil)
		}
		return componentErr
	})
	if err == nil {
		return nil
	}
	for _, allowed := range []error{ErrProtocol, ErrEngine, ErrIdentity, ErrUnavailable, ErrUncertain} {
		if errors.Is(componentErr, allowed) {
			return allowed
		}
	}
	return ErrUnavailable
}

// maxS3CredentialBytes bounds one S3 credential value: the S3 specification
// allows at most 128 characters per access/secret key.
const maxS3CredentialBytes = 128

// s3VaultCredentials resolves the opaque S3 credential pair for the binding
// from the vault under the held claim. Credentials never appear in the
// manifest, the repository address, argv or logs (SEC-008); the caller owns
// the returned values and must clear them after use.
func (a *Adapter) s3VaultCredentials(ctx context.Context, c state.Claim, b Binding) (*s3Credentials, error) {
	if !s3Repository(b) {
		return nil, nil
	}
	creds := &s3Credentials{}
	pairs := []struct {
		ref    state.VaultReference
		target *[]byte
	}{{*b.S3AccessKey, &creds.AccessKey}, {*b.S3SecretKey, &creds.SecretKey}}
	for _, pair := range pairs {
		err := a.config.Store.UseJobSecret(ctx, c, pair.ref, a.config.VaultIdentity, func(reader io.Reader) error {
			value, e := io.ReadAll(io.LimitReader(reader, maxS3CredentialBytes+1))
			if e != nil {
				return ErrUnavailable
			}
			if len(value) < 1 || len(value) > maxS3CredentialBytes || bytes.ContainsAny(value, "\r\n\x00") {
				return ErrUnavailable
			}
			*pair.target = append([]byte(nil), value...)
			return nil
		})
		if err != nil || pair.target == nil || len(*pair.target) < 1 {
			return nil, ErrUnavailable
		}
	}
	return creds, nil
}

func (a *Adapter) Recover(ctx context.Context, inventory []state.Claim) error {
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	a.mu.Lock()
	if a.recovered || len(a.active) > 0 {
		a.mu.Unlock()
		return ErrUncertain
	}
	a.mu.Unlock()
	known := map[string]state.Claim{}
	if len(inventory) > maxOperations {
		return ErrUncertain
	}
	for _, c := range inventory {
		if c.State == "running" || c.State == "reconciling" {
			b, ok := a.bindings[c.PolicyID]
			if ok && b.RestoreOnly && c.Kind != "restore" {
				// A restore-only policy's backup/archive/prune/catalog work is
				// owned and executed by another owner; this runtime neither
				// recovers it nor turns it into an inventory conflict.
				continue
			}
			if !ok || c.Kind != "backup" && (c.Kind != "restore" || !a.config.RestoreTargets) && (c.Kind != state.CatalogJob || !a.catalogProfile()) && (c.Kind != "prune" || !a.pruneProfile()) {
				return ErrUnavailable
			}
		}
		if _, duplicate := known[c.ID]; duplicate {
			return ErrUncertain
		}
		known[c.ID] = c
	}
	entries, err := boundedEntries(filepath.Join(a.config.RuntimeDirectory, "operations"), maxOperations)
	if err != nil {
		return err
	}
	accepted := map[string]map[string]string{}
	for _, b := range a.bindings {
		if verifyConfig(b) != nil {
			return ErrUncertain
		}
		if b.RestoreOnly {
			// This owner writes no backup operations there; a concurrent agent
			// execution's transport lock must not fence the local runtime.
			continue
		}
		if !nativeLocksAbsent(b) {
			return ErrUncertain
		}
		accepted[b.PolicyID] = map[string]string{}
	}
	digests := map[string]map[string]string{}
	for _, b := range a.bindings {
		if b.RestoreOnly {
			continue
		}
		points, e := a.rawDigests(ctx, b)
		if e != nil {
			return e
		}
		digests[b.PolicyID] = points
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ErrUnavailable
		}
		if !entry.IsDir() || !randomID(entry.Name()) {
			return ErrUncertain
		}
		// The protected request declares a policy; try only the finite configured
		// bindings. A malformed/foreign record cannot silently disappear.
		var op *operation
		var binding Binding
		for _, b := range a.bindings {
			if b.RestoreOnly {
				continue
			}
			candidate, e := readOperation(a.config.RuntimeDirectory, b, a.manifest.Instance, entry.Name())
			if e == nil && candidate != nil {
				op = candidate
				binding = b
				break
			}
		}
		if op == nil {
			return ErrUncertain
		}
		c, ok := known[op.Request.JobID]
		deferredBeforeAttempt := op.Result != nil && op.Result.Status == "deferred" && c.State == "queued" && c.ExecutionID == "" && c.Attempt+1 == op.Request.Attempt
		if !ok || c.PolicyID != op.Request.PolicyID || c.Kind != "backup" || (c.Attempt < op.Request.Attempt && !deferredBeforeAttempt) {
			return ErrUncertain
		}
		if op.Result == nil {
			if c.ExecutionID != op.Request.ExecutionID || c.Attempt != op.Request.Attempt || (c.State != "running" && c.State != "reconciling") {
				return ErrUncertain
			}
			continue
		}
		if op.Result.Status == "committed" {
			if c.ExecutionID != op.Request.ExecutionID || c.Attempt != op.Request.Attempt || (c.State != "succeeded" && c.State != "running" && c.State != "reconciling") || (c.Reference != "" && c.Reference != op.Result.SnapshotID) {
				return ErrUncertain
			}
		}
		if op.Result.SnapshotID != "" {
			accepted[binding.PolicyID][op.Result.SnapshotID] = op.Result.SnapshotDigest
		}
	}
	for _, b := range a.bindings {
		if b.RestoreOnly {
			continue
		}
		points := digests[b.PolicyID]
		if len(points) != len(accepted[b.PolicyID]) {
			return ErrUncertain
		}
		for id, digest := range points {
			if accepted[b.PolicyID][id] != digest {
				return ErrUncertain
			}
		}
	}
	rejected, err := a.recoverRestoreRejections(ctx, known)
	if err != nil {
		return err
	}
	completed, err := a.recoverRestoreTargets(ctx, known)
	if err != nil {
		return err
	}
	if err := a.recoverCatalogs(ctx, known); err != nil {
		return err
	}
	a.mu.Lock()
	a.completedRestores = completed
	a.rejectedRestores = rejected
	a.recovered = true
	a.mu.Unlock()
	return nil
}

// rawDigests maps the native snapshot identity to its digest: the local
// snapshot file digest for the local model and the pinned engine's raw JSON
// entry digest for network repositories (read under the owner's authority).
func (a *Adapter) rawDigests(ctx context.Context, b Binding) (map[string]string, error) {
	if s3Repository(b) {
		return a.engine.snapshotsRaw(ctx, b, a.ownerPasswords[b.PolicyID], a.s3Owner[b.PolicyID])
	}
	return rawSnapshots(b)
}

// rawDigestsFor reads the digest source under the held claim's credentials.
func (a *Adapter) rawDigestsFor(ctx context.Context, b Binding, password []byte, creds *s3Credentials) (map[string]string, error) {
	if s3Repository(b) {
		return a.engine.snapshotsRaw(ctx, b, password, creds)
	}
	return rawSnapshots(b)
}

func (a *Adapter) nativeInventory(ctx context.Context, b Binding, password []byte, creds *s3Credentials) ([]Snapshot, error) {
	data, _, err := a.nativeInventoryWithManifests(ctx, b, password, creds)
	return data, err
}

// nativeInventoryWithManifests verifies the whole native inventory and splits
// it: data points as before, plus the attributed launcher manifest snapshots
// of agent executions. Manifests are never points; retention only couples
// them to the data point of the same execution.
func (a *Adapter) nativeInventoryWithManifests(ctx context.Context, b Binding, password []byte, creds *s3Credentials) ([]Snapshot, []Snapshot, error) {
	points, err := a.engine.snapshots(ctx, b, password, creds)
	if err != nil {
		return nil, nil, err
	}
	raw, err := a.rawDigestsFor(ctx, b, password, creds)
	if err != nil || len(raw) != len(points) {
		return nil, nil, ErrUncertain
	}
	data := make([]Snapshot, 0, len(points))
	var manifests []Snapshot
	for _, point := range points {
		if b.RestoreOnly && point.isManifest() {
			// A launcher manifest snapshot is expectation evidence of an
			// agent execution, never a point: it must still be attributed to
			// this instance, policy and source, but it is not adopted.
			instance, policy, _, execution, e := manifestAttribution(point)
			if e != nil || instance != a.manifest.Instance || policy != b.PolicyID || point.Hostname != b.SourceID || raw[point.ID] == "" || !manifestPath(point, execution) {
				return nil, nil, ErrUncertain
			}
			manifests = append(manifests, point)
			continue
		}
		data = append(data, point)
		instance, policy, job, execution, e := executionFromTags(point.Tags)
		if e != nil || instance != a.manifest.Instance || policy != b.PolicyID || point.Hostname != b.SourceID || len(point.Paths) != 1 || point.Paths[0] != b.SourcePath || raw[point.ID] == "" {
			return nil, nil, ErrUncertain
		}
		if b.RestoreOnly {
			// Agent-executed policy: there is no local operation journal. The
			// durable evidence is the succeeded job row of exactly this job and
			// execution, checked against the tags at qualification time; here the
			// tags and the raw snapshot digest must hold for every point.
			if !identifiers.Valid(job) || !randomID(execution) {
				return nil, nil, ErrUncertain
			}
			continue
		}
		op, e := readOperation(a.config.RuntimeDirectory, b, instance, execution)
		if e != nil || op == nil || op.Request.JobID != job || op.Result == nil || op.Result.SnapshotID != point.ID || op.Result.SnapshotDigest != raw[point.ID] {
			return nil, nil, ErrUncertain
		}
	}
	if !nativeLocksAbsent(b) {
		return nil, nil, ErrUncertain
	}
	return data, manifests, nil
}
func (a *Adapter) Inspect(ctx context.Context, c state.Claim) (state.Outcome, error) {
	if c.Kind == state.CatalogJob {
		return a.inspectCatalog(ctx, c)
	}
	if c.Kind == "restore" {
		return a.inspectRestore(ctx, c)
	}
	if c.Kind == "prune" {
		return a.inspectPrune(ctx, c)
	}
	outcome := state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Unknown}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return outcome, err
	}
	defer leave()
	b, err := a.binding(ctx, c)
	if err != nil {
		return outcome, err
	}
	a.mu.Lock()
	ready, busy, fenced := a.recovered, a.active[c.ExecutionID], len(a.uncertain) > 0
	a.mu.Unlock()
	if fenced {
		return outcome, jobs.ErrAdapterFenced
	}
	if !ready || busy {
		return outcome, ErrUncertain
	}
	op, err := readOperation(a.config.RuntimeDirectory, b, a.manifest.Instance, c.ExecutionID)
	if err != nil {
		return outcome, err
	}
	if op != nil && !sameRequest(op.Request, makeRequest(a.manifest.Instance, b, c)) {
		return outcome, ErrUncertain
	}
	err = a.withPassword(ctx, c, b, func(password []byte, creds *s3Credentials) error {
		points, e := a.nativeInventory(ctx, b, password, creds)
		if e != nil {
			return e
		}
		matched := 0
		for _, point := range points {
			_, _, _, execution, _ := executionFromTags(point.Tags)
			if execution == c.ExecutionID {
				matched++
			}
		}
		if op == nil {
			if matched != 0 {
				return ErrUncertain
			}
			outcome.Status = state.Absent
			outcome.Quiescent = true
			outcome.NotStarted = true
			return nil
		}
		if op.Result == nil {
			if matched != 0 {
				return ErrUncertain
			}
			result := resultRecord{Format: 1, RequestDigest: objectDigest(op.Request), Status: "absent", Exit: -1, Started: true}
			if e = writeResult(a.config.RuntimeDirectory, op.Request, result); e != nil {
				return e
			}
			outcome.Status = state.Absent
			outcome.Quiescent = true
			return nil
		}
		switch op.Result.Status {
		case "committed":
			if matched != 1 {
				return ErrUncertain
			}
			outcome.Status = state.Committed
			outcome.Reference = op.Result.SnapshotID
		case "failed", "deferred", "absent":
			outcome.Status = state.Absent
			outcome.NotStarted = op.Result.Status == "deferred"
		default:
			return ErrUncertain
		}
		outcome.Quiescent = true
		return nil
	})
	return outcome, err
}
func (a *Adapter) Execute(ctx context.Context, c state.Claim) error {
	if c.Kind == state.CatalogJob {
		return a.executeCatalog(ctx, c)
	}
	if c.Kind == "restore" {
		return a.executeRestore(ctx, c)
	}
	if c.Kind == "prune" {
		return a.executePrune(ctx, c)
	}
	ctx, leave, err := a.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()
	b, err := a.binding(ctx, c)
	if err != nil {
		return err
	}
	current, err := a.config.Store.InspectClaim(ctx, c, time.Now().UTC())
	if err != nil || current.Reconciling {
		return ErrUnavailable
	}
	a.mu.Lock()
	if len(a.uncertain) > 0 {
		a.mu.Unlock()
		return jobs.ErrAdapterFenced
	}
	if !a.recovered || a.active[c.ExecutionID] {
		a.mu.Unlock()
		return ErrUncertain
	}
	a.active[c.ExecutionID] = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.active, c.ExecutionID); a.mu.Unlock() }()
	if a.source != nil {
		if _, err := a.source.profile(b); err != nil {
			return ErrUnavailable
		}
	}
	// The qualified per-policy file selection is configuration, read at
	// execution time; a stored model that fails the contract fails closed.
	selection, err := a.config.Store.SourceSelectionForPolicy(ctx, b.PolicyID)
	if err != nil {
		return ErrUnavailable
	}
	return a.withPassword(ctx, c, b, func(password []byte, creds *s3Credentials) error {
		if !nativeLocksAbsent(b) {
			return ErrUncertain
		}
		// Check the native inventory before preparing an irreversible launch record.
		if _, e := a.nativeInventory(ctx, b, password, creds); e != nil {
			return e
		}
		if !c.StartBefore.IsZero() && !time.Now().Before(c.StartBefore) {
			return ErrStartWindow
		}
		req, e := prepareOperation(a.config.RuntimeDirectory, b, a.manifest.Instance, c)
		if e != nil {
			return e
		}
		args := []string{"backup", "--host", b.SourceID}
		for _, tag := range executionTags(a.manifest.Instance, b.PolicyID, c.ID, c.ExecutionID) {
			args = append(args, "--tag", tag)
		}
		for _, pattern := range selection.Include {
			args = append(args, "--include="+pattern)
		}
		for _, pattern := range selection.Exclude {
			args = append(args, "--exclude="+pattern)
		}
		args = append(args, "--", b.SourcePath)
		var native nativeResult
		var runErr error
		if a.source != nil {
			native, runErr = a.source.invoke(ctx, a.engine, a.config.Store, b, c, a.manifest.Instance, password)
		} else {
			native, runErr = a.engine.invoke(ctx, b, password, creds, c.StartBefore, args...)
		}
		if !native.Quiet {
			a.mu.Lock()
			a.uncertain[c.ExecutionID] = true
			a.mu.Unlock()
		}

		result := resultRecord{Format: 1, RequestDigest: objectDigest(req), Exit: native.Exit, Started: native.Started}
		if !native.Started {
			result.Status = "absent"
			if errors.Is(runErr, ErrStartWindow) {
				result.Status = "deferred"
			}
			if writeResult(a.config.RuntimeDirectory, req, result) != nil {
				return ErrUncertain
			}
			return runErr
		}
		if !native.Quiet || ctx.Err() != nil {
			return ErrUncertain
		}
		summary, summaryErr := parseSummary(native.Stdout)
		if runErr == nil && summaryErr == nil {
			// Native metadata is read again after the process exited. It must identify
			// precisely this operation; the stdout snapshot ID is never sufficient.
			points, e := a.engine.snapshots(ctx, b, password, creds)
			if e != nil {
				return e
			}
			matches := 0
			for _, point := range points {
				if point.ID != summary.SnapshotID {
					continue
				}
				instance, policy, job, execution, e := executionFromTags(point.Tags)
				if e == nil && instance == a.manifest.Instance && policy == b.PolicyID && job == c.ID && execution == c.ExecutionID && point.Hostname == b.SourceID && point.Paths[0] == b.SourcePath {
					matches++
				}
			}
			raw, e := a.rawDigestsFor(ctx, b, password, creds)
			if e != nil {
				return e
			}
			if matches != 1 || raw[summary.SnapshotID] == "" || !nativeLocksAbsent(b) {
				return ErrUncertain
			}
			result.Status = "committed"
			result.SnapshotID = summary.SnapshotID
			result.SnapshotDigest = raw[summary.SnapshotID]
		} else {
			if native.Exit == 0 {
				return ErrUncertain
			}
			result.Status = "failed"
			// Exit 3 can publish a partial snapshot. Keep its identity as a rejected
			// artifact so startup never mistakes it for a healthy recovery point.
			points, e := a.engine.snapshots(ctx, b, password, creds)
			if e != nil {
				return e
			}
			raw, e := a.rawDigestsFor(ctx, b, password, creds)
			if e != nil || !nativeLocksAbsent(b) {
				return ErrUncertain
			}
			count := 0
			for _, point := range points {
				instance, policy, job, execution, e := executionFromTags(point.Tags)
				if e == nil && instance == a.manifest.Instance && policy == b.PolicyID && job == c.ID && execution == c.ExecutionID && point.Hostname == b.SourceID && point.Paths[0] == b.SourcePath {
					count++
					result.SnapshotID = point.ID
					result.SnapshotDigest = raw[point.ID]
				}
			}
			if count > 1 {
				return ErrUncertain
			}
		}
		if writeResult(a.config.RuntimeDirectory, req, result) != nil {
			return ErrUncertain
		}
		return runErr
	})
}

// ClaimScope leaves unsupported operations queued without consuming attempts.
func (a *Adapter) ClaimScope() state.ClaimScope {
	policies := make([]string, 0, len(a.bindings))
	backup := false
	restoreOnly := []string{}
	for id, b := range a.bindings {
		policies = append(policies, id)
		if b.RestoreOnly {
			restoreOnly = append(restoreOnly, id)
		} else {
			backup = true
		}
	}
	sort.Strings(policies)
	sort.Strings(restoreOnly)
	scope := state.ClaimScope{PolicyIDs: policies, RestoreOnly: restoreOnly, Kinds: []string{}}
	if backup {
		scope.Kinds = append(scope.Kinds, "backup")
	}
	if a.config.RestoreJobs && a.manifest.RestoreJobs {
		scope.Kinds = append(scope.Kinds, "restore")
		selection := state.RestoreWholeRoot
		if a.literalRestoreProfile() {
			selection = state.RestoreLiteralV2
		}
		for _, pin := range a.manifest.RestoreDestinations {
			scope.Restores = append(scope.Restores, state.RestoreClaimCapability{PolicyID: pin.PolicyID, DestinationID: pin.ID, DestinationDigest: pin.Digest, Selection: selection})
		}
	}
	if a.catalogProfile() {
		scope.Kinds = append(scope.Kinds, state.CatalogJob)
		for _, pin := range a.manifest.RestoreDestinations {
			scope.Catalogs = append(scope.Catalogs, state.CatalogClaimCapability{PolicyID: pin.PolicyID, DestinationID: pin.ID, DestinationDigest: pin.Digest})
		}
	}
	if a.pruneProfile() {
		scope.Kinds = append(scope.Kinds, "prune")
	}
	return scope
}
