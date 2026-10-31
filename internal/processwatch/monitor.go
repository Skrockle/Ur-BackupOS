package processwatch

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"time"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/nativeexec"
)

type Frame struct {
	Data []byte
	Err  error
}

// Frames owns only its reader goroutine. The launcher closes file on return or
// cancellation, so a blocked read cannot retain a live supervisor callback.
func Frames(ctx context.Context, file *os.File, maximum int) <-chan Frame {
	channel := make(chan Frame, 1)
	go func() {
		defer close(channel)
		if file == nil || maximum < 1 || maximum > 1<<20 {
			channel <- Frame{Err: ErrProtocol}
			return
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 4096), maximum+2)
		for scanner.Scan() {
			if len(scanner.Bytes()) > maximum {
				select {
				case channel <- Frame{Err: ErrProtocol}:
				case <-ctx.Done():
				}
				return
			}
			select {
			case channel <- Frame{Data: append([]byte(nil), scanner.Bytes()...)}:
			case <-ctx.Done():
				return
			}
		}
		err := scanner.Err()
		if err == nil {
			err = io.EOF
		}
		select {
		case channel <- Frame{Err: err}:
		case <-ctx.Done():
		}
	}()
	return channel
}

type Limits struct {
	ExecutionID   string
	Started       time.Time
	LeaseUntil    time.Time
	MaximumMillis int64
}

// Run starts exactly the already prepared native child and owns its single Wait.
// The caller must retain the creating OS thread and every descriptor through Run.
// cancel must terminate the child's qualified process group; no detached command
// or unqualified cancellation is accepted as proof by this helper.
func Run(ctx context.Context, worker *exec.Cmd, cancel func(), stream <-chan Frame, limits Limits, afterStart func()) Receipt {
	receipt := Receipt{Format: 1, ExecutionID: limits.ExecutionID, Quiescent: true, Exit: 126}
	now := time.Now()
	if !qualifiedGroup(worker) || cancel == nil || !backuptags.ValidRandom(limits.ExecutionID) || limits.Started.IsZero() || limits.Started.After(now) || limits.MaximumMillis < 1 || limits.MaximumMillis > int64(7*24*time.Hour/time.Millisecond) || limits.LeaseUntil.After(now.Add(10*time.Minute)) {
		return receipt
	}
	maximum := limits.Started.Add(time.Duration(limits.MaximumMillis) * time.Millisecond)
	lease := limits.Started.Add(limits.LeaseUntil.Sub(limits.Started))
	lastLease := limits.LeaseUntil
	heartbeatDeadline := limits.Started.Add(HeartbeatWindow)
	validDeadline := func() bool {
		at := time.Now()
		return at.Before(maximum) && at.Before(lease) && at.Before(heartbeatDeadline)
	}
	if ctx.Err() != nil || !validDeadline() {
		receipt.Exit = 125
		return receipt
	}
	maxTimer, leaseTimer, heartbeatTimer := time.NewTimer(time.Until(maximum)), time.NewTimer(time.Until(lease)), time.NewTimer(time.Until(heartbeatDeadline))
	defer maxTimer.Stop()
	defer leaseTimer.Stop()
	defer heartbeatTimer.Stop()
	receipt.Started = true
	receipt.Quiescent = false
	if err := worker.Start(); err != nil {
		return receipt
	}
	if afterStart != nil {
		afterStart()
	}
	done := make(chan error, 1)
	go func() { done <- worker.Wait() }()
	stop := func() Receipt {
		cancel()
		receipt.Exit = 125
		select {
		case <-done:
			receipt.Quiescent = nativeexec.GroupQuiet(worker.Process.Pid)
		case <-time.After(4 * time.Second):
		}
		return receipt
	}
	var sequence uint64
	lastHeartbeat := limits.Started.Add(-time.Second)
	for {
		select {
		case result := <-done:
			receipt.Quiescent = nativeexec.GroupQuiet(worker.Process.Pid)
			receipt.Exit = 125
			if validDeadline() && receipt.Quiescent {
				code := nativeexec.ExitCode(result)
				if code >= 0 && code <= 255 {
					receipt.Exit = code
				}
			}
			return receipt
		case <-ctx.Done():
			return stop()
		case <-maxTimer.C:
			return stop()
		case <-leaseTimer.C:
			return stop()
		case <-heartbeatTimer.C:
			return stop()
		case frame, open := <-stream:
			if !open || frame.Err != nil || !validDeadline() || time.Since(lastHeartbeat) < 100*time.Millisecond {
				return stop()
			}
			h, err := DecodeHeartbeat(frame.Data, limits.ExecutionID, sequence, lastLease, time.Now().UTC())
			if err != nil {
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
