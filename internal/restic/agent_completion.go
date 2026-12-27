package restic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/state"
)

// ErrNotCompleted says that the repository was read and does not hold the
// complete backup of this execution: a point is missing or its contents differ
// from the list of the computer. Every other error leaves that open.
var ErrNotCompleted = errors.New("no complete backup of this execution")

// VerifiedAgentSnapshot is the independently verified native snapshot identity
// of one completed agent job execution. It is an observation, never a durable
// commit: Store.Resolve remains the sole success and unlock owner.
type VerifiedAgentSnapshot struct {
	SnapshotID     string
	SnapshotDigest string
	// Stats are the measured values for display; the zero value is unknown.
	Stats state.BackupStats
}

// AgentCompletion is the server-side read-only verification owner for agent job
// completion against the server-owned native repository. It requires no local
// runtime operation journal and no source profile: it verifies exactly one
// native snapshot for the bound execution identity and never mutates the
// repository, writes a journal record or claims a job by itself.
type AgentCompletion struct {
	store         *state.Store
	engine        *engine
	root          *os.Root
	vaultIdentity string
	instance      string
	bindings      map[string]Binding
	gated         bool
	ctx           context.Context
	cancel        context.CancelFunc
	mu            sync.Mutex
	closeDone     chan struct{}
	closeError    error
	closed        bool
	calls         sync.WaitGroup
}

// verifyAgentSnapshot filters already parsed native snapshots to exactly one
// snapshot for the bound execution identity. Foreign snapshots (other jobs,
// other executions, other policies or instances) in the same repository are
// never adopted; the single match must carry the bound hostname and path and a
// raw snapshot digest.
func verifyAgentSnapshot(instance string, b Binding, job, execution string, points []Snapshot, raw map[string]string) (VerifiedAgentSnapshot, error) {
	outcome := VerifiedAgentSnapshot{}
	if !identifiers.Valid(job) || !randomID(execution) {
		return outcome, ErrProtocol
	}
	matches := 0
	var verified VerifiedAgentSnapshot
	for _, point := range points {
		identity, policy, pointJob, executionTag, e := executionFromTags(point.Tags)
		if e != nil || identity != instance || policy != b.PolicyID || pointJob != job || executionTag != execution {
			continue
		}
		if point.Hostname != b.SourceID || len(point.Paths) != 1 || point.Paths[0] != b.SourcePath {
			return outcome, ErrIdentity
		}
		matches++
		verified.SnapshotID, verified.Stats = point.ID, point.stats()
	}
	if matches == 0 {
		return outcome, fmt.Errorf("%w: %w", ErrNotCompleted, ErrUncertain)
	}
	if matches != 1 {
		return outcome, ErrUncertain
	}
	if raw[verified.SnapshotID] == "" {
		return outcome, ErrUncertain
	}
	verified.SnapshotDigest = raw[verified.SnapshotID]
	return verified, nil
}

// OpenAgentCompletion validates an explicitly provisioned private verification
// profile. The repository bindings and the bounded runtime directory must be
// provisioned explicitly; Open never initializes or migrates them.
func OpenAgentCompletion(ctx context.Context, c Config) (*AgentCompletion, error) {
	instance, err := validateAgentCompletion(ctx, c)
	if err != nil {
		return nil, err
	}
	e, err := openEngine(c.Binary, c.RuntimeDirectory, nil)
	if err != nil {
		return nil, err
	}
	root, guard, err := openAgentCompletionRuntime(c)
	if err != nil {
		e.binary.Close()
		return nil, err
	}
	e.guard = guard
	lifetime, cancel := context.WithCancel(context.Background())
	bindings := map[string]Binding{}
	for _, b := range c.Bindings {
		bindings[b.PolicyID] = b
	}
	return &AgentCompletion{store: c.Store, engine: e, root: root, vaultIdentity: c.VaultIdentity, instance: instance, bindings: bindings, gated: c.AgentsGated, ctx: lifetime, cancel: cancel, closeDone: make(chan struct{})}, nil
}

