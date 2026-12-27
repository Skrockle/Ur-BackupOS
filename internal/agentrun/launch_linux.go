//go:build linux && amd64

package agentrun

import (
	"context"
	"io"
	"os"
	"os/exec"
	"reflect"

	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/repochannel"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/sourceprofile"
)

// Prepare derives the protected local source plan with a fresh private check.
// A missing, changed or unqualified profile refuses the execution; the port
// performs no source contents read and releases no secret.
func (l NativeLauncher) Prepare(binding agentwire.Binding) (sourceexec.Plan, error) {
	if !binding.Valid() {
		return sourceexec.Plan{}, ErrRefused
	}
	handle, e := sourceprofile.Open(l.ProfileDir, binding, l.Protected)
	if e != nil {
		return sourceexec.Plan{}, ErrRefused
	}
	defer handle.Close()
	profile, e := handle.Profile()
	if e != nil {
		return sourceexec.Plan{}, ErrRefused
	}
	plan := sourceexec.Plan{Format: 1, Profile: profile, Binding: binding}
	if l.Remote != nil {
		if l.RemoteConfigSHA256 == "" {
			return sourceexec.Plan{}, ErrRefused
		}
		plan.ChannelConfigSHA256 = l.RemoteConfigSHA256
	}
	return plan, nil
}

type nativeExecution struct {
	cmd   *exec.Cmd
	files []io.Closer
}

// Wait joins the own launcher process group and closes every held descriptor
// afterwards. The exit is never a backend receipt or unlock proof.
func (e *nativeExecution) Wait() error {
	defer func() {
		for _, file := range e.files {
			file.Close()
		}
	}()
	return e.cmd.Wait()
}

// Start launches the pinned launcher as its own program over the common
// nativeexec pins with the fixed descriptor roles: FD3 launcher, FD4 engine,
// FD5 password reader, FD6 held source root, FD7 repository, FD8 scratch,
// FD9 control reader and FD10 private runtime guard. It takes ownership of
// both readers and closes them after the launcher started or failed.
func (l NativeLauncher) Start(ctx context.Context, plan sourceexec.Plan, password, control *os.File) (Execution, error) {
	return l.start(ctx, plan, password, control, sourceexec.Command)
}

// StartManifest launches the launcher's manifest mode with the same pins,
// roles and fresh profile check as Start. The plan must carry the instance
// and native repository identity; the launcher refuses it otherwise.
func (l NativeLauncher) StartManifest(ctx context.Context, plan sourceexec.Plan, password, control *os.File) (Execution, error) {
	return l.start(ctx, plan, password, control, sourceexec.CommandManifest)
}

type launcherCommand func(context.Context, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, *os.File, string) (*exec.Cmd, error)

func (l NativeLauncher) start(ctx context.Context, plan sourceexec.Plan, password, control *os.File, command launcherCommand) (Execution, error) {
	defer password.Close()
	defer control.Close()
	if password == nil || control == nil || !plan.Binding.Valid() || (l.Remote != nil) != (plan.ChannelConfigSHA256 != "") || plan.ChannelConfigSHA256 != l.RemoteConfigSHA256 {
		return nil, ErrRefused
	}
	handle, e := sourceprofile.Open(l.ProfileDir, plan.Binding, l.Protected)
	if e != nil {
		return nil, ErrRefused
	}
	profile, e := handle.Profile()
	if e != nil || !reflect.DeepEqual(profile, plan.Profile) {
		handle.Close()
		return nil, ErrRefused
	}
	execution := &nativeExecution{files: []io.Closer{handle}}
	fail := func() (Execution, error) {
		for _, file := range execution.files {
			file.Close()
		}
		return nil, ErrRefused
	}
	launcherFile, e := nativeexec.OpenBinary(l.LauncherPath, l.LauncherSHA256)
	if e != nil {
		return fail()
	}
	execution.files = append(execution.files, launcherFile)
	// A computer set up with an earlier release keeps its engine and launcher;
	// the launcher itself runs only the engine it was built with.
	var engine *os.File
	e = nativeexec.ErrUnavailable
	for _, known := range nativeexec.Restics() {
		if engine, e = nativeexec.OpenBinary(l.EnginePath, known.Digest); e == nil {
			break
		}
	}
	if e != nil {
		return fail()
	}
	execution.files = append(execution.files, engine)
	root, e := handle.DuplicateRootForExec()
	if e != nil {
		return fail()
	}
	execution.files = append(execution.files, root)
	repository, e := os.Open(l.RepositoryPath)
	if e != nil {
		return fail()
	}
	execution.files = append(execution.files, repository)
	scratch, e := os.Open(l.RuntimeDir)
	if e != nil {
		return fail()
	}
	execution.files = append(execution.files, scratch)
	runtimeRoot, e := os.OpenRoot(l.RuntimeDir)
	if e != nil {
		return fail()
	}
	guard, e := privatefs.Lock(runtimeRoot, "source-exec.guard")
	runtimeRoot.Close()
	if e != nil {
		return fail()
	}
	execution.files = append(execution.files, guard)
	if l.Remote != nil {
		// The held runtime guard makes this execution the only channel owner.
		channel, e := repochannel.Open(l.RepositoryPath, l.Remote(plan.Offer.ExecutionID))
		if e != nil {
			return fail()
		}
		execution.files = append([]io.Closer{channel}, execution.files...)
	}
	cmd, e := command(ctx, launcherFile, engine, password, root, repository, scratch, control, guard, l.RuntimeDir)
	if e != nil {
		return fail()
	}
	// The native FD contract requires write-only pipes. Pass distinct
	// non-file writers so os/exec creates and drains both pipes regardless
	// of the agent's stdout/stderr (journal socket, file, or terminal).
	// Never forward or interpret raw launcher or engine output.
	cmd.Stdout = &struct{ io.Writer }{io.Discard}
	cmd.Stderr = &struct{ io.Writer }{io.Discard}
	if e = cmd.Start(); e != nil {
		return fail()
	}
	execution.cmd = cmd
	return execution, nil
}
