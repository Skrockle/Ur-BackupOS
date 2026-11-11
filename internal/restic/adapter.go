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
	a := &Adapter{config: c, manifest: manifest, engine: e, root: root, guard: guard, bindings: map[string]Binding{}, ctx: lifetime, cancel: cancel, active: map[string]bool{}, uncertain: map[string]bool{}, source: source, closeDone: make(chan struct{})}
	for _, b := range manifest.Bindings {
		a.bindings[b.PolicyID] = b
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
	if !ok || current.Kind != "backup" || current.ArchiveTargetID != "" {
		return Binding{}, ErrUnavailable
	}
	return b, nil
}
func (a *Adapter) withPassword(ctx context.Context, c state.Claim, b Binding, consume func([]byte) error) error {
	var startBefore time.Time
	if c.Kind == state.CatalogJob && !c.Reconciling {
		startBefore = c.StartBefore
	}
	return a.withPasswordBefore(ctx, c, b, startBefore, consume)
}
func (a *Adapter) withPasswordBefore(ctx context.Context, c state.Claim, b Binding, startBefore time.Time, consume func([]byte) error) error {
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
		if e = a.engine.identityBefore(ctx, b, password, startBefore); e != nil {
			componentErr = e
			return e
		}
		componentErr = consume(password)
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
			if _, ok := a.bindings[c.PolicyID]; !ok || c.Kind != "backup" && (c.Kind != "restore" || !a.config.RestoreTargets) && (c.Kind != state.CatalogJob || !a.catalogProfile()) && (c.Kind != "prune" || !a.pruneProfile()) {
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
		if verifyConfig(b) != nil || !nativeLocksAbsent(b) {
			return ErrUncertain
		}
		accepted[b.PolicyID] = map[string]string{}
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
		points, e := rawSnapshots(b)
		if e != nil {
			return e
		}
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
func (a *Adapter) nativeInventory(ctx context.Context, b Binding, password []byte) ([]Snapshot, error) {
	points, err := a.engine.snapshots(ctx, b, password)
	if err != nil {
		return nil, err
	}
	raw, err := rawSnapshots(b)
	if err != nil || len(raw) != len(points) {
		return nil, ErrUncertain
	}
	for _, point := range points {
		instance, policy, job, execution, e := executionFromTags(point.Tags)
		if e != nil || instance != a.manifest.Instance || policy != b.PolicyID || point.Hostname != b.SourceID || len(point.Paths) != 1 || point.Paths[0] != b.SourcePath {
			return nil, ErrUncertain
		}
		op, e := readOperation(a.config.RuntimeDirectory, b, instance, execution)
		if e != nil || op == nil || op.Request.JobID != job || op.Result == nil || op.Result.SnapshotID != point.ID || op.Result.SnapshotDigest != raw[point.ID] {
			return nil, ErrUncertain
		}
	}
	if !nativeLocksAbsent(b) {
		return nil, ErrUncertain
	}
	return points, nil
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
	err = a.withPassword(ctx, c, b, func(password []byte) error {
		points, e := a.nativeInventory(ctx, b, password)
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
	return a.withPassword(ctx, c, b, func(password []byte) error {
		if !nativeLocksAbsent(b) {
			return ErrUncertain
		}
		// Check the native inventory before preparing an irreversible launch record.
		if _, e := a.nativeInventory(ctx, b, password); e != nil {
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
		args = append(args, "--", b.SourcePath)
		var native nativeResult
		var runErr error
		if a.source != nil {
			native, runErr = a.source.invoke(ctx, a.engine, a.config.Store, b, c, a.manifest.Instance, password)
		} else {
			native, runErr = a.engine.invoke(ctx, b, password, c.StartBefore, args...)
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
			points, e := a.engine.snapshots(ctx, b, password)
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
			raw, e := rawSnapshots(b)
			if e != nil || matches != 1 || raw[summary.SnapshotID] == "" || !nativeLocksAbsent(b) {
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
			points, e := a.engine.snapshots(ctx, b, password)
			if e != nil {
				return e
			}
			raw, e := rawSnapshots(b)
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
	for id := range a.bindings {
		policies = append(policies, id)
	}
	sort.Strings(policies)
	scope := state.ClaimScope{PolicyIDs: policies, Kinds: []string{"backup"}}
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