// CheckAgentCompletion validates a profile without opening the engine or
// releasing a secret.
func CheckAgentCompletion(ctx context.Context, c Config) error {
	_, err := validateAgentCompletion(ctx, c)
	return err
}

func validateAgentCompletion(ctx context.Context, c Config) (string, error) {
	if c.Store == nil || len(c.Bindings) < 1 || len(c.Bindings) > 32 {
		return "", ErrUnavailable
	}
	if !filepath.IsAbs(c.RuntimeDirectory) || filepath.Clean(c.RuntimeDirectory) != c.RuntimeDirectory || contained(c.Store.Directory(), c.RuntimeDirectory) || contained(c.RuntimeDirectory, c.Store.Directory()) || contained(c.RuntimeDirectory, c.VaultIdentity) {
		return "", ErrIdentity
	}
	keyFile, err := privatefs.OpenPrivate(c.VaultIdentity, 128)
	if err != nil {
		return "", ErrUnavailable
	}
	keyFile.Close()
	info, err := c.Store.AuditStatus(ctx)
	if err != nil || !randomID(info.Instance) {
		return "", ErrUnavailable
	}
	pending, err := c.Store.VaultRecoveryPending(ctx)
	if err != nil || pending {
		return "", ErrUnavailable
	}
	snapshot, err := c.Store.Snapshot(ctx)
	if err != nil {
		return "", err
	}
	secrets, err := c.Store.ListVault(ctx, state.LocalVaultCaller())
	if err != nil {
		return "", err
	}
	bindings := append([]Binding(nil), c.Bindings...)
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].PolicyID < bindings[j].PolicyID })
	seen := map[string]bool{}
	for _, b := range bindings {
		if !identifiers.Valid(b.PolicyID) || !identifiers.Valid(b.SourceID) || !identifiers.Valid(b.RepositoryID) || !digestID(b.NativeRepositoryID) || !digestID(b.NativeConfigSHA256) || !identifiers.Valid(b.Password.ID) || b.Password.Version < 1 || b.Password.Version > 32 || seen[b.PolicyID] || seen["repo:"+b.RepositoryID] || seen["source:"+b.SourceID] {
			return "", ErrUnavailable
		}
		seen[b.PolicyID] = true
		seen["repo:"+b.RepositoryID] = true
		seen["source:"+b.SourceID] = true
		if b.RepositoryKind != "" {
			// An agent backs up into S3 only through the appliance; the owner
			// verifies the same repository directly with its own credentials.
			if !validS3Binding(b) || b.RepositoryPath != "" || seen["bucket:"+b.Bucket] || !boundSecret(secrets, b, *b.S3AccessKey, "s3-access-key") || !boundSecret(secrets, b, *b.S3SecretKey, "s3-secret-key") {
				return "", ErrIdentity
			}
			seen["bucket:"+b.Bucket] = true
		} else if privateDirectory(b.RepositoryPath) != nil || verifyConfig(b) != nil {
			return "", ErrUnavailable
		} else if contained(b.RepositoryPath, c.VaultIdentity) || contained(b.RepositoryPath, c.Store.Directory()) || contained(c.Store.Directory(), b.RepositoryPath) {
			return "", ErrIdentity
		} else if contained(b.RepositoryPath, c.RuntimeDirectory) || contained(c.RuntimeDirectory, b.RepositoryPath) {
			return "", ErrUnavailable
		}
		found := false
		for _, p := range snapshot.Policies {
			if p.ID == b.PolicyID && p.SourceID == b.SourceID && p.TargetID == b.RepositoryID {
				found = true
			}
		}
		if !found {
			return "", ErrIdentity
		}
		found = false
		for _, s := range secrets {
			if s.ID == b.Password.ID && s.SourceID == b.SourceID && s.RepositoryID == b.RepositoryID && s.Purpose == "restic-password" && s.Version >= b.Password.Version {
				found = true
			}
		}
		if !found {
			return "", ErrIdentity
		}
	}
	for i, a := range bindings {
		for _, b := range bindings[i+1:] {
			if a.RepositoryKind != "" || b.RepositoryKind != "" {
				continue
			}
			if contained(a.RepositoryPath, b.RepositoryPath) || contained(b.RepositoryPath, a.RepositoryPath) {
				return "", ErrIdentity
			}
		}
	}
	return info.Instance, nil
}

