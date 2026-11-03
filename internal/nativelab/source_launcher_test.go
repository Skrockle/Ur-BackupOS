//go:build linux && amd64

package nativelab

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/sourceprofile"

	"golang.org/x/sys/unix"
)

type launcherFixture struct {
	l                                            nativeLab
	launcher, engine, root, repo, scratch, guard *os.File
	directory, profileDir                        string
	plan                                         sourceexec.Plan
}

func newSourceLauncher(t *testing.T) launcherFixture {
	t.Helper()
	l := newLab(t)
	path, digest := os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN"), os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256")
	if path == "" || digest == "" {
		t.Skip("explicit qualified source launcher build and SHA256 required")
	}
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	launcher, e := nativeexec.OpenBinary(path, digest)
	must(e)
	t.Cleanup(func() { launcher.Close() })
	engine, e := nativeexec.OpenBinary(l.bin, resticDigest)
	must(e)
	t.Cleanup(func() { engine.Close() })
	source := filepath.Join(l.root, "source[one]")
	must(os.Rename(filepath.Join(l.root, "source"), source))
	for _, directory := range []string{"cache", "cache-copy"} {
		must(os.Mkdir(filepath.Join(source, directory), 0o700))
	}
	for name, content := range map[string]string{"kept.txt": "synthetic-kept", "cache/private.txt": "synthetic-excluded", "cache-copy/kept.txt": "synthetic-not-prefix-excluded"} {
		must(os.WriteFile(filepath.Join(source, name), []byte(content), 0o600))
	}
	l.run(t, 0, "init", "--repository-version", "2")
	directory := filepath.Join(l.root, "source-runtime")
	must(os.Mkdir(directory, 0o700))
	must(os.Mkdir(filepath.Join(directory, "tmp"), 0o700))
	runtimeRoot, e := os.OpenRoot(directory)
	must(e)
	t.Cleanup(func() { runtimeRoot.Close() })
	guard, e := privatefs.Lock(runtimeRoot, "source-exec.guard")
	must(e)
	t.Cleanup(func() { guard.Close() })
	profile := sourceprofile.Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: source, Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}, ExcludePaths: []string{"cache"}}
	binding := agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}
	bundle := filepath.Join(l.root, "source-profile")
	protected := []string{l.repo, directory, path, l.bin}
	must(sourceprofile.Initialize(bundle, profile, binding, protected))
	profileHandle, e := sourceprofile.Open(bundle, binding, protected)
	must(e)
	t.Cleanup(func() { profileHandle.Close() })
	root, e := profileHandle.DuplicateRootForExec()
	must(e)
	t.Cleanup(func() { root.Close() })
	repo, e := os.Open(l.repo)
	must(e)
	t.Cleanup(func() { repo.Close() })
	scratch, e := os.Open(directory)
	must(e)
	t.Cleanup(func() { scratch.Close() })
	plan := sourceexec.Plan{Format: 1, Profile: profile, Binding: binding, MaximumMillis: 60000, Offer: agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "job", ExecutionID: strings.Repeat("a", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "backup", LeaseUntil: time.Now().Add(time.Minute).UTC()}}
	return launcherFixture{l: l, launcher: launcher, engine: engine, root: root, repo: repo, scratch: scratch, guard: guard, directory: directory, profileDir: bundle, plan: plan}
}

func (f launcherFixture) command(t *testing.T, mutate ...func(*exec.Cmd)) (*invocation, *os.File, chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	c, e := f.l.command(ctx, "version")
	if e != nil {
		cancel()
		t.Fatal(e)
	}
	reader, writer, e := os.Pipe()
	if e != nil {
		cancel()
		t.Fatal(e)
	}
	c.cmd, e = sourceexec.Command(ctx, f.launcher, f.engine, c.reader, f.root, f.repo, f.scratch, reader, f.guard, f.directory)
	if e != nil {
		cancel()
		t.Fatal(e)
	}
	c.cmd.Stdout, c.cmd.Stderr = c.out, c.stderr
	if os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_RACE") == "1" {
		c.cmd.Env = append(c.cmd.Env, "GORACE=atexit_sleep_ms=0")
	}
	for _, change := range mutate {
		change(c.cmd)
	}
	if e = c.cmd.Start(); e != nil {
		cancel()
		t.Fatal("actual source launcher start failed")
	}
	reader.Close()
	done := make(chan error, 1)
	go func() { done <- c.cmd.Wait() }()
	t.Cleanup(func() {
		cancel()
		writer.Close()
		reader.Close()
		c.reader.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("source launcher Wait unconfirmed")
		}
	})
	return c, writer, done
}

