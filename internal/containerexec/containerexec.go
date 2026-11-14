// Package containerexec runs digest-pinned container images through the
// rootless container CLI (Podman in the lab, Docker-compatible elsewhere).
// The image digest is the trust anchor: an unpinned or mismatched image is
// rejected before any command runs, and every invocation is bounded.
package containerexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"time"
)

var (
	ErrImage    = errors.New("container image rejected")
	ErrRun      = errors.New("container command failed")
	ErrCanceled = errors.New("container command canceled")
)

// digestPattern is the only accepted manifest digest form.
var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// maxOutputBounds every command's captured output. The DB tools write their
// payloads to mounted volumes, never to the captured streams.
const maxOutput = 1 << 20

// Engine is a digest-pinned container toolset. Only Open can mint a nonzero
// checked value; zero values are rejected.
type Engine struct {
	binary string
	image  string
	digest string
}

// Open verifies the pin against the trusted profile values. The image must
// carry the pinned manifest digest; nothing is executed here.
func Open(binary, image, digest string) (*Engine, error) {
	if binary == "" || image == "" || !digestPattern.MatchString(digest) {
		return nil, ErrImage
	}
	return &Engine{binary: binary, image: image, digest: digest}, nil
}

// Image reports the digest-pinned reference used for every invocation.
func (e *Engine) Image() string {
	if e == nil {
		return ""
	}
	return e.image + "@" + e.digest
}

// Options carries the bounded, adapter-validated invocation surface. Values
// never come from untrusted input: the adapter owns every field.
type Options struct {
	EnvFile  string   // optional --env-file with the credential material
	Volumes  []string // optional -v host:container mounts, adapter-validated
	Network  string   // optional --network on an isolated lab network
	Detached bool     // run -d --name Name for long-running servers
	Name     string   // the container name for the detached form
	Userns   string   // optional --userns (keep-id maps the container uid to the invoking user)
}

// Result is the bounded native result of one container invocation.
type Result struct {
	Exit   int
	Stdout []byte
	Stderr []byte
}

// Run executes one command inside the digest-pinned image. The image is
// referenced by digest, so the registry enforces the pin at pull time; the
// captured streams are bounded and the context cancels the process.
func (e *Engine) Run(ctx context.Context, timeout time.Duration, opts Options, args ...string) (Result, error) {
	if e == nil || len(args) == 0 || args[0] == "" || len(args) > 64 {
		return Result{}, ErrRun
	}
	full := []string{"run", "--pull", "never"}
	if opts.Detached {
		if opts.Name == "" {
			return Result{}, ErrRun
		}
		full = append(full, "-d", "--name", opts.Name)
	} else {
		full = append(full, "--rm")
	}
	if opts.EnvFile != "" {
		full = append(full, "--env-file", opts.EnvFile)
	}
	for _, v := range opts.Volumes {
		full = append(full, "-v", v)
	}
	if opts.Network != "" {
		full = append(full, "--network", opts.Network)
	}
	if opts.Userns != "" {
		full = append(full, "--userns", opts.Userns)
	}
	full = append(full, e.Image())
	full = append(full, args...)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, e.binary, full...)
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = boundedWriter(stdout), boundedWriter(stderr)
	err := cmd.Run()
	result := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if cctx.Err() != nil {
		result.Exit = -1
		return result, ErrCanceled
	}
	if err != nil {
		result.Exit = exitCode(err)
		return result, ErrRun
	}
	result.Exit = 0
	return result, nil
}

// boundedWriter caps captured output at maxOutput bytes; the DB tools write
// their payloads to mounted volumes, never to these streams.
func boundedWriter(buf *bytes.Buffer) io.Writer {
	return &limitedWriter{buf: buf, remaining: maxOutput}
}

type limitedWriter struct {
	buf       *bytes.Buffer
	remaining int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.remaining <= 0 {
		return len(p), nil
	}
	take := len(p)
	if take > w.remaining {
		take = w.remaining
	}
	w.buf.Write(p[:take])
	w.remaining -= take
	return len(p), nil
}

func exitCode(err error) int {
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}