func openAgentCompletionRuntime(c Config) (*os.Root, *os.File, error) {
	path, err := privatefs.Destination(c.RuntimeDirectory)
	if err != nil || path != c.RuntimeDirectory {
		return nil, nil, ErrUnavailable
	}
	if err = privateDirectory(path); err != nil {
		return nil, nil, err
	}
	if privateDirectory(filepath.Join(path, "tmp")) != nil {
		return nil, nil, ErrUnavailable
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, err
	}
	guard, err := privatefs.Lock(root, "process.lock")
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	return root, guard, nil
}

func (v *AgentCompletion) enter(ctx context.Context) (context.Context, func(), error) {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return nil, nil, ErrUnavailable
	}
	v.calls.Add(1)
	v.mu.Unlock()
	operation, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(v.ctx, cancel)
	return operation, func() { stop(); cancel(); v.calls.Done() }, nil
}

func (v *AgentCompletion) Close() error {
	v.mu.Lock()
	if !v.closed {
		v.closed = true
		v.cancel()
		go func() {
			v.calls.Wait()
			err := errors.Join(v.engine.binary.Close(), v.engine.guard.Close(), v.root.Close())
			v.mu.Lock()
			v.closeError = err
			close(v.closeDone)
			v.mu.Unlock()
		}()
	}
	done := v.closeDone
	v.mu.Unlock()
	select {
	case <-done:
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.closeError
	case <-time.After(5 * time.Second):
		return ErrUncertain
	}
}

func (v *AgentCompletion) withPassword(ctx context.Context, c state.Claim, b Binding, consume func([]byte, *s3Credentials) error) error {
	var componentErr error
	err := v.store.UseJobSecret(ctx, c, b.Password, v.vaultIdentity, func(reader io.Reader) error {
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
		creds, e := jobS3Credentials(ctx, v.store, v.vaultIdentity, c, b)
		if e != nil {
			componentErr = ErrUnavailable
			return componentErr
		}
		if creds != nil {
			defer clear(creds.AccessKey)
			defer clear(creds.SecretKey)
		}
		if e = v.engine.identityBefore(ctx, b, password, creds, time.Time{}); e != nil {
			componentErr = e
			return e
		}
		componentErr = consume(password, creds)
		return componentErr
	})
	if err == nil {
		return nil
	}
	if errors.Is(componentErr, ErrNotCompleted) {
		return componentErr
	}
	for _, allowed := range []error{ErrProtocol, ErrEngine, ErrIdentity, ErrUnavailable, ErrStartWindow, ErrUncertain} {
		if errors.Is(componentErr, allowed) {
			return allowed
		}
	}
	return ErrUnavailable
}

// Verify reads the server-owned repository and verifies snapshot identity only.
// This does not verify expected contents or grant completion authority.
func (v *AgentCompletion) Verify(ctx context.Context, c state.Claim) (VerifiedAgentSnapshot, error) {
	return v.verify(ctx, c, nil)
}

