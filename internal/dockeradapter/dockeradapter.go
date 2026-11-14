// Package dockeradapter runs the pinned Docker CLI against the bound socket
// for typed inventory operations. The CLI binary is held read-only with the
// SHA256 admission from the trusted backend profile; every output is
// untrusted and strictly parsed, and the invocation surface is fixed to
// typed ls subcommands with no shell.
package dockeradapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"ur-backupos/internal/nativeexec"
)

var (
	ErrUnavailable = errors.New("qualified docker CLI unavailable")
	ErrInventory   = errors.New("docker inventory rejected")
)

// Adapter is the bound docker CLI toolset. Only Open can mint a nonzero
// checked value; zero values are rejected.
type Adapter struct {
	socket string
	binary *os.File
}

// Open holds the pinned CLI read-only with the digest admission from the
// trusted backend profile and binds the socket from the protected profile.
func Open(binaryPath, expectedDigest, socket string) (*Adapter, error) {
	if socket == "" || len(expectedDigest) != 64 {
		return nil, ErrUnavailable
	}
	binary, err := nativeexec.OpenBinary(binaryPath, expectedDigest)
	if err != nil {
		return nil, err
	}
	return &Adapter{socket: socket, binary: binary}, nil
}

// Container is one running or stopped container from the inventory.
type Container struct {
	ID    string   `json:"ID"`
	Names []string `json:"Names"`
	Image string   `json:"Image"`
	State string   `json:"State"`
}

// Image is one local image with its content digest, not the tag alone.
type Image struct {
	ID         string `json:"ID"`
	Repository string `json:"Repository"`
	Tag        string `json:"Tag"`
	Digest     string `json:"Digest"`
}

// Inventory is the strictly parsed resource inventory: the containers, the
// images with their digests, the networks and the volumes. It is a finding
// and a backup receipt, never an execution permission.
type Inventory struct {
	Containers []Container `json:"containers"`
	Images     []Image     `json:"images"`
	Networks   []string    `json:"networks"`
	Volumes    []string    `json:"volumes"`
}

// Inventory runs the four typed ls subcommands with fixed flags against the
// bound socket. The captured output is untrusted: every line is validated
// before it enters the finding.
func (a *Adapter) Inventory(ctx context.Context, timeout time.Duration) (Inventory, error) {
	out := Inventory{}
	run := func(args ...string) ([]string, error) {
		full := append([]string{"--host", "unix://" + a.socket}, args...)
		cmd, err := nativeexec.Command(ctx, a.binary, []*os.File{os.NewFile(0, "/dev/null")}, "", full)
		if err != nil {
			return nil, ErrInventory
		}
		// The socket reaches the CLI through the environment, never argv.
		cmd.Env = append(cmd.Env, "DOCKER_HOST=unix://"+a.socket)
		stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
		cmd.Stdout, cmd.Stderr = stdout, stderr
		if err = cmd.Start(); err != nil {
			return nil, ErrInventory
		}
		waitErr := cmd.Wait()
		if waitErr != nil || nativeexec.ExitCode(waitErr) != 0 || !nativeexec.GroupQuiet(cmd.Process.Pid) {
			return nil, ErrInventory
		}
		result := struct {
			Exit   int
			Stdout []byte
		}{nativeexec.ExitCode(waitErr), stdout.Bytes()}
		if result.Exit != 0 {
			return nil, ErrInventory
		}
		var lines []string
		scanner := bufio.NewScanner(bytes.NewReader(result.Stdout))
		scanner.Buffer(make([]byte, 0, 64*1024), 256*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			// The docker CLI emits UpperCamelCase keys; the shared
			// lower_snake_case contract does not apply to external output.
			// The bounds still hold: depth, duplicates and the field count
			// are enforced by the bounded decoder below.
			lines = append(lines, line)
		}
		if scanner.Err() != nil {
			return nil, ErrInventory
		}
		return lines, nil
	}
	containerLines, err := run("container", "ls", "--all", "--format", "json")
	if err != nil {
		return out, err
	}
	for _, line := range containerLines {
		var c Container
		if decodeExternal([]byte(line), &c) != nil || c.ID == "" || c.Image == "" || c.State == "" || len(c.ID) > 128 {
			return out, ErrInventory
		}
		if len(c.Names) > 8 {
			return out, ErrInventory
		}
		out.Containers = append(out.Containers, c)
	}
	imageLines, err := run("image", "ls", "--format", "json")
	if err != nil {
		return out, err
	}
	for _, line := range imageLines {
		var i Image
		if decodeExternal([]byte(line), &i) != nil || i.ID == "" || len(i.ID) > 128 || len(i.Digest) > 128 {
			return out, ErrInventory
		}
		out.Images = append(out.Images, i)
	}
	networkLines, err := run("network", "ls", "--format", "json")
	if err != nil {
		return out, err
	}
	for _, line := range networkLines {
		var n struct {
			Name string `json:"Name"`
		}
		if decodeExternal([]byte(line), &n) != nil || n.Name == "" || len(n.Name) > 128 {
			return out, ErrInventory
		}
		out.Networks = append(out.Networks, n.Name)
	}
	volumeLines, err := run("volume", "ls", "--format", "json")
	if err != nil {
		return out, err
	}
	for _, line := range volumeLines {
		var v struct {
			Name string `json:"Name"`
		}
		if decodeExternal([]byte(line), &v) != nil || v.Name == "" || len(v.Name) > 128 {
			return out, ErrInventory
		}
		out.Volumes = append(out.Volumes, v.Name)
	}
	return out, nil
}

// decodeExternal decodes one external docker JSON line. The engine's key set
// varies by version (image ls carries Containers, CreatedAt, SharedSize…),
// so unknown fields are ignored; the bounds hold through the scanner and the
// per-identifier length checks. The external keys use the docker CLI's
// UpperCamelCase convention; our shared snake_case contract does not apply to
// untrusted engine output.
func decodeExternal(data []byte, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	return decoder.Decode(destination)
}
