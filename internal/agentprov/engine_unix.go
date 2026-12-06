//go:build !windows

package agentprov

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func realEngine(ctx context.Context, dir string, args []string, password []byte) ([]byte, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + filepath.Join(dir, "tmp"), "GOMAXPROCS=2"}
	cmd.ExtraFiles = []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	if err = cmd.Start(); err != nil {
		w.Close()
		return nil, err
	}
	_, _ = w.Write(append(append([]byte(nil), password...), '\n'))
	w.Close()
	if err = cmd.Wait(); err != nil {
		return nil, step("engine call failed")
	}
	if bytes.Contains(out.Bytes(), password) || bytes.Contains(errBuf.Bytes(), password) {
		return nil, ErrProvision
	}
	return out.Bytes(), nil
}
