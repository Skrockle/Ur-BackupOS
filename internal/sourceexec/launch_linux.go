//go:build linux && amd64

package sourceexec

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/sourceguard"
	"ur-backupos/internal/strictjson"

	"golang.org/x/sys/unix"
)

// Command uses the common pinned-process owner. Callers own every descriptor
// until Wait and must apply the shared claim/secret/receipt gates independently.
func Command(ctx context.Context, launcher, engine, password, source, repository, scratch, control, guard *os.File, directory string) (*exec.Cmd, error) {
	cmd, e := nativeexec.Command(ctx, launcher, []*os.File{engine, password, source, repository, scratch, control, guard}, directory, []string{"run"})
	if e != nil {
		return nil, e
	}
	cmd.SysProcAttr.Pdeathsig = unix.SIGKILL
	return cmd, nil
}

// CommandOwned adds a private supervisor-only receipt writer at FD11.
func CommandOwned(ctx context.Context, launcher, engine, password, source, repository, scratch, control, guard, receipt *os.File, directory string) (*exec.Cmd, error) {
	cmd, e := nativeexec.Command(ctx, launcher, []*os.File{engine, password, source, repository, scratch, control, guard, receipt}, directory, []string{"run-owned"})
	if e != nil {
		return nil, e
	}
	cmd.SysProcAttr.Pdeathsig = unix.SIGKILL
	return cmd, nil
}
func RunOwned(ctx context.Context) int {
	var held unix.Stat_t
	flags, e := unix.FcntlInt(11, unix.F_GETFL, 0)
	if e != nil || flags&unix.O_ACCMODE != unix.O_WRONLY || unix.Fstat(11, &held) != nil || held.Mode&unix.S_IFMT != unix.S_IFIFO {
		return 126
	}
	for fd := 0; fd <= 10; fd++ {
		var other unix.Stat_t
		if unix.Fstat(fd, &other) == nil && other.Dev == held.Dev && other.Ino == held.Ino {
			return 126
		}
	}
	writer := os.NewFile(11, "supervisor-receipt")
	defer writer.Close()
	receipt := Receipt{Format: 1, Quiescent: true}
	code := run(ctx, &receipt)
	receipt.Exit = code
	data, e := json.Marshal(receipt)
	if e != nil || len(data) > MaxReceiptBytes {
		return 126
	}
	if n, e := writer.Write(data); e != nil || n != len(data) {
		return 126
	}
	return code
}

type roleError string

func (e roleError) Error() string { return string(e) }

type inherited struct{ files [11]*os.File }

