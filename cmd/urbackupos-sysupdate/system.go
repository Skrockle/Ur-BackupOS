//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ur-backupos/internal/slotswitch/stateglue"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/sysupdate"
)

const (
	systemctl  = "/usr/bin/systemctl"
	serverUser = "urbackupos"
	stateDir   = "/srv/ubos/server/state"
)

func snapshots() stateglue.Snapshots {
	return stateglue.Snapshots{StateDir: stateDir, Dir: filepath.Join(sysupdate.Directory, "snapshots")}
}

func command(ctx context.Context, name string, args ...string) (string, error) {
	return execute(exec.CommandContext(ctx, name, args...))
}

func execute(cmd *exec.Cmd) (string, error) {
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.WaitDelay = 5 * time.Second
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	if err != nil {
		err = fmt.Errorf("%s: %w: %.300s", filepath.Base(cmd.Path), err, problem.String())
	}
	return out.String(), err
}

// asServer runs this program again as the server user.
func asServer(ctx context.Context, args ...string) (string, error) {
	u, err := user.Lookup(serverUser)
	if err != nil {
		return "", err
	}
	uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
	if err1 != nil || err2 != nil || uid == 0 {
		return "", errors.New("server user is unusable")
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, append([]string{"state"}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
	return execute(cmd)
}

func stateCommand(ctx context.Context, args []string, out io.Writer) error {
	if os.Geteuid() == 0 {
		return errors.New("state is only touched as its owner")
	}
	syscall.Umask(0o077)
	s := snapshots()
	ref := ""
	if len(args) == 2 {
		ref = args[1]
	}
	switch {
	case args[0] == "close" && len(args) == 1:
		return state.CloseIntake(stateDir)
	case args[0] == "open" && len(args) == 1:
		return state.OpenIntake(stateDir)
	case args[0] == "idle" && len(args) == 1:
		store, err := state.Open(ctx, stateDir)
		if err != nil {
			return err
		}
		idle, err := store.Drained(ctx, time.Now())
		if err = errors.Join(err, store.Close()); err == nil && !idle {
			err = errors.New("executions still run")
		}
		return err
	case args[0] == "backup" && len(args) == 1:
		// Only the newest attempt can still need its snapshot.
		if err := os.RemoveAll(s.Dir); err != nil {
			return err
		}
		if err := os.Mkdir(s.Dir, 0o700); err != nil {
			return err
		}
		ref, err := s.Backup(ctx)
		if err == nil {
			_, err = fmt.Fprintln(out, ref)
		}
		return err
	case args[0] == "verify" && len(args) == 2:
		return s.Verify(ctx, ref)
	case args[0] == "restore" && len(args) == 2:
		return s.Restore(ctx, ref)
	case args[0] == "migrate" && len(args) == 1:
		store, err := state.Open(ctx, stateDir)
		if err == nil {
			return store.Close() // already current
		}
		to := filepath.Join(s.Dir, "migration")
		if err = os.RemoveAll(to); err != nil {
			return err
		}
		return state.Migrate(ctx, stateDir, to)
	}
	return errors.New("unknown state command")
}

// console asks the web interface for its first page over verified TLS.
type console struct{ config string }

func (c console) Probe(ctx context.Context) error {
	data, err := spool.Read(c.config, 256<<10)
	if err != nil {
		return err
	}
	var cfg struct {
		Listen string `json:"web_listen"`
		Origin string `json:"browser_origin"`
		CA     string `json:"server_ca_file"`
	}
	if err = json.Unmarshal(data, &cfg); err != nil {
		return errors.New("server configuration is unreadable")
	}
	origin, err := url.Parse(cfg.Origin)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" {
		return errors.New("server has no web address")
	}
	if _, _, err = net.SplitHostPort(cfg.Listen); err != nil {
		return errors.New("server has no web address")
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if cfg.CA != "" {
		pem, err := spool.Read(cfg.CA, 64<<10)
		if err != nil || !pool.AppendCertsFromPEM(pem) {
			return errors.New("server authority is unreadable")
		}
	}
	client := http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
			// Always this appliance, whatever the name resolves to.
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, cfg.Listen)
			},
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(cfg.Origin, "/")+"/", nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 500 {
		return fmt.Errorf("web interface answers %d", res.StatusCode)
	}
	return nil
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

// replace writes a root-owned file completely or not at all.
func replace(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