func launcherWait(t *testing.T, done chan error, want int) {
	t.Helper()
	select {
	case e := <-done:
		done <- e
		if code := nativeexec.ExitCode(e); code != want {
			t.Fatalf("source launcher exit %d want %d (output withheld)", code, want)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("source launcher did not terminate")
	}
}

func TestNativeSourceLauncherWholeRootLiteralExclusionAndRestore(t *testing.T) {
	f := newSourceLauncher(t)
	want, e := manifest(f.plan.Profile.Root)
	if e != nil {
		t.Fatal(e)
	}
	for path := range want {
		if path == "cache" || strings.HasPrefix(path, "cache/") {
			delete(want, path)
		}
	}
	client, _ := metadataAgent(t, f.l, f.plan.Offer)
	watch, e := client.Watch(context.Background(), f.plan.Offer, 30*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer watch.Close()
	c, writer, done := f.command(t)
	t.Cleanup(func() {
		stages := []string{"supervisor-plan", "worker-parent", "worker-plan", "worker-descriptors", "worker-boundary"}
		for _, prefix := range []string{"supervisor-roles-", "worker-roles-"} {
			for _, role := range []string{"uid", "cap-query", "capabilities", "self", "private-role", "guard", "pipe-alias", "engine-pin", "fd-0", "fd-1", "fd-2", "fd-3", "fd-4", "fd-5", "fd-6", "fd-7", "fd-8", "fd-9", "fd-10"} {
				stages = append(stages, prefix+role)
			}
		}
		for _, stage := range stages {
			if strings.Contains(string(c.stderr.Bytes()), "source-launcher: "+stage+"\n") {
				t.Log("closed startup diagnostic:", stage)
			}
		}
	})
	feedCtx, cancelFeed := context.WithCancel(watch.Context())
	defer cancelFeed()
	feedDone := make(chan error, 1)
	go func() {
		feedDone <- sourceexec.Feed(feedCtx, writer, f.plan, watch.CurrentOffer)
	}()
	launcherWait(t, done, 0)
	cancelFeed()
	<-feedDone
	summary, e := parseSummary(c.out.Bytes())
	if e != nil || summary.TotalFiles != 2 {
		t.Fatal("source launcher backup summary rejected", e)
	}
	var points []snapshot
	if e := json.Unmarshal(f.l.run(t, 0, "snapshots"), &points); e != nil {
		t.Fatal("source launcher inventory rejected")
	}
	if len(points) != 1 || points[0].ID != summary.SnapshotID || !nativeID(points[0].Tree) || points[0].Hostname != f.plan.Profile.SourceID || !reflect.DeepEqual(points[0].Paths, []string{f.plan.Profile.Root}) {
		t.Fatal("source launcher independent snapshot binding missing")
	}
	tags := map[string]bool{}
	for _, tag := range points[0].Tags {
		tags[tag] = true
	}
	if len(points[0].Tags) != 2 || len(tags) != 2 || !tags["urbackupos-source-v1"] || !tags["urbackupos-execution:"+f.plan.Offer.ExecutionID] {
		t.Fatal("source launcher execution tags differ")
	}
	if e = os.Rename(f.plan.Profile.Root, filepath.Join(f.l.root, "original-hidden")); e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(f.l.root, "launcher-restore")
	f.l.run(t, 0, "restore", summary.SnapshotID+":"+f.plan.Profile.Root, "--target", target, "--verify", "--overwrite", "never")
	got, e := manifest(target)
	if e != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("source launcher restore or literal exclusion differs", e)
	}
	f.l.run(t, 0, "check", "--read-data")
	t.Log("actual source launcher: pinned supervisor/worker/engine, whole root, literal exclusion with bracket root, independent snapshot and isolated restore passed")
}

func childrenOf(pid int) []int {
	var children []int
	paths, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", pid))
	for _, path := range paths {
		data, e := os.ReadFile(path)
		if e != nil {
			continue
		}
		for _, item := range strings.Fields(string(data)) {
			if child, e := strconv.Atoi(item); e == nil {
				children = append(children, child)
			}
		}
	}
	return children
}

func stopNativeWorker(t *testing.T, f launcherFixture, parent int) int {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	want, e := f.engine.Stat()
	if e != nil {
		t.Fatal(e)
	}
	for time.Now().Before(deadline) {
		locks, _ := os.ReadDir(filepath.Join(f.l.repo, "locks"))
		for _, pid := range childrenOf(parent) {
			got, e := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
			if e == nil && os.SameFile(want, got) && publishedNativeLock(locks) {
				pidfd, e := unix.PidfdOpen(pid, 0)
				if e != nil {
					continue
				}
				status, e := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
				if e != nil {
					unix.Close(pidfd)
					continue
				}
				fields := map[string]string{}
				for _, line := range strings.Split(string(status), "\n") {
					parts := strings.Fields(line)
					if len(parts) == 2 {
						fields[parts[0]] = parts[1]
					}
				}
				if fields["PPid:"] != strconv.Itoa(parent) {
					unix.Close(pidfd)
					continue
				}
				for _, cap := range []string{"CapInh:", "CapPrm:", "CapEff:", "CapAmb:"} {
					if fields[cap] != "0000000000000000" {
						unix.Close(pidfd)
						t.Fatal("native worker retained capabilities", cap)
					}
				}
				if fields["NoNewPrivs:"] != "1" {
					unix.Close(pidfd)
					t.Fatal("native worker can gain new privileges")
				}
				e = unix.PidfdSendSignal(pidfd, unix.SIGSTOP, nil, 0)
				if e != nil {
					unix.Close(pidfd)
					t.Fatal("native worker stop failed")
				}
				// Sending SIGSTOP does not confirm delivery. In particular,
				// /proc/exe can expose the new exec before CLOEXEC processing
				// finishes. Inspect content capabilities only after this
				// exact owned process has entered the confirmed group stop.
				stopped := false
				stopDeadline := time.Now().Add(time.Second)
				for time.Now().Before(stopDeadline) {
					data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
					if err != nil {
						break
					}
					state, observedParent := "", ""
					for _, line := range strings.Split(string(data), "\n") {
						parts := strings.Fields(line)
						if len(parts) >= 2 && parts[0] == "State:" {
							state = parts[1]
						}
						if len(parts) == 2 && parts[0] == "PPid:" {
							observedParent = parts[1]
						}
					}
					exe, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
					if state == "T" && observedParent == strconv.Itoa(parent) && err == nil && os.SameFile(want, exe) {
						stopped = true
						break
					}
					time.Sleep(time.Millisecond)
				}
				unix.Close(pidfd)
				if !stopped {
					t.Fatal("owned native worker stop was not confirmed")
				}
				return pid
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("actual engine with published native lock not observed before watchdog deadline")
	return 0
}

func TestNativeSourceLauncherIndependentStopsAndMalformedControl(t *testing.T) {
	f := newSourceLauncher(t)
	file, e := os.Create(filepath.Join(f.plan.Profile.Root, "large-synthetic.bin"))
	if e != nil {
		t.Fatal(e)
	}
	if e = file.Truncate(2 << 30); e != nil {
		file.Close()
		t.Fatal(e)
	}
	file.Close()
	for index, reason := range []string{"eof", "heartbeat", "lease", "maximum", "heartbeat-keeps-live", "controller-loss", "wrong-execution", "extra-descriptor", "supervisor-death"} {
		t.Run(reason, func(t *testing.T) {
			plan := f.plan
			plan.Offer.ExecutionID = fmt.Sprintf("%032x", index+1)
			plan.Offer.LeaseUntil = time.Now().Add(time.Minute).UTC()
			if reason == "lease" || reason == "heartbeat-keeps-live" {
				plan.Offer.LeaseUntil = time.Now().Add(3 * time.Second).UTC()
			}
			if reason == "maximum" {
				plan.MaximumMillis = 3000
			}
			var mutate []func(*exec.Cmd)
			var outside *os.File
			if reason == "extra-descriptor" {
				path := filepath.Join(f.l.root, "outside-capability")
				if e := os.WriteFile(path, []byte("synthetic-must-not-inherit"), 0o600); e != nil {
					t.Fatal(e)
				}
				var e error
				outside, e = os.Open(path)
				if e != nil {
					t.Fatal(e)
				}
				defer outside.Close()
				mutate = append(mutate, func(cmd *exec.Cmd) { cmd.ExtraFiles = append(cmd.ExtraFiles, outside) })
			}
			var unavailable func()
			var observed func() (agentwire.Offer, error)
			feedContext := context.Background()
			if reason == "controller-loss" {
				client, loss := metadataAgent(t, f.l, plan.Offer)
				unavailable = loss
				watch, e := client.Watch(context.Background(), plan.Offer, 30*time.Second)
				if e != nil {
					t.Fatal(e)
				}
				defer watch.Close()
				feedContext = watch.Context()
				observed = watch.CurrentOffer
			}
			c, writer, done := f.command(t, mutate...)
			started := time.Now()
			var cancelFeed context.CancelFunc
			var feedDone chan error
			if reason == "controller-loss" || reason == "maximum" || reason == "heartbeat-keeps-live" {
				if observed == nil {
					calls := 0
					observed = func() (agentwire.Offer, error) {
						current := plan.Offer
						calls++
						if reason == "heartbeat-keeps-live" && calls > 1 {
							current.LeaseUntil = time.Now().Add(10 * time.Second).UTC()
						}
						return current, nil
					}
				}
				var operation context.Context
				operation, cancelFeed = context.WithCancel(feedContext)
				defer cancelFeed()
				feedDone = make(chan error, 1)
				go func() { feedDone <- sourceexec.Feed(operation, writer, plan, observed) }()
			} else if e := json.NewEncoder(writer).Encode(plan); e != nil {
				t.Fatal(e)
			}
			worker := stopNativeWorker(t, f, c.cmd.Process.Pid)
			if outside != nil {
				forbidden, e := outside.Stat()
				if e != nil {
					t.Fatal(e)
				}
				descriptors, _ := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", worker))
				for _, path := range descriptors {
					if info, e := os.Stat(path); e == nil && os.SameFile(info, forbidden) {
						t.Fatalf("unexpected content descriptor reached native worker: fd %s", filepath.Base(path))
					}
				}
			}
			triggered := time.Now()
			switch reason {
			case "controller-loss":
				unavailable()
			case "heartbeat-keeps-live":
				select {
				case <-done:
					t.Fatal("confirmed heartbeats failed to extend local window and lease")
				case <-time.After(6 * time.Second):
				}
				triggered = time.Now()
				cancelFeed()
			case "extra-descriptor":
				writer.Close()
			case "eof":
				writer.Close()
			case "wrong-execution":
				json.NewEncoder(writer).Encode(sourceexec.Heartbeat{Format: 1, ExecutionID: strings.Repeat("f", 32), Sequence: 1, LeaseUntil: plan.Offer.LeaseUntil})
			case "supervisor-death":
				if e := c.cmd.Process.Kill(); e != nil {
					t.Fatal(e)
				}
			}
			if reason == "supervisor-death" {
				launcherWait(t, done, -1)
			} else {
				launcherWait(t, done, 125)
			}
			if reason == "heartbeat" {
				elapsed := time.Since(started)
				if elapsed < sourceexec.HeartbeatWindow-250*time.Millisecond || elapsed > sourceexec.HeartbeatWindow+time.Second {
					t.Fatal("heartbeat deadline outside qualified window", elapsed)
				}
			}
			if reason == "lease" || reason == "maximum" {
				if elapsed := time.Since(started); elapsed > 4*time.Second {
					t.Fatal("lease/maximum was masked by another stop timer", elapsed)
				}
			}
			if reason == "eof" || reason == "wrong-execution" || reason == "extra-descriptor" || reason == "controller-loss" || reason == "heartbeat-keeps-live" || reason == "supervisor-death" {
				if elapsed := time.Since(triggered); elapsed > 2*time.Second {
					t.Fatal("explicit stop was masked by heartbeat timeout", elapsed)
				}
			}
			if cancelFeed != nil {
				cancelFeed()
				<-feedDone
			}
			deadline := time.Now().Add(3 * time.Second)
			for !nativeexec.GroupQuiet(worker) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if !nativeexec.GroupQuiet(worker) {
				t.Fatal("native worker group survived supervisor stop")
			}
			f.l.run(t, 0, "unlock")
			if len(f.l.snapshots(t)) != 0 {
				t.Fatal("stopped worker committed a snapshot")
			}
		})
	}
	t.Run("invalid-plan", func(t *testing.T) {
		_, writer, done := f.command(t)
		writer.Write([]byte("{\"format\":1,\"format\":1}\n"))
		launcherWait(t, done, 126)
	})
	f.l.run(t, 0, "check", "--read-data")
	t.Log("actual launcher: EOF, missing heartbeat, lease, fixed maximum, foreign execution, supervisor death after native exec, malformed plan; workers quiescent, no committed snapshot")
}

func TestNativeSourceLauncherRejectsInheritedAuthorityAliases(t *testing.T) {
	f := newSourceLauncher(t)
	path := filepath.Join(f.l.root, "synthetic-incorrect-capability")
	if e := os.WriteFile(path, []byte("synthetic-not-a-program-or-password-pipe"), 0o700); e != nil {
		t.Fatal(e)
	}
	readable, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer readable.Close()
	writable, e := os.OpenFile(path, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer writable.Close()
	for _, reason := range []string{"engine-pin", "writable-engine", "secret-file", "guard-type", "pipe-alias", "stdin-file", "stdout-file", "root-mismatch", "free-argument", "worker-bypass", "guard-path"} {
		t.Run(reason, func(t *testing.T) {
			plan := f.plan
			plan.Offer.LeaseUntil = time.Now().Add(time.Minute).UTC()
			if reason == "root-mismatch" {
				plan.Profile.Root = f.directory
			}
			if reason == "guard-path" {
				if e := os.Rename(filepath.Join(f.directory, "source-exec.guard"), filepath.Join(f.directory, "guard-hidden")); e != nil {
					t.Fatal(e)
				}
				defer os.Rename(filepath.Join(f.directory, "guard-hidden"), filepath.Join(f.directory, "source-exec.guard"))
			}
			_, writer, done := f.command(t, func(cmd *exec.Cmd) {
				switch reason {
				case "engine-pin":
					cmd.ExtraFiles[1] = readable
				case "writable-engine":
					cmd.ExtraFiles[1] = writable
				case "secret-file":
					cmd.ExtraFiles[2] = readable
				case "guard-type":
					cmd.ExtraFiles[7] = f.root
				case "pipe-alias":
					cmd.ExtraFiles[6] = cmd.ExtraFiles[2]
				case "stdin-file":
					cmd.Stdin = readable
				case "stdout-file":
					cmd.Stdout = writable
				case "free-argument":
					cmd.Args = append(cmd.Args, "--arbitrary-command")
				case "worker-bypass":
					cmd.Args[1] = "--worker"
				}
			})
			_ = json.NewEncoder(writer).Encode(plan)
			launcherWait(t, done, 126)
			if len(f.l.snapshots(t)) != 0 {
				t.Fatal("rejected authority input produced a snapshot")
			}
		})
	}
	t.Log("actual launcher rejected wrong pin, writable engine, secret/control aliases, inherited stdio files, wrong root/guard and free arguments without snapshots")
}

func TestNativeSourceLauncherRejectsExpiredStartWindow(t *testing.T) {
	f := newSourceLauncher(t)
	f.plan.StartBefore = time.Now().Add(-time.Second).UTC()
	f.plan.Offer.StartBefore = f.plan.StartBefore
	_, writer, done := f.command(t)
	if err := json.NewEncoder(writer).Encode(f.plan); err != nil {
		t.Fatal(err)
	}
	// Keep the control pipe open: rejection must be the plan boundary, not EOF.
	launcherWait(t, done, 126)
	if len(f.l.snapshots(t)) != 0 {
		t.Fatal("expired start window produced native snapshot")
	}
	locks, err := os.ReadDir(filepath.Join(f.l.repo, "locks"))
	if err != nil || len(locks) != 0 {
		t.Fatal("expired start window left native locks", err)
	}
}

func TestNativeSourceLauncherStartWindowDoesNotCancelRunningBackup(t *testing.T) {
	f := newSourceLauncher(t)
	file, err := os.Create(filepath.Join(f.plan.Profile.Root, "large-synthetic.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(2 << 30); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	f.plan.StartBefore = time.Now().Add(3 * time.Second).UTC()
	f.plan.Offer.StartBefore = f.plan.StartBefore
	c, writer, done := f.command(t)
	feedCtx, cancel := context.WithCancel(context.Background())
	feedDone := make(chan error, 1)
	go func() {
		feedDone <- sourceexec.Feed(feedCtx, writer, f.plan, func() (agentwire.Offer, error) { return f.plan.Offer, nil })
	}()
	t.Cleanup(func() { cancel(); <-feedDone })
	worker := stopNativeWorker(t, f, c.cmd.Process.Pid)
	if !time.Now().Before(f.plan.StartBefore) {
		t.Fatal("engine was not observed inside start window")
	}
	pidfd, err := unix.PidfdOpen(worker, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pidfd)
	// Signal only this stopped test-owned engine. Parent watchdog remains live.
	time.Sleep(time.Until(f.plan.StartBefore) + 250*time.Millisecond)
	select {
	case result := <-done:
		done <- result
		t.Fatal("running backup stopped at start-window close")
	default:
	}
	if err = unix.PidfdSendSignal(pidfd, unix.SIGCONT, nil, 0); err != nil {
		t.Fatal(err)
	}
	launcherWait(t, done, 0)
	summary, err := parseSummary(c.out.Bytes())
	if err != nil || !nativeID(summary.SnapshotID) {
		t.Fatal("no native completion after window close", err)
	}
	var points []snapshot
	if err = json.Unmarshal(f.l.run(t, 0, "snapshots"), &points); err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 || points[0].ID != summary.SnapshotID || !nativeID(points[0].Tree) || points[0].Hostname != f.plan.Profile.SourceID || !reflect.DeepEqual(points[0].Paths, []string{f.plan.Profile.Root}) {
		t.Fatal("independent inventory differs after window close")
	}
	t.Log("actual native engine started before deadline and completed after deadline under live heartbeat supervision")
}

func TestNativeOwnedReceiptStaysOutsideEngineAndConfirmsStop(t *testing.T) {
	f := newSourceLauncher(t)
	file, err := os.Create(filepath.Join(f.plan.Profile.Root, "large-owned-receipt.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(2 << 30); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	receiptRead, receiptWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer receiptRead.Close()
	defer receiptWrite.Close()
	protected, err := receiptWrite.Stat()
	if err != nil {
		t.Fatal(err)
	}
	c, control, done := f.command(t, func(cmd *exec.Cmd) { cmd.Args[1] = "run-owned"; cmd.ExtraFiles = append(cmd.ExtraFiles, receiptWrite) })
	receiptWrite.Close()
	feedCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	feedDone := make(chan error, 1)
	go func() {
		feedDone <- sourceexec.Feed(feedCtx, control, f.plan, func() (agentwire.Offer, error) { return f.plan.Offer, nil })
	}()
	t.Cleanup(func() { cancel(); <-feedDone })
	worker := stopNativeWorker(t, f, c.cmd.Process.Pid)
	heldGuard, err := f.guard.Stat()
	if err != nil {
		t.Fatal(err)
	}
	nativeGuard, err := os.Stat(fmt.Sprintf("/proc/%d/fd/10", worker))
	if err != nil || !os.SameFile(heldGuard, nativeGuard) {
		t.Fatal("native engine lost cooperative scratch guard", err)
	}
	descriptors, err := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", worker))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range descriptors {
		if info, err := os.Stat(path); err == nil && os.SameFile(info, protected) {
			t.Fatal("private supervisor receipt writer reached engine")
		}
	}
	cancel()
	launcherWait(t, done, 125)
	if err = receiptRead.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(io.LimitReader(receiptRead, sourceexec.MaxReceiptBytes+1))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := sourceexec.DecodeReceipt(data, f.plan.Offer.ExecutionID, 125)
	if err != nil || !receipt.Started || !receipt.Quiescent {
		t.Fatal("qualified supervisor did not confirm actual stop", err)
	}
	if !nativeexec.GroupQuiet(worker) {
		t.Fatal("receipt preceded actual process group end")
	}
	f.l.run(t, 0, "unlock")
	if len(f.l.snapshots(t)) != 0 {
		t.Fatal("stopped receipt committed snapshot")
	}
	t.Log("private receipt writer absent from stopped native engine; EOF caused qualified Wait/group quiescence and bounded exclusive receipt, no snapshot")
}

func TestNativeOwnedReceiptRejectsStdoutAlias(t *testing.T) {
	f := newSourceLauncher(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	_, _, done := f.command(t, func(cmd *exec.Cmd) {
		cmd.Args[1] = "run-owned"
		cmd.ExtraFiles = append(cmd.ExtraFiles, writer)
		cmd.Stdout = writer
	})
	writer.Close()
	launcherWait(t, done, 126)
	if err = reader.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(io.LimitReader(reader, sourceexec.MaxReceiptBytes+1))
	if err != nil || len(data) != 0 {
		t.Fatal("aliased receipt pipe became trusted output", err)
	}
	if len(f.l.snapshots(t)) != 0 {
		t.Fatal("aliased receipt launched backup")
	}
}

func TestNativeOwnedReceiptExpiredWindowProvesNoWorker(t *testing.T) {
	f := newSourceLauncher(t)
	f.plan.StartBefore = time.Now().Add(-time.Second).UTC()
	f.plan.Offer.StartBefore = f.plan.StartBefore
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	_, control, done := f.command(t, func(cmd *exec.Cmd) { cmd.Args[1] = "run-owned"; cmd.ExtraFiles = append(cmd.ExtraFiles, writer) })
	writer.Close()
	if err = json.NewEncoder(control).Encode(f.plan); err != nil {
		t.Fatal(err)
	}
	launcherWait(t, done, 126)
	if err = reader.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(io.LimitReader(reader, sourceexec.MaxReceiptBytes+1))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := sourceexec.DecodeReceipt(data, f.plan.Offer.ExecutionID, 126)
	if err != nil || receipt.Started || !receipt.Quiescent {
		t.Fatal("expired plan lost explicit no-worker proof", err)
	}
	if len(f.l.snapshots(t)) != 0 {
		t.Fatal("expired owned plan created snapshot")
	}
}

func publishedNativeLock(entries []os.DirEntry) bool {
	for _, entry := range entries {
		decoded, err := hex.DecodeString(entry.Name())
		if err == nil && len(decoded) == 32 && hex.EncodeToString(decoded) == entry.Name() && entry.Type().IsRegular() {
			return true
		}
	}
	return false
}
