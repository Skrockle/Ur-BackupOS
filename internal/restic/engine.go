package restic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
)

type boundedOutput struct {
	bytes.Buffer
	cancel func()
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maxOutput {
		if b.cancel != nil {
			b.cancel()
		}
		return 0, ErrProtocol
	}
	return b.Buffer.Write(p)
}

type nativeResult struct {
	Stdout         []byte
	Exit           int
	Started, Quiet bool
}
type engine struct {
	binary, guard *os.File
	runtime       string
}

func openEngine(binary, runtimeDir string, guard *os.File) (*engine, error) {
	if !platformSupported() {
		return nil, ErrUnavailable
	}
	f, err := nativeexec.OpenBinary(binary, LinuxAMD64Digest)
	if err != nil {
		return nil, ErrUnavailable
	}
	return &engine{f, guard, runtimeDir}, nil
}
func (e *engine) invoke(ctx context.Context, b Binding, password []byte, startBefore time.Time, args ...string) (nativeResult, error) {
	return e.invokeOutput(ctx, b, password, startBefore, nil, args...)
}

func (e *engine) invokeOutput(ctx context.Context, b Binding, password []byte, startBefore time.Time, output io.Writer, args ...string) (nativeResult, error) {
	failed := nativeResult{Exit: -1, Quiet: true}
	if output != nil && !validNativeDump(args) {
		return failed, ErrProtocol
	}
	if nativeexec.VerifyBinary(e.binary, LinuxAMD64Digest) != nil {
		return failed, ErrUnavailable
	}
	if len(password) < 1 || len(password) > 1024 || bytes.ContainsAny(password, "\r\n\x00") {
		return failed, ErrUnavailable
	}
	if err := verifyConfig(b); err != nil {
		return failed, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return failed, ErrUnavailable
	}
	defer r.Close()
	secret := make([]byte, len(password)+1)
	copy(secret, password)
	secret[len(password)] = '\n'
	_, err = w.Write(secret)
	closeErr := w.Close()
	clear(secret)
	if err != nil || closeErr != nil {
		return failed, ErrUnavailable
	}
	repo := b.RepositoryPath
	if restRepository(b) {
		repo = b.RepositoryURL
	}
	options := []string{"--repo", repo, "--password-file", "/proc/self/fd/4", "--json", "--no-cache"}
	if restRepository(b) {
		options = append(options, "--cacert", b.CACertPath)
	}
	options = append(options, args...)
	processCtx, cancelProcess := context.WithCancel(ctx)
	defer cancelProcess()
	cmd, err := platformCommand(processCtx, e.binary, r, e.guard, e.runtime, options)
	if err != nil {
		return failed, err
	}
	out, stderr := &boundedOutput{cancel: cancelProcess}, &boundedOutput{cancel: cancelProcess}
	var progress *progressOutput
	if output != nil {
		cmd.Stdout = output
	} else if len(args) > 0 && args[0] == "backup" {
		progress = &progressOutput{cancel: cancelProcess}
		cmd.Stdout = progress
	} else {
		cmd.Stdout = out
	}
	cmd.Stderr = stderr
	if ctx.Err() != nil {
		return failed, ErrUnavailable
	}
	if !startBefore.IsZero() && !time.Now().Before(startBefore) {
		return failed, ErrStartWindow
	}
	if err = cmd.Start(); err != nil {
		return failed, ErrUnavailable
	}
	err = cmd.Wait()
	if progress != nil {
		if e := progress.finish(); e != nil {
			return nativeResult{Exit: -1, Started: true, Quiet: cmd.ProcessState != nil && platformQuiet(cmd.Process.Pid)}, ErrProtocol
		}
		out.Buffer.Write(progress.summary)
	}
	result := nativeResult{Exit: exitCode(err), Started: true, Quiet: cmd.ProcessState != nil}
	// Wait can return after closing inherited pipes. Only the qualified process
	// group check may grant quiescence; a direct child exit alone is insufficient.
	result.Quiet = result.Quiet && platformQuiet(cmd.Process.Pid)
	if bytes.Contains(out.Bytes(), password) || bytes.Contains(stderr.Bytes(), password) {
		return nativeResult{Exit: -1, Started: true, Quiet: result.Quiet}, ErrProtocol
	}
	result.Stdout = append([]byte(nil), out.Bytes()...)
	if processCtx.Err() != nil || err != nil || !result.Quiet {
		return result, ErrEngine
	}
	return result, nil
}

func validNativeDump(args []string) bool {
	if len(args) != 5 || args[0] != "dump" || args[1] != "--archive" || args[2] != "tar" {
		return false
	}
	snapshot, folder, ok := strings.Cut(args[3], ":")
	// The qualified backend profile consumes Linux/POSIX names even when its
	// pure command validation is tested on another controller platform.
	if !ok || !digestID(snapshot) || !path.IsAbs(folder) || path.Clean(folder) != folder || len(folder) > 4096 || !utf8.ValidString(folder) || strings.ContainsAny(folder, "\\\x00") {
		return false
	}
	for _, r := range folder {
		if r < 32 || r == 127 {
			return false
		}
	}
	if args[4] == "/" {
		return true
	}
	if !strings.HasPrefix(args[4], "/") {
		return false
	}
	name := strings.TrimPrefix(args[4], "/")
	canonical, err := literalpaths.CanonicalPaths([]string{name})
	return err == nil && len(canonical) == 1 && canonical[0] == name && name != "."
}
func verifyConfig(b Binding) error {
	if restRepository(b) {
		// The REST backend keeps its config on the appliance; the engine's
		// identity invocation binds the repository over the network, so the
		// binding must carry the REST URL and the pinned TLS CA.
		if b.RepositoryURL == "" || b.CACertPath == "" {
			return ErrIdentity
		}
		return nil
	}
	data, err := privatefs.ReadPrivate(filepath.Join(b.RepositoryPath, "config"), 64<<10)
	if err != nil {
		return ErrIdentity
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != b.NativeConfigSHA256 {
		return ErrIdentity
	}
	return nil
}
func (e *engine) identity(ctx context.Context, b Binding, password []byte) error {
	return e.identityBefore(ctx, b, password, time.Time{})
}
func (e *engine) identityBefore(ctx context.Context, b Binding, password []byte, startBefore time.Time) error {
	result, err := e.invoke(ctx, b, password, startBefore, "cat", "config")
	if err != nil {
		return err
	}
	if strictjson.ValidateFields(result.Stdout) != nil {
		return ErrProtocol
	}
	var c struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(result.Stdout, &c) != nil || c.ID != b.NativeRepositoryID || c.Version != 2 {
		return ErrIdentity
	}
	return nil
}
func (e *engine) snapshots(ctx context.Context, b Binding, password []byte) ([]Snapshot, error) {
	result, err := e.invoke(ctx, b, password, time.Time{}, "snapshots")
	if err != nil {
		return nil, err
	}
	return parseSnapshots(result.Stdout)
}
