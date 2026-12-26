//go:build linux && amd64

package sourceexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restoreview"
	"ur-backupos/internal/sourceguard"
	"ur-backupos/internal/strictjson"
)

// CommandRestoreOwned changes only the fixed private mode and FD6 target role.
// It grants no claim, point, secret, target creation or restore commit authority.
func CommandRestoreOwned(ctx context.Context, launcher, engine, password, target, repository, scratch, control, guard, receipt *os.File, directory string) (*exec.Cmd, error) {
	cmd, err := nativeexec.Command(ctx, launcher, []*os.File{engine, password, target, repository, scratch, control, guard, receipt}, directory, []string{"restore-owned"})
	if err != nil {
		return nil, err
	}
	cmd.SysProcAttr.Pdeathsig = unix.SIGKILL
	return cmd, nil
}
func heldDigest(root *os.Root, name string, maximum int, want string) bool {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !privatefs.PrivateOwned(info) || info.Size() < 1 || info.Size() > int64(maximum) {
		return false
	}
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() || !privatefs.PrivateOwned(actual) {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maximum)+1))
	if err != nil || len(data) > maximum {
		return false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) == want
}
func restoreMatches(p RestorePlan, f inherited) bool {
	target, err := f.at(6).Stat()
	if err != nil || !privatefs.PrivateOwned(target) {
		return false
	}
	identity, err := privatefs.DirectoryIdentity(target)
	if err != nil || identity != p.TargetIdentity {
		return false
	}
	if p.Channel {
		return channelMatches(p, f)
	}
	repository, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", f.at(7).Fd()))
	if err != nil {
		return false
	}
	defer repository.Close()
	return heldDigest(repository, "config", 64<<10, p.NativeConfigSHA256) && heldDigest(repository, filepath.Join("snapshots", p.SnapshotID), 2<<20, p.SnapshotDigest)
}

// channelMatches reads the pinned configuration and snapshot through the same
// channel the engine will use. A native object name is the SHA-256 of its
// content; SnapshotDigest stays the controller's own metadata digest.
func channelMatches(p RestorePlan, f inherited) bool {
	path := fmt.Sprintf("/proc/self/fd/%d/%s", f.at(7).Fd(), RestoreChannelName)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || !privatefs.PrivateOwned(info) {
		return false
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrPlan }}
	defer transport.CloseIdleConnections()
	for _, object := range []struct {
		path, digest string
		maximum      int64
	}{{"config", p.NativeConfigSHA256, 64 << 10}, {"snapshots/" + p.SnapshotID, p.SnapshotID, 2 << 20}} {
		response, err := client.Get("http://native.invalid/" + object.path)
		if err != nil {
			return false
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, object.maximum+1))
		response.Body.Close()
		sum := sha256.Sum256(data)
		if err != nil || response.StatusCode != http.StatusOK || int64(len(data)) > object.maximum || hex.EncodeToString(sum[:]) != object.digest {
			return false
		}
	}
	return true
}

// RestoreWorker is only the supervisor's fixed namespace exec stage. It must
// terminate on every setup failure; Enter never runs in the controller.
func RestoreWorker() int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f, err := inheritedMode(true)
	if err != nil {
		return reject("restore-worker-roles")
	}
	parentPID := os.Getppid()
	if parentPID <= 1 || !restoreParentSignal() {
		return reject("restore-worker-parent")
	}
	data, err := io.ReadAll(io.LimitReader(f.at(9), MaxPlanBytes+1025))
	if err != nil || len(data) > MaxPlanBytes+1024 {
		return reject("restore-worker-frame")
	}
	var frame workerStart
	if strictjson.Decode(data, &frame) != nil || frame.ParentPID != parentPID {
		return reject("restore-worker-frame")
	}
	observed := time.Now()
	p, err := DecodeRestorePlan(frame.Plan, observed)
	if err != nil || !restoreMatches(p, f) {
		return reject("restore-worker-plan")
	}
	timing := Plan{StartBefore: p.Offer.StartBefore}
	cutoff := startCutoff(timing, observed)
	repository, err := os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", f.at(7).Fd()))
	if err != nil {
		return reject("restore-worker-repository")
	}
	locks, err := repository.Open("locks")
	repository.Close()
	if err != nil {
		return reject("restore-worker-locks")
	}
	defer locks.Close()
	files := sourceguard.RestoreFiles{Binary: f.at(4), Target: f.at(6), Repository: f.at(7), Runtime: f.at(8), RepositoryLocks: locks}
	files, err = restoreview.Enter(files)
	if err != nil {
		return reject("restore-worker-view")
	}
	if closeForExec() != nil || sourceguard.SealRestoreForExec(files) != nil {
		return reject("restore-worker-boundary")
	}
	if os.Getppid() != frame.ParentPID || !restoreParentSignal() || !startPermitted(timing, cutoff, time.Now()) || !startTickPermitted(timing, frame.StartTick) {
		return reject("restore-worker-start-window")
	}
	args := restoreArguments(p)
	env := []string{"HOME=/scratch", "TMPDIR=/scratch", "PATH=/", "GOMAXPROCS=2", "TZ=UTC"}
	err = unix.Exec("/engine", args, env)
	runtime.KeepAlive(f)
	runtime.KeepAlive(files)
	if err != nil {
		return 127
	}
	return 127
}

func restoreParentSignal() bool {
	var signal uint32
	_, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, uintptr(unix.PR_GET_PDEATHSIG), uintptr(unsafe.Pointer(&signal)), 0, 0, 0, 0)
	runtime.KeepAlive(&signal)
	return errno == 0 && signal == uint32(unix.SIGKILL)
}