func (f inherited) at(fd int) *os.File { return f.files[fd] }
func readOnly(fd int) bool {
	flags, e := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	return e == nil && flags&unix.O_ACCMODE == unix.O_RDONLY
}
func inheritedFiles() (inherited, error) {
	var f inherited
	fail := func(stage string) (inherited, error) { return f, roleError(stage) }
	if os.Geteuid() == 0 {
		return fail("uid")
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if unix.Capget(&header, &caps[0]) != nil {
		return fail("cap-query")
	}
	for _, cap := range caps {
		if cap.Effective != 0 || cap.Permitted != 0 {
			return fail("capabilities")
		}
	}
	// A login session may carry inert inheritable capabilities. Drop them on
	// this dedicated, locked launcher thread rather than accepting propagation.
	var empty [2]unix.CapUserData
	if unix.Capset(&header, &empty[0]) != nil || unix.Capget(&header, &caps[0]) != nil {
		return fail("capabilities")
	}
	for _, cap := range caps {
		if cap.Effective != 0 || cap.Permitted != 0 || cap.Inheritable != 0 {
			return fail("capabilities")
		}
	}
	if unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil {
		return fail("capabilities")
	}
	for fd := 0; fd <= 10; fd++ {
		var stat unix.Stat_t
		if unix.Fstat(fd, &stat) != nil {
			return fail(fmt.Sprintf("fd-%d", fd))
		}
		switch fd {
		case 0:
			if stat.Mode&unix.S_IFMT != unix.S_IFCHR || uint64(stat.Rdev) != unix.Mkdev(1, 3) || !readOnly(fd) {
				return fail(fmt.Sprintf("fd-%d", fd))
			}
		case 1, 2:
			flags, e := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
			if e != nil || stat.Mode&unix.S_IFMT != unix.S_IFIFO || flags&unix.O_ACCMODE != unix.O_WRONLY {
				return fail(fmt.Sprintf("fd-%d", fd))
			}
		case 5, 9:
			if stat.Mode&unix.S_IFMT != unix.S_IFIFO || !readOnly(fd) {
				return fail(fmt.Sprintf("fd-%d", fd))
			}
		case 6, 7, 8:
			if stat.Mode&unix.S_IFMT != unix.S_IFDIR || !readOnly(fd) {
				return fail(fmt.Sprintf("fd-%d", fd))
			}
		case 3, 4:
			if stat.Mode&unix.S_IFMT != unix.S_IFREG || !readOnly(fd) {
				return fail(fmt.Sprintf("fd-%d", fd))
			}
		case 10:
			flags, e := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
			if e != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || flags&unix.O_ACCMODE != unix.O_RDWR {
				return fail(fmt.Sprintf("fd-%d", fd))
			}
		}
		if fd >= 3 {
			f.files[fd] = os.NewFile(uintptr(fd), "source-role")
		}
	}
	self, e := os.Stat("/proc/self/exe")
	program, pe := f.at(3).Stat()
	if e != nil || pe != nil || !os.SameFile(self, program) || !privatefs.PrivateOwned(program) || program.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return fail("self")
	}
	for _, fd := range []int{7, 8, 10} {
		info, e := f.at(fd).Stat()
		if e != nil || !privatefs.PrivateOwned(info) {
			return fail("private-role")
		}
	}
	guard, e := os.Lstat("/proc/self/fd/8/source-exec.guard")
	held, he := f.at(10).Stat()
	if e != nil || he != nil || held.Size() != 0 || !os.SameFile(guard, held) || unix.Flock(10, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return fail("guard")
	}
	secret, se := f.at(5).Stat()
	control, ce := f.at(9).Stat()
	if se != nil || ce != nil || os.SameFile(secret, control) {
		return fail("pipe-alias")
	}
	if nativeexec.VerifyBinary(f.at(4), nativeexec.ResticLinuxAMD64Digest) != nil {
		return fail("engine-pin")
	}
	return f, nil
}

func sourceMatches(p Plan, f inherited) bool {
	canonical, e := filepath.EvalSymlinks(p.Profile.Root)
	if e != nil || canonical != p.Profile.Root {
		return false
	}
	current, e := os.Lstat(canonical)
	held, he := f.at(6).Stat()
	return e == nil && he == nil && current.IsDir() && os.SameFile(current, held)
}

type event struct {
	data []byte
	err  error
}

func events(ctx context.Context, file *os.File) <-chan event {
	channel := make(chan event, 1)
	go func() {
		defer close(channel)
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 4096), MaxPlanBytes+2)
		for scanner.Scan() {
			select {
			case channel <- event{data: append([]byte(nil), scanner.Bytes()...)}:
			case <-ctx.Done():
				return
			}
		}
		err := scanner.Err()
		if err == nil {
			err = io.EOF
		}
		select {
		case channel <- event{err: err}:
		case <-ctx.Done():
		}
	}()
	return channel
}

