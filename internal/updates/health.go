package updates

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"time"
	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/strictjson"
)

type boundedOutput struct{ bytes.Buffer }

func (b *boundedOutput) Write(data []byte) (int, error) {
	if b.Len()+len(data) > 4096 {
		return 0, errors.New("health output limit exceeded")
	}
	return b.Buffer.Write(data)
}

func checkHealth(path, component, commit string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = []string{"PATH=/usr/bin:/bin"} // no GitHub tokens or inherited credentials
	var out boundedOutput
	cmd.Stdout = &out
	cmd.Stderr = &boundedOutput{}
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil {
		return errors.New("health command failed")
	}
	var info buildinfo.Info
	if strictjson.Decode(out.Bytes(), &info) != nil || info.Component != component || info.Commit != commit || info.Modified {
		return errors.New("health build identity mismatch")
	}
	return nil
}
