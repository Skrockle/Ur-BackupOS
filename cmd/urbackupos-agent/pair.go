package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/nativeexec"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/updates"
)

const (
	pairCode    = "UBOS_PAIR_CODE"
	pairedSetup = "paired-setup.json"
)

// Replaced by tests.
var (
	pairPoll     = 3 * time.Second
	pairPatience = 10 * time.Minute // for an appliance that restarts
)

// runPair connects an installed agent with the code of the console. It does
// not install programs. Repeating it continues with the same keys.
func runPair(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("pair", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", defaultAgentDirectory, "private agent directory")
	programs := flags.String("programs", defaultProgramPath, "directory of restic and urbackupos-source-exec")
	ca := flags.String("ca", "", "certificate that the appliance is checked against")
	code := os.Getenv(pairCode)
	_ = os.Unsetenv(pairCode)
	if flags.Parse(args) != nil || flags.NArg() != 1 || *ca == "" || code == "" || !privatePath(*dir) || !privatePath(*programs) {
		return errors.New("usage: " + pairCode + "=<code> urbackupos-agent pair --ca <certificate-file> [--dir <absolute-directory>] [--programs <absolute-directory>] https://<appliance>")
	}
	if effectiveUser() == 0 {
		return errors.New("run the agent as the user who owns the files, not as root")
	}
	if _, err := os.Lstat(setupPaths{*dir}.config()); err == nil {
		_, err = fmt.Fprintln(out, "This computer is already connected.")
		return err
	}
	link, err := newPairLink(flags.Arg(0), *ca, code)
	if err != nil {
		return err
	}
	defer link.client.CloseIdleConnections()
	return pairComputer(ctx, link, setupPaths{*dir}, *programs, nativeexec.ResticLinuxAMD64Digest, out)
}

func pairComputer(ctx context.Context, link *pairLink, p setupPaths, programs, engineDigest string, out io.Writer) error {
	// The first question does not claim the code: a mistyped directory is found
	// before the appliance creates anything.
	first, err := link.ask(ctx, "")
	if err != nil {
		return err
	}
	if err = pairProblem(first.State); err != nil {
		return err
	}
	if first.State != agentsetup.PairAsk {
		return errPairAnswer
	}
	if err = checkSource(first.SourcePath, p.base, programs); err != nil {
		return err
	}
	request, err := prepareComputer(p)
	if err != nil {
		return err
	}
	block, err := request.Encode()
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(out, "Checksum of this computer: %s\n", request.Fingerprint()); err != nil {
		return err
	}
	var said agentsetup.PairState
	lost := time.Time{}
	for {
		answer, err := link.ask(ctx, block)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errPairAway):
			if lost.IsZero() {
				lost = time.Now()
			} else if time.Since(lost) > pairPatience {
				return errors.New("the appliance does not answer; run the same command again later")
			}
		case err != nil:
			return err
		default:
			lost = time.Time{}
			if err = pairProblem(answer.State); err != nil {
				return err
			}
			if answer.State != said {
				if text := pairText[answer.State]; text != "" {
					fmt.Fprintln(out, text)
				}
				said = answer.State
			}
			setup := answer.Setup
			switch answer.State {
			case agentsetup.PairReady:
				if setup == nil || setup.Validate() != nil || setup.SourcePath != first.SourcePath {
					return errPairAnswer
				}
				data, err := json.Marshal(setup)
				if err != nil {
					return errPairAnswer
				}
				// The appliance hands the file out once. It stays until the
				// configuration exists, so a power cut does not lose it.
				if err = replacePrivate(p.at(pairedSetup), data); err != nil {
					return err
				}
			case agentsetup.PairConnected:
				data, err := updates.ReadLocal(p.at(pairedSetup), agentsetup.MaxSetupBytes, true)
				if err != nil {
					return errors.New("the appliance knows this computer as connected, but its configuration is missing here")
				}
				stored, err := agentsetup.DecodeSetup(data)
				if err != nil {
					return err
				}
				setup = &stored
			default:
				setup = nil
			}
			if setup != nil {
				if err = installComputer(ctx, p, programs, engineDigest, *setup); err != nil {
					return err
				}
				if err = os.Remove(p.at(pairedSetup)); err != nil {
					return errors.New("setup file not removed")
				}
				// Only tells the page; the connection exists already.
				_, _ = link.ask(ctx, block)
				_, err = fmt.Fprintf(out, "Connected as %s.\n", setup.AgentID)
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pairPoll):
		}
	}
}

