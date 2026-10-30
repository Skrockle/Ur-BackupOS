//go:build linux && amd64

package sourceexec

import (
	"bufio"
	"bytes"
	"context"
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
func Run(ctx context.Context) int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f, e := inheritedFiles()
	if e != nil {
		return reject("supervisor-roles-" + e.Error())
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
	p, e := DecodePlan(initial.data, time.Now().UTC())
	if e != nil || !sourceMatches(p, f) {
		return reject("supervisor-plan")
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
	if e = worker.Start(); e != nil {
		return 126
	}
	request.Close()
	go func() { _, _ = writer.Write(append(initial.data, '\n')); writer.Close() }()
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
			if !validDeadline() || !nativeexec.GroupQuiet(worker.Process.Pid) {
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

func closeForExec() error {
	if unix.CloseRange(11, uint(^uint32(0)), unix.CLOSE_RANGE_CLOEXEC) != nil {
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
	data, e := io.ReadAll(io.LimitReader(f.at(9), MaxPlanBytes+2))
	if e != nil {
		return 126
	}
	p, e := DecodePlan(bytes.TrimSuffix(data, []byte{'\n'}), time.Now().UTC())
	if e != nil || !sourceMatches(p, f) {
		return reject("worker-plan")
	}
	args := arguments(p)
	env := []string{"PATH=/usr/bin:/bin", "HOME=/proc/self/fd/8", "TMPDIR=/proc/self/fd/8/tmp", "GOMAXPROCS=2", "TZ=UTC"}
	if closeForExec() != nil {
		return reject("worker-descriptors")
	}
	boundary := sourceguard.Files{Binary: f.at(4), Source: f.at(6), Repository: f.at(7), Runtime: f.at(8)}
	if sourceguard.SealForExec(boundary) != nil {
		return reject("worker-boundary")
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