// Run supervises a single existing live-file dispatch. Its exit is NOT a
// backend receipt or authority to unlock/retry a shared job.
func Run(ctx context.Context) int { return run(ctx, nil) }
func run(ctx context.Context, receipt *Receipt) int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f, e := inheritedFiles()
	if e != nil {
		return reject("supervisor-roles-" + e.Error())
	}
	// Unknown inherited capabilities must not reach even the private worker
	// executable. Repeat the whitelist again before the final native exec.
	if markUnknownCloseOnExec() != nil {
		return reject("supervisor-descriptors")
	}
	// Register the inherited pipe with Go's poller so Close cancels its reader.
	controlFD, e := unix.FcntlInt(9, unix.F_DUPFD_CLOEXEC, 11)
	if e != nil {
		return 126
	}
	if unix.SetNonblock(controlFD, true) != nil {
		unix.Close(controlFD)
		return 126
	}
	control := os.NewFile(uintptr(controlFD), "source-control")
	lifetime, cancelReader := context.WithCancel(ctx)
	defer func() { cancelReader(); control.Close(); runtime.KeepAlive(f) }()
	stream := events(lifetime, control)
	initialTimer := time.NewTimer(HeartbeatWindow)
	defer initialTimer.Stop()
	var initial event
	select {
	case initial = <-stream:
	case <-initialTimer.C:
		return 125
	case <-ctx.Done():
		return 125
	}
	if initial.err != nil {
		return 126
	}
	observed := time.Now()
	p, e := DecodePlan(initial.data, observed)
	if e != nil || !sourceMatches(p, f) {
		return reject("supervisor-plan")
	}
	if receipt != nil {
		receipt.ExecutionID = p.Offer.ExecutionID
	}
	cutoff := startCutoff(p, observed)
	tick, e := captureStartTick(cutoff)
	if e != nil {
		return reject("supervisor-start-window")
	}
	frame, e := json.Marshal(workerStart{Plan: initial.data, StartTick: tick})
	if e != nil || len(frame) > MaxPlanBytes+1024 {
		return reject("supervisor-worker-frame")
	}
	started := time.Now()
	maximum := started.Add(time.Duration(p.MaximumMillis) * time.Millisecond)
	lease := started.Add(time.Until(p.Offer.LeaseUntil))
	lastLease := p.Offer.LeaseUntil
	heartbeatDeadline := started.Add(HeartbeatWindow)
	maxTimer, leaseTimer, heartbeatTimer := time.NewTimer(time.Until(maximum)), time.NewTimer(time.Until(lease)), time.NewTimer(HeartbeatWindow)
	defer maxTimer.Stop()
	defer leaseTimer.Stop()
	defer heartbeatTimer.Stop()
	request, writer, e := os.Pipe()
	if e != nil {
		return 126
	}
	defer request.Close()
	defer writer.Close()
	operation, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker, e := nativeexec.Command(operation, f.at(3), []*os.File{f.at(4), f.at(5), f.at(6), f.at(7), f.at(8), request, f.at(10)}, "/proc/self/fd/8", []string{"--worker"})
	if e != nil {
		return 126
	}
	worker.SysProcAttr.Pdeathsig = unix.SIGKILL
	worker.Stdout, worker.Stderr = os.Stdout, os.Stderr
	if !startPermitted(p, cutoff, time.Now()) {
		return reject("supervisor-start-window")
	}
	if receipt != nil {
		receipt.Started = true
		receipt.Quiescent = false
	}
	if e = worker.Start(); e != nil {
		return 126
	}
	request.Close()
	go func() { _, _ = writer.Write(frame); writer.Close() }()
	done := make(chan error, 1)
	go func() { done <- worker.Wait() }()
	stop := func() int {
		cancel()
		select {
		case <-done:
			// Unconfirmed quiescence is intentionally still an error.
			if !nativeexec.GroupQuiet(worker.Process.Pid) {
				return 125
			}
			if receipt != nil {
				receipt.Quiescent = true
			}
			return 125
		case <-time.After(4 * time.Second):
			return 125
		}
	}
	var sequence uint64
	lastHeartbeat := started.Add(-time.Second)
	validDeadline := func() bool {
		now := time.Now()
		return now.Before(maximum) && now.Before(lease) && now.Before(heartbeatDeadline)
	}
	for {
		select {
		case result := <-done:
			quiet := nativeexec.GroupQuiet(worker.Process.Pid)
			if receipt != nil {
				receipt.Quiescent = quiet
			}
			if !validDeadline() || !quiet {
				return 125
			}
			code := nativeexec.ExitCode(result)
			if code < 0 || code > 255 {
				return 125
			}
			return code
		case <-ctx.Done():
			return stop()
		case <-maxTimer.C:
			return stop()
		case <-leaseTimer.C:
			return stop()
		case <-heartbeatTimer.C:
			return stop()
		case frame, open := <-stream:
			if !open || frame.err != nil || !validDeadline() || time.Since(lastHeartbeat) < 100*time.Millisecond {
				return stop()
			}
			h, e := decodeHeartbeat(frame.data, p, sequence, lastLease, time.Now().UTC())
			if e != nil {
				return stop()
			}
			if h.LeaseUntil.After(lastLease) {
				lease = lease.Add(h.LeaseUntil.Sub(lastLease))
				leaseTimer.Reset(time.Until(lease))
				lastLease = h.LeaseUntil
			}
			sequence = h.Sequence
			lastHeartbeat = time.Now()
			heartbeatDeadline = lastHeartbeat.Add(HeartbeatWindow)
			heartbeatTimer.Reset(HeartbeatWindow)
		}
	}
}

