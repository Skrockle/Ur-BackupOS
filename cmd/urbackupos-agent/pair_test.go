//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/agentsetup"
)

var quiet = log.New(io.Discard, "", 0)

type pairStep struct {
	state agentsetup.PairState
	away  bool
}

// pairAppliance answers the first question with the directory and every
// further one with the next step.
type pairAppliance struct {
	*setupFixture
	steps    []pairStep
	first    agentsetup.PairState
	source   string
	requests []string
	server   *httptest.Server
	link     *pairLink
}

func newPairAppliance(t *testing.T, steps ...pairStep) *pairAppliance {
	t.Helper()
	a := &pairAppliance{setupFixture: newSetupFixture(t), steps: steps, first: agentsetup.PairAsk}
	a.source = a.setup.SourcePath
	a.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in agentsetup.PairRequest
		if r.URL.Path != agentsetup.PairPath || r.Header.Get("Authorization") != "Bearer secret-code" || json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		out := agentsetup.PairAnswer{Format: 1, State: a.first}
		if in.Request == "" {
			out.SourcePath = a.source
		} else {
			a.requests = append(a.requests, in.Request)
			step := a.steps[0]
			if len(a.steps) > 1 {
				a.steps = a.steps[1:]
			}
			if step.away {
				panic(http.ErrAbortHandler)
			}
			if out.State = step.state; step.state == agentsetup.PairReady {
				out.Setup = &a.setup
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	a.server.Config.ErrorLog = quiet
	t.Cleanup(a.server.Close)
	a.link = a.trust(t, a.server.URL, a.server.Certificate().Raw)
	oldPoll, oldPatience := pairPoll, pairPatience
	pairPoll, pairPatience = time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { pairPoll, pairPatience = oldPoll, oldPatience })
	return a
}

func (a *pairAppliance) trust(t *testing.T, address string, certificate []byte) *pairLink {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate}), 0o600); err != nil {
		t.Fatal(err)
	}
	link, err := newPairLink(address, file, "secret-code")
	if err != nil {
		t.Fatal(err)
	}
	return link
}

func (a *pairAppliance) pair() (string, error) {
	var out bytes.Buffer
	err := pairComputer(context.Background(), a.link, a.paths, a.programs, a.engine, &out)
	return out.String(), err
}

func (a *pairAppliance) connected() bool {
	_, err := os.Lstat(a.paths.config())
	return err == nil
}

func TestPairWaitsAndConnects(t *testing.T) {
	a := newPairAppliance(t, pairStep{state: agentsetup.PairWait}, pairStep{state: agentsetup.PairWorking}, pairStep{away: true}, pairStep{state: agentsetup.PairWorking}, pairStep{state: agentsetup.PairRescue}, pairStep{state: agentsetup.PairReady}, pairStep{state: agentsetup.PairConnected})
	out, err := a.pair()
	if err != nil || !a.connected() {
		t.Fatal(out, err)
	}
	for _, want := range []string{a.setup.Fingerprint, "creating the storage", "rescue bundle", "Connected as agent-pc"} {
		if strings.Count(out, want) != 1 {
			t.Fatal("said not exactly once: "+want, out)
		}
	}
	for _, r := range a.requests {
		if r != a.requests[0] || strings.Contains(r, "PRIVATE KEY") {
			t.Fatal("other keys or a private key sent")
		}
	}
	if len(a.requests) != 7 {
		t.Fatal("the page is not told", len(a.requests))
	}
	if _, err := os.Lstat(a.paths.at(pairedSetup)); !os.IsNotExist(err) {
		t.Fatal("setup file left behind", err)
	}
}

// The computer goes off after the server accepted it and before its
// configuration was written. The same command finishes.
func TestPairFinishesAfterAPowerCut(t *testing.T) {
	a := newPairAppliance(t, pairStep{state: agentsetup.PairReady}, pairStep{state: agentsetup.PairConnected})
	if err := os.Mkdir(a.paths.config(), 0o700); err != nil { // the last write fails
		t.Fatal(err)
	}
	if _, err := a.pair(); err == nil {
		t.Fatal("connected without configuration")
	}
	if err := os.Remove(a.paths.config()); err != nil {
		t.Fatal(err)
	}
	if out, err := a.pair(); err != nil || !a.connected() {
		t.Fatal(out, err)
	}
}

