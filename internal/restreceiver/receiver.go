// Package restreceiver owns a pinned append-only native receiver process.
// It creates no repositories, releases no secrets and grants no job completion.
package restreceiver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restgateway"
)

const Version = "0.14.0-ubos.1"
const LinuxAMD64Digest = "a6f15013b142666ca3d046b8d862b00a9651c3683900a54654633a56ecca6aff"

var ErrUnavailable = errors.New("qualified native receiver unavailable")
var ErrUncertain = errors.New("native receiver shutdown unconfirmed")

type Config struct {
	Binary, DataDirectory, RuntimeDirectory string
	QuotaBytes                              int64
}
type manifest struct {
	Format        int    `json:"format"`
	Version       string `json:"version"`
	Digest        string `json:"digest"`
	DataDirectory string `json:"data_directory"`
	QuotaBytes    int64  `json:"quota_bytes"`
}
type Receiver struct {
	config                          Config
	socket                          string
	command                         *exec.Cmd
	binary, runtimeGuard, dataGuard *os.File
	runtimeRoot, dataRoot           *os.Root
	cancel                          context.CancelFunc
	lifetime                        context.Context
	done                            chan struct{}
	mu                              sync.Mutex
	closed, released                bool
	closeError                      error
}

func privateDirectory(path string) bool {
	canonical, e := privatefs.Destination(filepath.Join(path, "checked-leaf"))
	if e != nil || canonical != filepath.Join(path, "checked-leaf") {
		return false
	}
	info, e := os.Lstat(path)
	return e == nil && info.IsDir() && privatefs.PrivateOwned(info)
}
func contains(parent, child string) bool {
	rel, e := filepath.Rel(parent, child)
	return e == nil && (rel == "." || rel != ".." && !(len(rel) > 3 && rel[:3] == ".."+string(filepath.Separator)))
}
func Initialize(ctx context.Context, c Config) (*Receiver, error) { return open(ctx, c, true) }
func Open(ctx context.Context, c Config) (*Receiver, error)       { return open(ctx, c, false) }
func open(ctx context.Context, c Config, create bool) (result *Receiver, err error) {
	if !nativeexec.Supported() || ctx.Err() != nil || c.QuotaBytes < 16<<20 || c.QuotaBytes > 1<<50 || !filepath.IsAbs(c.DataDirectory) || filepath.Clean(c.DataDirectory) != c.DataDirectory || !privateDirectory(c.DataDirectory) || !filepath.IsAbs(c.RuntimeDirectory) || filepath.Clean(c.RuntimeDirectory) != c.RuntimeDirectory || contains(c.DataDirectory, c.RuntimeDirectory) || contains(c.RuntimeDirectory, c.DataDirectory) {
		return nil, ErrUnavailable
	}
	destination, e := privatefs.Destination(c.RuntimeDirectory)
	if e != nil || destination != c.RuntimeDirectory {
		return nil, ErrUnavailable
	}
	binary, e := nativeexec.OpenBinary(c.Binary, LinuxAMD64Digest)
	if e != nil {
		return nil, ErrUnavailable
	}
	r := &Receiver{config: c, binary: binary, done: make(chan struct{})}
	// Before process launch every retained resource can be released directly.
	launched := false
	defer func() {
		if err != nil {
			if launched {
				err = errors.Join(err, r.Close())
			} else {
				r.release()
			}
		}
	}()
	record := manifest{1, Version, LinuxAMD64Digest, c.DataDirectory, c.QuotaBytes}
	data, e := json.Marshal(record)
	if e != nil {
		return nil, ErrUnavailable
	}
	if create {
		if e = os.Mkdir(c.RuntimeDirectory, 0o700); e != nil {
			return nil, ErrUnavailable
		}
		if e = privatefs.CreateBundle(filepath.Join(c.RuntimeDirectory, "config"), "rest-receiver-v1", map[string][]byte{"binding.json": data}); e != nil {
			return nil, ErrUnavailable
		}
		if e = os.Mkdir(filepath.Join(c.RuntimeDirectory, "tmp"), 0o700); e != nil {
			return nil, ErrUnavailable
		}
		if privatefs.SyncDirectory(c.RuntimeDirectory) != nil {
			return nil, ErrUnavailable
		}
	}
	if !privateDirectory(c.RuntimeDirectory) || !privateDirectory(filepath.Join(c.RuntimeDirectory, "tmp")) {
		return nil, ErrUnavailable
	}
	bundle, e := privatefs.ReadBundle(filepath.Join(c.RuntimeDirectory, "config"), "rest-receiver-v1", []string{"binding.json"})
	if e != nil || string(bundle["binding.json"]) != string(data) {
		return nil, ErrUnavailable
	}
	r.runtimeRoot, e = os.OpenRoot(c.RuntimeDirectory)
	if e != nil {
		return nil, ErrUnavailable
	}
	r.runtimeGuard, e = privatefs.Lock(r.runtimeRoot, "owner.lock")
	if e != nil {
		return nil, ErrUnavailable
	}
	r.dataRoot, e = os.OpenRoot(c.DataDirectory)
	if e != nil {
		return nil, ErrUnavailable
	}
	r.dataGuard, e = privatefs.Lock(r.dataRoot, ".urbackupos-receiver.lock")
	if e != nil {
		return nil, ErrUnavailable
	}
	r.socket = filepath.Join(c.RuntimeDirectory, "receiver.sock")
	if len(r.socket) > 100 {
		return nil, ErrUnavailable
	}
	if e = removeStaleSocket(r.socket); e != nil {
		return nil, e
	}
	processCtx, cancel := context.WithCancel(ctx)
	r.cancel = cancel
	r.lifetime = processCtx
	args := []string{"--path", c.DataDirectory, "--listen", "unix:" + r.socket, "--proxy-auth-username", restgateway.NativeIdentityHeader, "--private-repos", "--append-only", "--max-size", strconv.FormatInt(c.QuotaBytes, 10)}
	r.command, e = nativeexec.Command(processCtx, r.binary, []*os.File{r.runtimeGuard, r.dataGuard}, c.RuntimeDirectory, args)
	if e != nil {
		cancel()
		return nil, ErrUnavailable
	}
	r.command.Stdout = io.Discard
	r.command.Stderr = io.Discard
	if e = r.command.Start(); e != nil {
		cancel()
		return nil, ErrUnavailable
	}
	launched = true
	go func() { r.command.Wait(); close(r.done) }()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ErrUnavailable
		case <-r.done:
			return nil, ErrUnavailable
		case <-timer.C:
			return nil, ErrUnavailable
		case <-ticker.C:
			info, e := os.Lstat(r.socket)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil || info.Mode()&os.ModeSocket == 0 {
				return nil, ErrUnavailable
			}
			// Only our newly launched process can create this leaf in the guarded
			// private runtime. Tighten its initial umask-derived mode before exposure.
			if e = os.Chmod(r.socket, 0o600); e != nil {
				return nil, ErrUnavailable
			}
			actual, e := os.Lstat(r.socket)
			if e != nil || !os.SameFile(info, actual) || !privatefs.PrivateOwned(actual) {
				return nil, ErrUnavailable
			}
			select {
			case <-r.done:
				return nil, ErrUnavailable
			default:
			}
			if ctx.Err() != nil {
				return nil, ErrUnavailable
			}
			return r, nil
		}
	}
}
func removeStaleSocket(path string) error {
	info, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil || info.Mode()&os.ModeSocket == 0 || !privatefs.PrivateOwned(info) {
		return ErrUnavailable
	}
	connection, e := net.DialTimeout("unix", path, 100*time.Millisecond)
	if e == nil {
		connection.Close()
		return ErrUnavailable
	}
	if !errors.Is(e, syscall.ECONNREFUSED) && !errors.Is(e, os.ErrNotExist) {
		return ErrUnavailable
	}
	if e = os.Remove(path); e != nil {
		return ErrUnavailable
	}
	return privatefs.SyncDirectory(filepath.Dir(path))
}
func (r *Receiver) Socket() string        { return r.socket }
func (r *Receiver) Done() <-chan struct{} { return r.done }
func (r *Receiver) Available() bool {
	if r == nil || r.lifetime == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.lifetime.Err() != nil {
		return false
	}
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}
func (r *Receiver) release() error {
	var e error
	for _, file := range []*os.File{r.binary, r.runtimeGuard, r.dataGuard} {
		if file != nil {
			e = errors.Join(e, file.Close())
		}
	}
	for _, root := range []*os.Root{r.runtimeRoot, r.dataRoot} {
		if root != nil {
			e = errors.Join(e, root.Close())
		}
	}
	return e
}
func (r *Receiver) Close() error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		r.cancel()
	}
	r.mu.Unlock()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
		return ErrUncertain
	}
	if r.command.ProcessState == nil || !nativeexec.GroupQuiet(r.command.Process.Pid) {
		return ErrUncertain
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.released {
		r.released = true
		r.closeError = r.release()
	}
	return r.closeError
}

// ProcessID is diagnostic only; it grants no authority to signal or unlock.
func (r *Receiver) ProcessID() int { return r.command.Process.Pid }

// Configuration is an immutable copy containing no secret values.
func (r *Receiver) Configuration() Config { return r.config }