func (v *AgentCompletion) verify(ctx context.Context, c state.Claim, check func(context.Context, Binding, []byte, *s3Credentials, VerifiedAgentSnapshot) error) (VerifiedAgentSnapshot, error) {
	outcome := VerifiedAgentSnapshot{}
	if c.Kind != "backup" || c.ArchiveTargetID != "" || !identifiers.Valid(c.ID) || !randomID(c.ExecutionID) {
		return outcome, ErrProtocol
	}
	ctx, leave, err := v.enter(ctx)
	if err != nil {
		return outcome, err
	}
	defer leave()
	b, ok := v.bindings[c.PolicyID]
	if !ok {
		// A foreign policy is never adopted for independent verification.
		return outcome, ErrUnavailable
	}
	err = v.withPassword(ctx, c, b, func(password []byte, creds *s3Credentials) error {
		points, e := v.engine.snapshots(ctx, b, password, creds)
		if e != nil {
			return e
		}
		raw, e := v.rawDigests(ctx, b, password, creds)
		if e != nil || len(raw) != len(points) {
			return ErrUncertain
		}
		verified, e := verifyAgentSnapshot(v.instance, b, c.ID, c.ExecutionID, points, raw)
		if e != nil {
			return e
		}
		began := v.gatedStart(points, verified)
		if !v.locksAbsent(ctx, b, password, creds, began) {
			return ErrUncertain
		}
		if check != nil {
			if e := check(ctx, b, password, creds, verified); e != nil {
				return e
			}
			current, e := v.rawDigests(ctx, b, password, creds)
			if e != nil || !maps.Equal(current, raw) || !v.locksAbsent(ctx, b, password, creds, began) {
				return ErrUncertain
			}
			if _, e := v.store.InspectClaim(ctx, c, time.Now().UTC()); e != nil || ctx.Err() != nil {
				return ErrUnavailable
			}
		}
		outcome = verified
		return nil
	})
	return outcome, err
}

func (v *AgentCompletion) rawDigests(ctx context.Context, b Binding, password []byte, creds *s3Credentials) (map[string]string, error) {
	if s3Repository(b) {
		return v.engine.snapshotsRaw(ctx, b, password, creds)
	}
	return rawSnapshots(b)
}

// nativeLockWindow is restic's own staleness bound: a running engine refreshes
// its lock every five minutes, so an older lock belongs to an ended process.
const nativeLockWindow = 30 * time.Minute

// gatedStart is the start of the verified run by the clock of its computer, or
// zero when the repository gate does not vouch for the runs before it.
func (v *AgentCompletion) gatedStart(points []Snapshot, verified VerifiedAgentSnapshot) time.Time {
	for _, point := range points {
		if v.gated && point.ID == verified.SnapshotID {
			return point.Time
		}
	}
	return time.Time{}
}

// locksAbsent reports whether no engine currently works on the repository. In
// S3 a computer that lost power leaves its lock behind; such a stale lock must
// not keep every later backup unconfirmed. It is never removed here.
func (v *AgentCompletion) locksAbsent(ctx context.Context, b Binding, password []byte, creds *s3Credentials, began time.Time) bool {
	if !s3Repository(b) {
		return nativeLocksAbsent(b)
	}
	listed, err := v.engine.invoke(ctx, b, password, creds, time.Time{}, "list", "locks", "--no-lock")
	if err != nil {
		return false
	}
	names := strings.Fields(string(listed.Stdout))
	if len(names) > 128 {
		return false
	}
	for _, name := range names {
		if !digestID(name) {
			return false
		}
		content, err := v.engine.invoke(ctx, b, password, creds, time.Time{}, "cat", "lock", name, "--no-lock")
		if err != nil || !staleLock(content.Stdout, time.Now(), began) {
			return false
		}
	}
	return true
}

// staleLock accepts only a readable lock that is older than the window. With
// a known start of the verified run it also accepts a shared lock taken before
// that start: the gate shut the earlier runs of this computer out before it
// admitted this one. The run's own lock is never older than its start.
func staleLock(content []byte, now, began time.Time) bool {
	var lock struct {
		Time      time.Time `json:"time"`
		Exclusive bool      `json:"exclusive"`
	}
	if json.Unmarshal(content, &lock) != nil || lock.Time.IsZero() {
		return false
	}
	return now.Sub(lock.Time) >= nativeLockWindow || !lock.Exclusive && lock.Time.Before(began)
}