func TestPairStopsWithTheReason(t *testing.T) {
	for state, want := range map[agentsetup.PairState]string{agentsetup.PairExpired: "expired", agentsetup.PairUsed: "another computer", agentsetup.PairRefused: "refused", agentsetup.PairUnknown: "does not know", "other": "unexpected"} {
		a := newPairAppliance(t, pairStep{state: state})
		if _, err := a.pair(); err == nil || !strings.Contains(err.Error(), want) || a.connected() {
			t.Fatal(state, err)
		}
		a.first = state
		if _, err := a.pair(); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatal("first answer", state, err)
		}
	}
	a := newPairAppliance(t, pairStep{away: true})
	if _, err := a.pair(); err == nil || !strings.Contains(err.Error(), "same command again") {
		t.Fatal("waits for ever", err)
	}
}

// Nothing is claimed for a directory that cannot be backed up.
func TestPairChecksTheDirectoryFirst(t *testing.T) {
	a := newPairAppliance(t, pairStep{state: agentsetup.PairReady})
	good := a.source
	link := filepath.Join(filepath.Dir(good), "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{good + "-missing", link, filepath.Dir(good)} {
		a.source = bad
		if _, err := a.pair(); err == nil || len(a.requests) != 0 {
			t.Fatal("request sent for", bad, err)
		}
	}
}

func TestPairTrustsOnlyTheGivenCertificate(t *testing.T) {
	a := newPairAppliance(t, pairStep{state: agentsetup.PairReady})
	block, _ := pem.Decode([]byte(a.setup.ClientCA)) // any other CA
	a.link = a.trust(t, a.server.URL, block.Bytes)
	if _, err := a.pair(); err == nil || !strings.Contains(err.Error(), "not the appliance") || len(a.requests) != 0 {
		t.Fatal("foreign appliance accepted", err)
	}
	for _, address := range []string{"http://127.0.0.1:1", "https://127.0.0.1/x", "https://a@127.0.0.1", "127.0.0.1:9301"} {
		if _, err := newPairLink(address, "/nowhere", "c"); err == nil {
			t.Fatal("address accepted", address)
		}
	}
}

func TestPairCommandLine(t *testing.T) {
	a := newPairAppliance(t, pairStep{state: agentsetup.PairReady})
	old := effectiveUser
	t.Cleanup(func() { effectiveUser = old })
	args := []string{"--dir", a.paths.base, "--programs", a.programs, "--ca", "/nowhere", a.server.URL}
	if err := runPair(context.Background(), args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatal("no code", err)
	}
	t.Setenv(pairCode, "secret-code")
	effectiveUser = func() int { return 0 }
	if err := runPair(context.Background(), args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "not as root") {
		t.Fatal("root", err)
	}
	effectiveUser = old
	if err := a.install(t); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(a.paths.config())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(pairCode, "secret-code")
	var out bytes.Buffer
	if err := runPair(context.Background(), args, &out); err != nil || !strings.Contains(out.String(), "already connected") || len(a.requests) != 0 {
		t.Fatal(out.String(), err)
	}
	if after, _ := os.ReadFile(a.paths.config()); !bytes.Equal(before, after) {
		t.Fatal("connected computer changed")
	}
}

// main takes a cancelled context for a clean stop of the service. The command
// of the console would then start a service that has no configuration.
func TestInterruptedPairingIsNoSuccess(t *testing.T) {
	a := newPairAppliance(t, pairStep{state: agentsetup.PairWorking})
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(pairCode, "secret-code")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	time.AfterFunc(300*time.Millisecond, cancel)
	err := run(ctx, []string{"pair", "--dir", a.paths.base, "--programs", a.programs, "--ca", ca, a.server.URL}, &bytes.Buffer{})
	if err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "same command again") {
		t.Fatal(err)
	}
}