var pairText = map[agentsetup.PairState]string{
	agentsetup.PairWait:    "Waiting until the appliance is free.",
	agentsetup.PairWorking: "The appliance is creating the storage.",
	agentsetup.PairStopped: "The setup stopped on the appliance. Continue it on the page \"Rechner anbinden\" / \"Connect computer\".",
	agentsetup.PairRescue:  "Waiting: download the rescue bundle on the page of the appliance.",
}

func pairProblem(s agentsetup.PairState) error {
	switch s {
	case agentsetup.PairExpired:
		return errors.New("the command has expired; create a new one on the appliance")
	case agentsetup.PairUsed:
		return errors.New("another computer has already used this command; check the page of the appliance")
	case agentsetup.PairRefused:
		return errors.New("the appliance refused this computer; create a new command there")
	case agentsetup.PairUnknown:
		return errors.New("the appliance does not know this command; create a new one there")
	case agentsetup.PairAsk, agentsetup.PairWait, agentsetup.PairWorking, agentsetup.PairStopped, agentsetup.PairRescue, agentsetup.PairReady, agentsetup.PairConnected:
		return nil
	}
	return errPairAnswer
}

var (
	errPairAnswer = errors.New("the appliance gave an unexpected answer")
	errPairAway   = errors.New("the appliance does not answer")
)

// checkSource finds what the source profile would refuse later.
func checkSource(path, base, programs string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a directory on this computer; create a new command with the right one", path)
	}
	if real, err := filepath.EvalSymlinks(path); err != nil || real != path {
		return fmt.Errorf("%s leads over a link; create a new command with the real directory", path)
	}
	for _, own := range []string{base, programs} {
		if own == path || strings.HasPrefix(own, strings.TrimSuffix(path, "/")+"/") {
			return fmt.Errorf("%s contains the agent itself; create a new command with another directory", path)
		}
	}
	return nil
}

// pairLink trusts exactly one certificate and uses no proxy and no redirect.
type pairLink struct {
	client  *http.Client
	address string
	code    string
}

func newPairLink(address, caFile, code string) (*pairLink, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" {
		return nil, errors.New("the address of the appliance must be https://<address>:<port>")
	}
	data, err := updates.ReadLocal(caFile, 16<<10, false)
	if err != nil {
		return nil, errors.New("certificate of the appliance unreadable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(data) {
		return nil, errors.New("certificate of the appliance unreadable")
	}
	return &pairLink{address: address, code: code, client: &http.Client{Timeout: 30 * time.Second,
		Transport:     &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}, TLSHandshakeTimeout: 10 * time.Second, MaxResponseHeaderBytes: 8 << 10, DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (l *pairLink) ask(ctx context.Context, block string) (agentsetup.PairAnswer, error) {
	var out agentsetup.PairAnswer
	body, err := json.Marshal(agentsetup.PairRequest{Format: 1, Request: block})
	if err != nil {
		return out, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, l.address+agentsetup.PairPath, bytes.NewReader(body))
	if err != nil {
		return out, errPairAnswer
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+l.code)
	res, err := l.client.Do(r)
	if err != nil {
		var certificate *tls.CertificateVerificationError
		if errors.As(err, &certificate) {
			return out, errors.New("this is not the appliance that created the command: its certificate does not match")
		}
		return out, errPairAway
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 {
		return out, errPairAway
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, agentsetup.MaxPairBytes+1))
	if err != nil {
		return out, errPairAway
	}
	if len(data) > agentsetup.MaxPairBytes || strictjson.Decode(data, &out) != nil || out.Format != 1 {
		return out, errPairAnswer
	}
	return out, nil
}
