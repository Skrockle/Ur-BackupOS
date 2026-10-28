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

func TestExitCodeDoesNotMeanSuccess(t *testing.T) {
	for _, exitError := range []bool{false, true} {
		t.Run(fmt.Sprint("exit-error-", exitError), func(t *testing.T) {
			s, _ := store(t)
			a := &synthetic{committed: map[string]string{}, executeErr: exitError, skipCommit: true}
			r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: time.Second}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			r.Run(ctx)
			snapshot, _ := s.Snapshot(context.Background())
			if snapshot.Jobs[0].State != "queued" {
				t.Fatal("absence did not schedule safe bounded retry")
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
	a := &blockingAdapter{synthetic: &synthetic{committed: map[string]string{}}}
	r := Runner{Store: s, Adapter: a, Workers: 2, OperationTimeout: time.Second}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	for ctx.Err() == nil {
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
		if complete == 12 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if a.execute.Load() != 12 || a.maximum.Load() != 2 {
		t.Fatalf("execution count/parallelism: %d / %d", a.execute.Load(), a.maximum.Load())
	}
}

func TestNonCooperativeAdapterKeepsWorkerAndLocks(t *testing.T) {
	s, _ := store(t)
	a := &blockingAdapter{synthetic: &synthetic{committed: map[string]string{}}, entered: make(chan struct{}, 1), release: make(chan struct{})}
	r := Runner{Store: s, Adapter: a, Workers: 1, OperationTimeout: 20 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case <-a.entered:
	case <-time.After(2 * time.Second):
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