func markUnknownCloseOnExec() error {
	if unix.CloseRange(11, uint(^uint32(0)), unix.CLOSE_RANGE_CLOEXEC) != nil {
		return ErrPlan
	}
	return nil
}
func closeForExec() error {
	if markUnknownCloseOnExec() != nil {
		return ErrPlan
	}
	unix.CloseOnExec(3)
	unix.CloseOnExec(9)
	return nil
}

// Worker is only the supervisor's private exec stage. Success never returns.
func Worker() int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f, e := inheritedFiles()
	if e != nil {
		return reject("worker-roles-" + e.Error())
	}
	parent, e := os.Stat(filepath.Join("/proc", strconv.Itoa(os.Getppid()), "exe"))
	self, se := f.at(3).Stat()
	if e != nil || se != nil || os.Getppid() <= 1 || !os.SameFile(parent, self) {
		return reject("worker-parent")
	}
	data, e := io.ReadAll(io.LimitReader(f.at(9), MaxPlanBytes+1025))
	if e != nil {
		return 126
	}
	var frame workerStart
	if len(data) > MaxPlanBytes+1024 || strictjson.Decode(data, &frame) != nil {
		return reject("worker-frame")
	}
	observed := time.Now()
	p, e := DecodePlan(frame.Plan, observed)
	if e != nil || !sourceMatches(p, f) {
		return reject("worker-plan")
	}
	cutoff := startCutoff(p, observed)
	args := arguments(p)
	env := []string{"PATH=/usr/bin:/bin", "HOME=/proc/self/fd/8", "TMPDIR=/proc/self/fd/8/tmp", "GOMAXPROCS=2", "TZ=UTC"}
	if closeForExec() != nil {
		return reject("worker-descriptors")
	}
	boundary := sourceguard.Files{Binary: f.at(4), Source: f.at(6), Repository: f.at(7), Runtime: f.at(8)}
	if sourceguard.SealForExec(boundary) != nil {
		return reject("worker-boundary")
	}
	if !startPermitted(p, cutoff, time.Now()) || !startTickPermitted(p, frame.StartTick) {
		return reject("worker-start-window")
	}
	err := unix.Exec("/proc/self/fd/4", args, env)
	runtime.KeepAlive(f)
	if err != nil {
		return 127
	}
	return 127
}

// All callers pass fixed source-code labels; no untrusted value is formatted.
func reject(stage string) int {
	fmt.Fprintln(os.Stderr, "source-launcher:", stage)
	return 126
}

// workerStart is private supervisor-to-worker framing, never an agent request.
// CLOCK_MONOTONIC shares one kernel timebase across both processes; retaining
// this cutoff prevents a clock rollback between stages from extending starts.
type workerStart struct {
	Plan      json.RawMessage `json:"plan"`
	StartTick int64           `json:"start_tick"`
}

func monotonicTick() (int64, error) {
	var ts unix.Timespec
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) != nil || ts.Nano() <= 0 {
		return 0, ErrPlan
	}
	return ts.Nano(), nil
}
func captureStartTick(cutoff time.Time) (int64, error) {
	if cutoff.IsZero() {
		return 0, nil
	}
	tick, err := monotonicTick()
	if err != nil {
		return 0, err
	}
	remaining := time.Until(cutoff)
	deadline := tick + int64(remaining)
	if remaining <= 0 || deadline <= tick {
		return 0, ErrPlan
	}
	return deadline, nil
}
func startTickPermitted(p Plan, deadline int64) bool {
	if p.StartBefore.IsZero() {
		return deadline == 0
	}
	tick, err := monotonicTick()
	return err == nil && deadline > 0 && tick < deadline
}
