package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"ur-backupos/internal/load"
	"ur-backupos/internal/state"
)

func store(t *testing.T) (*state.Store, string) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	dir := filepath.Join(t.TempDir(), "state")
	s, err := state.Initialize(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, err := range []error{s.CreateSource(context.Background(), state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(context.Background(), state.Target{ID: "target", Kind: "local"}), s.CreatePolicy(context.Background(), state.Policy{ID: "policy", SourceID: "source", TargetID: "target"}), s.Enqueue(context.Background(), state.Job{ID: "job", PolicyID: "policy"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return s, dir
}

type synthetic struct {
	mu          sync.Mutex
	committed   map[string]string
	unknown     bool
	recoveryErr bool
	recovered   bool
	execute     atomic.Int32
	executeErr  bool
	skipCommit  bool
}

func (a *synthetic) Recover(ctx context.Context, inventory []state.Claim) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.recoveryErr {
		return errors.New("foreign operation")
	}
	known := map[string]bool{}
	for _, c := range inventory {
		known[c.ExecutionID] = true
	}
	for id := range a.committed {
		if !known[id] {
			return errors.New("native operation absent from restored controller inventory")
		}
	}
	a.recovered = true
	return nil
}
func (a *synthetic) Inspect(ctx context.Context, c state.Claim) (state.Outcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.recovered {
		return state.Outcome{}, errors.New("missing inventory")
	}
	o := state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Absent, Quiescent: true}
	if a.unknown {
		o.Status = state.Unknown
		o.Quiescent = false
	}
	if ref := a.committed[c.ExecutionID]; ref != "" {
		o.Status = state.Committed
		o.Reference = ref
	}
	return o, nil
}
func (a *synthetic) Execute(ctx context.Context, c state.Claim) error {
	a.execute.Add(1)
	if a.executeErr {
		return errors.New("exit without commit")
	}
	if a.skipCommit {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.committed[c.ExecutionID] = "point"
	return nil
}

func awaitState(t *testing.T, s *state.Store, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := s.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Jobs[0].State == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job did not reach", want)
}

func TestRunnerInspectsBeforeAndAfterExecute(t *testing.T) {
	s, _ := store(t)
	a := &synthetic{committed: map[string]string{}}
	r := Runner{Store: s, Adapter: a, Workers: 2, OperationTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	awaitState(t, s, "succeeded")
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if a.execute.Load() != 1 {
		t.Fatal("duplicate execution")
	}
	if err := r.Run(context.Background()); err == nil {
		t.Fatal("runner reused")
	}
}

func TestCommittedBeforeControllerCompletionReconcilesAfterRestart(t *testing.T) {
	s, dir := store(t)
	c, err := s.ClaimNext(context.Background(), time.Now(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	a := &synthetic{committed: map[string]string{c.ExecutionID: "durable-point"}}
	s.Close()
	s, err = state.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	awaitState(t, s, "succeeded")
	cancel()
	<-done
	if a.execute.Load() != 0 {
		t.Fatal("committed attempt executed again")
	}
}

func TestUnknownAndStartupConflictNeverExecute(t *testing.T) {
	for _, recoveryErr := range []bool{false, true} {
		t.Run(map[bool]string{false: "unknown", true: "foreign-operation"}[recoveryErr], func(t *testing.T) {
			s, _ := store(t)
			a := &synthetic{committed: map[string]string{}, unknown: true, recoveryErr: recoveryErr}
			r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			if err := r.Run(ctx); err == nil {
				t.Fatal("missing cancellation/recovery error")
			}
			if a.execute.Load() != 0 {
				t.Fatal("unknown backend executed")
			}
			snapshot, _ := s.Snapshot(context.Background())
			if snapshot.Jobs[0].State == "succeeded" {
				t.Fatal("false success")
			}
		})
	}
}

// Verify the retry transition synchronously, without relying on the worker's
// scheduling speed or cancelling an in-flight operation after only 50 ms.
func TestExitCodeDoesNotMeanSuccess(t *testing.T) {
	for _, exitError := range []bool{false, true} {
		t.Run(fmt.Sprint("exit-error-", exitError), func(t *testing.T) {
			s, _ := store(t)
			ctx := context.Background()
			claim, err := s.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			a := &synthetic{
				committed:  map[string]string{},
				recovered:  true,
				executeErr: exitError,
				skipCommit: true,
			}
			r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
			if err := r.perform(ctx, claim); err != nil {
				t.Fatal(err)
			}
			if n := a.execute.Load(); n != 1 {
				t.Fatalf("expected exactly one native execution, got %d", n)
			}
			inventory, err := s.Inventory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(inventory) != 1 || inventory[0].State != "queued" || inventory[0].Attempt != 1 || inventory[0].ExecutionID != "" {
				t.Fatalf("absence did not schedule safe bounded retry: %+v", inventory)
			}
		})
	}
}

type blockingAdapter struct {
	*synthetic
	active  atomic.Int32
	maximum atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (a *blockingAdapter) Execute(ctx context.Context, c state.Claim) error {
	n := a.active.Add(1)
	defer a.active.Add(-1)
	for previous := a.maximum.Load(); n > previous; previous = a.maximum.Load() {
		if a.maximum.CompareAndSwap(previous, n) {
			break
		}
	}
	if a.entered != nil {
		a.entered <- struct{}{}
	}
	if a.release != nil {
		<-a.release
	} else {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return a.synthetic.Execute(ctx, c)
}

func TestFixedWorkersBoundIndependentOperations(t *testing.T) {
	s, _ := store(t)
	ctx := context.Background()
	for n := 0; n < 11; n++ {
		id := fmt.Sprintf("resource-%d", n)
		for _, err := range []error{s.CreateSource(ctx, state.Source{ID: id, Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: id, Kind: "local"}), s.CreatePolicy(ctx, state.Policy{ID: id, SourceID: id, TargetID: id}), s.Enqueue(ctx, state.Job{ID: id, PolicyID: id})} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	// Hold the first wave until two independent callbacks entered. A short
	// sleep inside a callback cannot establish overlap on a busy CI runner.
	const jobs = 12
	a := &blockingAdapter{synthetic: &synthetic{committed: map[string]string{}}, entered: make(chan struct{}, jobs), release: make(chan struct{})}
	r := Runner{Store: s, Adapter: a, Workers: 2, OperationTimeout: 30 * time.Second}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	done := make(chan struct{})
	var runErr error
	go func() { runErr = r.Run(ctx); close(done) }()
	release := sync.OnceFunc(func() { close(a.release) })
	defer func() {
		release()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("runner did not stop")
		}
	}()
	for i := 0; i < r.Workers; i++ {
		select {
		case <-a.entered:
		case <-done:
			t.Fatalf("runner stopped before both workers entered: %v", runErr)
		case <-ctx.Done():
			t.Fatalf("only %d of %d workers entered", i, r.Workers)
		}
	}
	release()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		snapshot, err := s.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		complete := 0
		for _, j := range snapshot.Jobs {
			if j.State == "succeeded" {
				complete++
			}
		}
		if complete == jobs {
			break
		}
		select {
		case <-ticker.C:
		case <-done:
			t.Fatalf("runner stopped with only %d completed jobs: %v", complete, runErr)
		case <-ctx.Done():
			t.Fatalf("only %d of %d jobs completed", complete, jobs)
		}
	}
	if a.execute.Load() != jobs || a.maximum.Load() != int32(r.Workers) {
		t.Fatalf("execution count/parallelism: %d / %d", a.execute.Load(), a.maximum.Load())
	}
}

func TestNonCooperativeAdapterKeepsWorkerAndLocks(t *testing.T) {
	s, _ := store(t)
	a := &blockingAdapter{synthetic: &synthetic{committed: map[string]string{}}, entered: make(chan struct{}, 1), release: make(chan struct{})}
	// This test exercises cancellation of a non-cooperative callback, not a
	// deadline during startup or the claim's pre-execution checks. Leave those
	// enough time to complete on a busy race-enabled CI runner.
	r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: 30 * time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-a.entered:
	case err := <-done:
		cancel()
		close(a.release)
		t.Fatalf("runner stopped before adapter entered: %v", err)
	case <-time.After(30 * time.Second):
		cancel()
		close(a.release)
		t.Fatal("adapter never entered")
	}
	cancel()
	err := <-done
	close(a.release)
	if !errors.Is(err, ErrShutdown) {
		t.Fatal("unconfirmed shutdown hidden", err)
	}
	if a.maximum.Load() != 1 {
		t.Fatal("replacement callbacks spawned")
	}
	snapshot, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Jobs[0].State == "succeeded" || snapshot.Jobs[0].State == "queued" {
		t.Fatal("lost callback unlocked resources")
	}
}

func TestOldDatabaseMissingNativeCommitBlocksStartup(t *testing.T) {
	s, _ := store(t)
	a := &synthetic{committed: map[string]string{"unknown-native-execution": "point"}}
	r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
	if err := r.Run(context.Background()); err == nil {
		t.Fatal("stale controller inventory authorized new work")
	}
	if a.execute.Load() != 0 {
		t.Fatal("ran with unknown backend operation")
	}
}

func TestJobProcessCrashHelper(t *testing.T) {
	dir := os.Getenv("URBACKUPOS_TEST_JOB_CRASH")
	if dir == "" {
		return
	}
	ctx := context.Background()
	s, err := state.Initialize(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{s.CreateSource(ctx, state.Source{ID: "source", Kind: "linux"}), s.CreateTarget(ctx, state.Target{ID: "target", Kind: "local"}), s.CreatePolicy(ctx, state.Policy{ID: "policy", SourceID: "source", TargetID: "target"}), s.Enqueue(ctx, state.Job{ID: "job", PolicyID: "policy"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	phase := os.Getenv("URBACKUPOS_TEST_JOB_PHASE")
	if phase != "before-backend" {
		f, err := os.OpenFile(filepath.Join(filepath.Dir(dir), "native-receipt"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString(c.ExecutionID); err != nil {
			t.Fatal(err)
		}
		if err = f.Sync(); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if phase == "after-controller" {
		if err = s.Resolve(ctx, c, time.Now().UTC(), state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Committed, Reference: "durable", Quiescent: true}); err != nil {
			t.Fatal(err)
		}
	}
	// No Close, deferred cleanup or controller acknowledgment survives this exit.
	os.Exit(0)
}

func TestAbruptProcessLossBeforeAndAfterBackendCommit(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("state platform unqualified")
	}
	for _, phase := range []string{"before-backend", "after-backend", "after-controller"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "state")
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, exe, "-test.run=^TestJobProcessCrashHelper$")
			command.Env = append(os.Environ(), "URBACKUPOS_TEST_JOB_CRASH="+dir, "URBACKUPOS_TEST_JOB_PHASE="+phase)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("helper: %v %s", err, output)
			}
			a := &synthetic{committed: map[string]string{}}
			receipt, err := os.ReadFile(filepath.Join(root, "native-receipt"))
			if err == nil {
				a.committed[string(receipt)] = "durable"
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			s, err := state.Open(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
			runCtx, stop := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() { done <- r.Run(runCtx) }()
			awaitState(t, s, "succeeded")
			stop()
			<-done
			expected := int32(0)
			if phase == "before-backend" {
				expected = 1
			}
			if a.execute.Load() != expected {
				t.Fatalf("unexpected repeat count: %d", a.execute.Load())
			}
		})
	}
}

type changingLoad struct{ calls atomic.Int32 }

func (l *changingLoad) Sample(context.Context) (load.Sample, error) {
	cpu := 10.0
	if l.calls.Add(1) > 0 {
		cpu = 99
	}
	return load.Sample{At: time.Now(), CPU: cpu, Memory: 10, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true}, nil
}
func TestPoolRunnerRechecksLoadBeforeExecute(t *testing.T) {
	s, _ := store(t)
	ctx := context.Background()
	now := time.Now().UTC()
	p := state.JobPool{ID: "batch", Zone: "UTC", Hour: now.Hour(), Minute: now.Minute(), WindowMinutes: 120, MaxParallel: 2, CPU: 75, Memory: 85, IOPressure: 10, NetworkMbps: 800, StartGapSeconds: 5, PolicyIDs: []string{"policy"}}
	if err := s.CreateJobPool(ctx, state.LocalVaultCaller(), p); err != nil {
		t.Fatal(err)
	}
	c, err := s.ClaimNextObserved(ctx, now, 4, time.Minute, load.Sample{At: now, CPU: 10, Memory: 10, IOPressure: 1, NetworkBytesPerSecond: 1, Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	a := &synthetic{recovered: true, committed: map[string]string{}}
	r := Runner{Store: s, Adapter: a, Workers: 4, OperationTimeout: time.Second, Load: &changingLoad{}}
	if err = r.perform(ctx, c); err != nil {
		t.Fatal(err)
	}
	inventory, err := s.Inventory(ctx)
	if err != nil || len(inventory) != 1 || inventory[0].State != "queued" || inventory[0].Attempt != 0 || a.execute.Load() != 0 {
		t.Fatal("runner ignored new load", err)
	}
}

type heldAdapter struct {
	*synthetic
	started, release, cancelled chan struct{}
}

func (a *heldAdapter) Execute(ctx context.Context, c state.Claim) error {
	close(a.started)
	select {
	case <-ctx.Done():
		close(a.cancelled)
		return ctx.Err()
	case <-a.release:
		return a.synthetic.Execute(ctx, c)
	}
}
func TestRunnerRenewsShortClaimsDuringLongOperation(t *testing.T) {
	// A lease of several seconds keeps the proof independent of scheduler
	// delays: renewal runs every third of the lease and must carry the claim
	// past the original expiry even when a tick arrives late.
	const lease = 4 * time.Second
	s, _ := store(t)
	a := &heldAdapter{synthetic: &synthetic{committed: map[string]string{}}, started: make(chan struct{}), release: make(chan struct{}), cancelled: make(chan struct{})}
	r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: 24 * time.Hour, LeaseDuration: lease}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-a.started:
	case <-time.After(5 * time.Second):
		t.Fatal("native work never started")
	}
	initial, e := s.Inventory(ctx)
	if e != nil {
		t.Fatal(e)
	}
	time.Sleep(lease + 250*time.Millisecond)
	current, e := s.Inventory(ctx)
	if e != nil || current[0].State != "running" || !current[0].LeaseUntil.After(initial[0].LeaseUntil) {
		t.Fatal("long operation lost its lease", e)
	}
	if _, e = s.ClaimNext(ctx, time.Now(), 2, lease); e != state.ErrNoJob {
		t.Fatal("second worker reclaimed running operation", e)
	}
	close(a.release)
	awaitState(t, s, "succeeded")
	cancel()
	if e = <-done; !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if a.execute.Load() != 1 {
		t.Fatal("long operation duplicated")
	}
}
func TestRenewalFailureCancelsAdapterAndPreservesLocks(t *testing.T) {
	s, dir := store(t)
	a := &heldAdapter{synthetic: &synthetic{committed: map[string]string{}}, started: make(chan struct{}), release: make(chan struct{}), cancelled: make(chan struct{})}
	r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Hour, LeaseDuration: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-a.started:
	case <-time.After(5 * time.Second):
		t.Fatal("work never started")
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-a.cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("lost renewal did not cancel adapter")
	}
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("lost state reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not stop after renewal failure")
	}
	reopened, e := state.Open(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	inventory, e := reopened.Inventory(context.Background())
	if e != nil || len(inventory) != 1 || !inventory[0].Reconciling {
		t.Fatal("uncertainty not retained", e)
	}
	var held int
	observation, e := reopened.PowerObservation(context.Background(), time.Now())
	held = observation.Locks
	if e != nil || held != 2 {
		t.Fatal("resources unlocked after state loss", e)
	}
}

type notLaunchedAdapter struct {
	*synthetic
	tried atomic.Bool
}

func (a *notLaunchedAdapter) Execute(context.Context, state.Claim) error {
	a.tried.Store(true)
	return errors.New("launch deferred before native start")
}
func (a *notLaunchedAdapter) Inspect(ctx context.Context, c state.Claim) (state.Outcome, error) {
	o, e := a.synthetic.Inspect(ctx, c)
	o.NotStarted = a.tried.Load()
	return o, e
}
func TestNativeNoLaunchProofDoesNotConsumeRetry(t *testing.T) {
	s, _ := store(t)
	adapter := &notLaunchedAdapter{synthetic: &synthetic{committed: map[string]string{}}}
	runner := Runner{Store: s, Adapter: adapter, Workers: 1, OperationTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	until := time.Now().Add(2 * time.Second)
	found := false
	for time.Now().Before(until) {
		inventory, e := s.Inventory(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if adapter.tried.Load() && inventory[0].State == "queued" && inventory[0].Attempt == 0 && inventory[0].ExecutionID == "" {
			found = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if e := <-done; !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if !found {
		t.Fatal("unused native launch consumed a retry")
	}
}

type backupScopedAdapter struct{ *synthetic }

func (a *backupScopedAdapter) ClaimScope() state.ClaimScope {
	return state.ClaimScope{PolicyIDs: []string{"policy"}, Kinds: []string{"backup"}}
}
func TestRunnerLeavesUnsupportedRestoreQueued(t *testing.T) {
	s, _ := store(t)
	if e := s.Enqueue(context.Background(), state.Job{ID: "restore", PolicyID: "policy", Kind: "restore"}); e != nil {
		t.Fatal(e)
	}
	a := &backupScopedAdapter{&synthetic{committed: map[string]string{}}}
	r := Runner{Store: s, Adapter: a, Workers: 2, OperationTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	deadline := time.Now().Add(3 * time.Second)
	completed := false
	for time.Now().Before(deadline) {
		inventory, e := s.Inventory(ctx)
		if e != nil {
			t.Fatal(e)
		}
		for _, c := range inventory {
			if c.ID == "restore" && (c.State != "queued" || c.Attempt != 0 || c.Token != "") {
				t.Fatal("unsupported restore claimed")
			}
			if c.ID == "job" && c.State == "succeeded" {
				completed = true
			}
		}
		if completed {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if e := <-done; !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if !completed || a.execute.Load() != 1 {
		t.Fatal("supported backup did not execute exactly once")
	}
	observation, e := s.PowerObservation(context.Background(), time.Now())
	if e != nil || observation.Queued < 1 {
		t.Fatal("unsupported work disappeared from power observation", e)
	}
}

type fencedAdapter struct{ executed atomic.Int32 }

func (a *fencedAdapter) Recover(context.Context, []state.Claim) error { return nil }
func (a *fencedAdapter) Inspect(_ context.Context, c state.Claim) (state.Outcome, error) {
	return state.Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: state.Unknown}, ErrAdapterFenced
}
func (a *fencedAdapter) Execute(context.Context, state.Claim) error { a.executed.Add(1); return nil }
func TestFencedAdapterStopsRunnerAfterPersistingUnknown(t *testing.T) {
	s, _ := store(t)
	a := &fencedAdapter{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
	if err := r.Run(ctx); !errors.Is(err, ErrShutdown) {
		t.Fatal("fenced adapter did not stop runner", err)
	}
	inv, err := s.Inventory(context.Background())
	if err != nil || len(inv) != 1 || inv[0].State != "reconciling" || a.executed.Load() != 0 {
		t.Fatal("fenced adapter released or executed work", err)
	}
}

type readyBarrierAdapter struct {
	synthetic
	entered, release chan struct{}
}

func (a *readyBarrierAdapter) Recover(ctx context.Context, c []state.Claim) error {
	close(a.entered)
	select {
	case <-a.release:
		return a.synthetic.Recover(ctx, c)
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestRunnerReadyWaitsForSuccessfulInventory(t *testing.T) {
	for _, fail := range []bool{false, true} {
		s, _ := store(t)
		a := &readyBarrierAdapter{synthetic: synthetic{committed: map[string]string{}, recoveryErr: fail}, entered: make(chan struct{}), release: make(chan struct{})}
		r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		<-a.entered
		select {
		case <-r.Ready():
			t.Fatal("ready before recovery")
		default:
		}
		close(a.release)
		if fail {
			if err := <-done; err == nil {
				t.Fatal("inventory failure accepted")
			}
			select {
			case <-r.Ready():
				t.Fatal("failed inventory published ready")
			default:
			}
		} else {
			select {
			case <-r.Ready():
			case <-time.After(time.Second):
				t.Fatal("successful inventory not published")
			}
			cancel()
			<-done
		}
		cancel()
	}
}
