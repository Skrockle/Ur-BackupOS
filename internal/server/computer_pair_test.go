package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
)

type pairFixture struct {
	*computerFixture
	setups *computerSetupOwner
	pairs  *pairOwner
	block  string // the request of the right computer
	other  string
	clock  time.Time
	admin  state.VaultCaller
}

// consoleAdministrator is a signed-in account: it survives a restart.
func consoleAdministrator(t *testing.T, store *state.Store, name string) state.VaultCaller {
	t.Helper()
	ctx, now := context.Background(), time.Now()
	if err := store.CreateConsoleAccount(ctx, access.Principal{ID: name, Role: access.Administrator}, "ein startpasswort", now); err != nil {
		t.Fatal(err)
	}
	s, err := store.ConsoleLogin(ctx, name, "ein startpasswort", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ReplaceOnetimePassword(ctx, s.Credential, "ein eigenes passwort", now); err != nil {
		t.Fatal(err)
	}
	if s, err = store.ConsoleLogin(ctx, name, "ein eigenes passwort", "", now); err != nil {
		t.Fatal(err)
	}
	return state.VaultCaller{Principal: s.Principal, Fingerprint: s.Credential}
}

func newPairFixture(t *testing.T) *pairFixture {
	t.Helper()
	f := &pairFixture{computerFixture: newComputerFixture(t), clock: time.Now()}
	f.serverCertificate(t)
	base := filepath.Dir(f.cfg.StateDir)
	f.block, f.setup.Request = f.setup.Request, ""
	f.other = computerRequest(t, filepath.Join(base, "other-request"), filepath.Join(base, "computer/recipient.txt"), f.recipient)
	writeAgentPrograms(t, filepath.Join(base, "package"))
	f.admin = consoleAdministrator(t, f.store, "chef")
	f.restart()
	return f
}

// restart keeps only what is on the disk.
func (f *pairFixture) restart() {
	if f.setups != nil {
		f.setups.close()
	}
	f.setups = f.owner()
	f.pairs = newPairOwner(f.setups, &agentPackage{directory: filepath.Join(filepath.Dir(f.cfg.StateDir), "package")}, "127.0.0.1:9301")
	f.pairs.now = func() time.Time { return f.clock }
}

var pairCodeText = regexp.MustCompile(`(?m)^code=([a-z2-7]{26})$`)

func (f *pairFixture) create(t *testing.T) string {
	t.Helper()
	if err := f.pairs.create(context.Background(), f.admin, f.setup); err != nil {
		t.Fatal(err)
	}
	return f.code(t)
}

func (f *pairFixture) code(t *testing.T) string {
	t.Helper()
	_, commands := f.pairs.list(f.admin.Fingerprint)
	m := pairCodeText.FindStringSubmatch(commands[f.setup.Name])
	if m == nil {
		t.Fatal("no command", commands)
	}
	return m[1]
}

func (f *pairFixture) ask(code, block string) agentsetup.PairAnswer {
	return f.pairs.redeem(context.Background(), code, block, "192.0.2.7")
}

func (f *pairFixture) want(t *testing.T, code, block string, want agentsetup.PairState) agentsetup.PairAnswer {
	t.Helper()
	got := f.ask(code, block)
	if got.State != want || (got.Setup != nil) != (want == agentsetup.PairReady) {
		t.Fatalf("got %q, want %q", got.State, want)
	}
	return got
}

func (f *pairFixture) record(t *testing.T) pairing {
	t.Helper()
	all, _ := f.pairs.list(f.admin.Fingerprint)
	if len(all) != 1 {
		t.Fatal("pairings", len(all))
	}
	return all[0]
}

// From the command to the connected computer, with restarts of the appliance
// in between. Nothing exists before the computer reports.
func TestPairingConnectsExactlyOneComputer(t *testing.T) {
	ctx, f := context.Background(), newPairFixture(t)
	admin := f.admin
	code := f.create(t)
	if snapshot, err := f.store.Snapshot(ctx); err != nil || len(snapshot.Sources)+len(snapshot.Targets)+len(snapshot.Policies) != 0 {
		t.Fatal("created before the computer reported", err)
	}
	raw, err := os.ReadFile(filepath.Join(f.pairs.directory(), "laptop.json"))
	if err != nil || bytes.Contains(raw, []byte(code)) {
		t.Fatal("code stored", err)
	}
	if got := f.want(t, code, "", agentsetup.PairAsk); got.SourcePath != "/home/data" {
		t.Fatal(got)
	}
	f.want(t, strings.Repeat("a", 26), f.block, agentsetup.PairUnknown)
	f.want(t, code, "nonsense", agentsetup.PairRefused)
	f.restart()
	if _, commands := f.pairs.list(f.admin.Fingerprint); len(commands) != 0 {
		t.Fatal("command shown after a restart")
	}
	f.want(t, code, f.block, agentsetup.PairWorking)
	if st := f.wait(t, f.setups); st.Failed {
		t.Fatal(st)
	}
	if r := f.record(t); r.Address != "192.0.2.7" || r.Refused {
		t.Fatal(r)
	}
	f.want(t, code, f.block, agentsetup.PairRescue)
	f.want(t, code, f.other, agentsetup.PairUsed)
	if !f.record(t).Refused {
		t.Fatal("second computer not reported")
	}
	f.clock = f.clock.Add(2 * time.Hour) // the command has expired, its computer waits
	f.restart()
	f.want(t, code, f.block, agentsetup.PairRescue)
	if _, err := f.setups.rescue(ctx, admin, "laptop"); err != nil {
		t.Fatal(err)
	}
	f.want(t, code, f.other, agentsetup.PairUsed)
	first := f.want(t, code, f.block, agentsetup.PairReady)
	if again := f.want(t, code, f.block, agentsetup.PairReady); again.Setup.Token != first.Setup.Token {
		t.Fatal("second token for one computer")
	}
	f.restart()
	f.want(t, code, f.block, agentsetup.PairWait) // the token outlives the lost answer
	cert, err := access.VerifyAgentPEM([]byte(first.Setup.Certificate), f.roots, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := f.store.EnrollIdentity(ctx, first.Setup.Token, cert, f.clock); err != nil || p.ID != "agent-laptop" {
		t.Fatal(p, err)
	}
	f.want(t, code, f.block, agentsetup.PairConnected)
	if f.record(t).Done.IsZero() {
		t.Fatal("end not recorded")
	}
	f.clock = f.clock.Add(16 * time.Minute)
	if all, _ := f.pairs.list(f.admin.Fingerprint); len(all) != 0 {
		t.Fatal("finished pairing stays")
	}
	f.want(t, code, f.block, agentsetup.PairUnknown)
	if f.buckets != 1 || f.repository != 1 {
		t.Fatal("created twice", f.buckets, f.repository)
	}
}

func TestPairingExpiresAndIsRenewed(t *testing.T) {
	ctx, f := context.Background(), newPairFixture(t)
	admin := f.admin
	old := f.create(t)
	f.clock = f.clock.Add(31 * time.Minute)
	for _, block := range []string{"", f.block} {
		f.want(t, old, block, agentsetup.PairExpired)
	}
	if _, commands := f.pairs.list(f.admin.Fingerprint); len(commands) != 0 || f.pairs.valid(old) {
		t.Fatal("expired command shown")
	}
	if err := f.pairs.again(ctx, admin, "laptop"); err != nil {
		t.Fatal(err)
	}
	code := f.code(t)
	f.want(t, old, f.block, agentsetup.PairUnknown)
	f.want(t, code, f.block, agentsetup.PairWorking)
	f.wait(t, f.setups)
	if err := f.pairs.again(ctx, admin, "laptop"); !errors.Is(err, errComputerExists) {
		t.Fatal("new command for a computer that reported", err)
	}
	if err := f.pairs.again(ctx, admin, "nobody"); !errors.Is(err, errComputerUnknown) {
		t.Fatal(err)
	}
}

func TestPairingWaitsForTheApplianceAndContinues(t *testing.T) {
	f := newPairFixture(t)
	admin := f.admin
	code := f.create(t)
	f.setups.active = "somebody"
	f.want(t, code, f.block, agentsetup.PairWait)
	f.setups.active = ""
	f.pairs.trial = func() bool { return true }
	f.want(t, code, f.block, agentsetup.PairWait)
	f.pairs.trial = nil
	if known, err := f.setups.saved(); err != nil || len(known) != 0 {
		t.Fatal("begun while waiting", known, err)
	}
	f.reason = "bucket already exists"
	f.want(t, code, f.block, agentsetup.PairWorking)
	f.wait(t, f.setups)
	f.want(t, code, f.block, agentsetup.PairStopped)
	f.reason = ""
	if err := f.setups.resume(admin, "laptop"); err != nil {
		t.Fatal(err)
	}
	f.wait(t, f.setups)
	f.want(t, code, f.block, agentsetup.PairRescue)
}

// The code acts for the administrator who created it, with today's rights.
func TestPairingEndsWithTheRightsOfItsAdministrator(t *testing.T) {
	ctx := context.Background()
	f := newPairFixture(t)
	operator := state.VaultCaller{Principal: access.Principal{ID: "operator", Role: access.BackupOperator}}
	if err := f.pairs.create(ctx, operator, f.setup); err == nil {
		t.Fatal("command without administrator")
	}
	code := f.create(t)
	second := consoleAdministrator(t, f.store, "second")
	if _, err := f.store.ChangeConsoleAccount(ctx, second, "ein eigenes passwort", state.AccountDisable, access.Principal{ID: "chef"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.want(t, code, f.block, agentsetup.PairRefused)
	if known, err := f.setups.saved(); err != nil || len(known) != 0 {
		t.Fatal("set up without rights", known, err)
	}
	f.pairs.renew(operator, "laptop")
	f.want(t, code, f.block, agentsetup.PairRefused)
	f.pairs.renew(second, "laptop")
	f.restart()
	f.want(t, code, f.block, agentsetup.PairWorking)
	f.setups.work.Wait()
}

func TestPairingRefusesWhatCannotBecomeAComputer(t *testing.T) {
	ctx, f := context.Background(), newPairFixture(t)
	admin := f.admin
	bad := f.setup
	bad.SourcePath = "home"
	if f.pairs.create(ctx, admin, bad) == nil {
		t.Fatal("bad path")
	}
	listen := f.setups.cfg.Listen
	f.setups.cfg.Listen = "127.0.0.2:9300"
	if err := f.pairs.create(ctx, admin, f.setup); !errors.Is(err, errAgentEndpoint) {
		t.Fatal("certificate that no computer accepts", err)
	}
	f.setups.cfg.Listen = listen
	programs := f.pairs.programs
	f.pairs.programs = &agentPackage{directory: "/nowhere"}
	if err := f.pairs.create(ctx, admin, f.setup); !errors.Is(err, errPairPackage) {
		t.Fatal(err)
	}
	f.pairs.programs = programs
	code := f.create(t)
	// The name is taken between the command and the computer.
	if err := f.store.CreateTarget(ctx, state.Target{ID: "pool-laptop", Kind: "local"}); err != nil {
		t.Fatal(err)
	}
	f.want(t, code, f.block, agentsetup.PairRefused)
	if err := f.pairs.create(ctx, admin, f.setup); !errors.Is(err, errComputerExists) {
		t.Fatal(err)
	}
	for i := range maxAgentPlans {
		next := f.setup
		next.Name = "pc-" + string(rune('a'+i))
		err := f.pairs.create(ctx, admin, next)
		if last := i == maxAgentPlans-1; last != errors.Is(err, errComputerLimit) || !last && err != nil {
			t.Fatal(i, err)
		}
	}
}

func TestPairServiceTakesOnlyTheCode(t *testing.T) {
	f := newPairFixture(t)
	code := f.create(t)
	call := func(method, target, authorization, kind, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.RemoteAddr = "[::ffff:192.0.2.9]:4000"
		if authorization != "" {
			r.Header.Set("Authorization", authorization)
		}
		if kind != "" {
			r.Header.Set("Content-Type", kind)
		}
		w := httptest.NewRecorder()
		f.pairs.serve(w, r)
		return w
	}
	good, question := "Bearer "+code, `{"format":1,"request":""}`
	for name, w := range map[string]struct {
		got  *httptest.ResponseRecorder
		want int
	}{
		"no code":       {call("GET", agentsetup.PairProgramPath, "", "", ""), 401},
		"code in query": {call("GET", agentsetup.PairProgramPath+"?code="+code, good, "", ""), 401},
		"other code":    {call("GET", agentsetup.PairProgramPath, "Bearer "+strings.Repeat("a", 26), "", ""), 403},
		"unknown":       {call("POST", agentsetup.PairPath, "Bearer "+strings.Repeat("a", 26), "application/json", question), 403},
		"path":          {call("GET", "/pair/other", good, "", ""), 404},
		"method":        {call("GET", agentsetup.PairPath, good, "", ""), 404},
		"form":          {call("POST", agentsetup.PairPath, good, "application/x-www-form-urlencoded", question), 400},
		"extra field":   {call("POST", agentsetup.PairPath, good, "application/json", `{"format":1,"request":"","name":"x"}`), 400},
		"too long":      {call("POST", agentsetup.PairPath, good, "application/json", `{"format":1,"request":"`+strings.Repeat("x", 20<<10)+`"}`), 400},
		"question":      {call("POST", agentsetup.PairPath, good, "application/json", question), 200},
	} {
		if w.got.Code != w.want {
			t.Error(name, w.got.Code)
		}
	}
	w := call("GET", agentsetup.PairProgramPath, good, "", "")
	sum, _, err := f.pairs.programs.facts()
	if err != nil || w.Code != 200 || codeHash(w.Body.String()) != sum {
		t.Fatal("programs", w.Code, err)
	}
	body, _ := json.Marshal(agentsetup.PairRequest{Format: 1, Request: f.block})
	if w := call("POST", agentsetup.PairPath, good, "application/json", string(body)); w.Code != 200 || !strings.Contains(w.Body.String(), `"working"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	f.setups.work.Wait()
	if got := f.record(t).Address; got != "192.0.2.9" {
		t.Fatal("address", got)
	}
}

// The page: one form, the command for the session that asked, and its way on.
func TestConnectPageCreatesACommand(t *testing.T) {
	f, admin, root := computerConsole(t)
	writeAgentPrograms(t, filepath.Join(root, "programs"))
	if err := os.WriteFile(filepath.Join(root, "ca.pem"), []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"csrf": {admin.csrf}, "name": {"laptop"}, "path": {"/home/data"}, "retention": {"14"}, "quota": {"500"}, "unit": {"GB"}, "time": {"02:30"}, "zone": {"Europe/Berlin"}}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", connectPath, form); code != 303 {
		t.Fatal("no command", code)
	}
	code, body := catalogBrowserCall(t, f, admin, "GET", connectPath, nil)
	if code != 200 || !strings.Contains(body, "Command for laptop") || !strings.Contains(body, "Waiting for the computer") || !strings.Contains(body, "data-copy") || strings.Contains(body, connectPath+"/again") {
		t.Fatal("command missing", code)
	}
	secret := regexp.MustCompile(`code=([a-z2-7]{26})`).FindStringSubmatch(body)
	if secret == nil {
		t.Fatal("no code")
	}
	// The way of the computer needs no session, only the code.
	r, _ := http.NewRequest("GET", f.URL+agentsetup.PairProgramPath, nil)
	r.Header.Set("Authorization", "Bearer "+secret[1])
	res, err := admin.client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(res.Body)
	res.Body.Close()
	if sum := sha256.Sum256(data); err != nil || res.StatusCode != 200 || !strings.Contains(body, hex.EncodeToString(sum[:])) {
		t.Fatal("programs differ from the command", res.StatusCode, err)
	}
	// Another session sees that somebody is on it, not the code.
	f.server.browser.pairs.codes["laptop"] = pairCode{secret[1], "another session"}
	if _, body := catalogBrowserCall(t, f, admin, "GET", connectPath, nil); strings.Contains(body, secret[1]) || !strings.Contains(body, connectPath+"/again") {
		t.Fatal("code of another session")
	}
	if code, _ := catalogBrowserCall(t, f, admin, "POST", connectPath+"/again", url.Values{"csrf": {admin.csrf}, "id": {"laptop"}}); code != 303 {
		t.Fatal("again", code)
	}
	if _, body := catalogBrowserCall(t, f, admin, "GET", connectPath, nil); strings.Contains(body, secret[1]) || !strings.Contains(body, "Command for laptop") {
		t.Fatal("no new command")
	}
	// Importing without a file names the file.
	form.Set("name", "desktop")
	form.Set("way", "file")
	if code, body := catalogBrowserCall(t, f, admin, "POST", connectPath, form); code != 422 || !strings.Contains(body, `id="error-request"`) {
		t.Fatal("import without file", code)
	}
}

// The request comes as a file in the same form.
func TestConnectPageImportsARequestFile(t *testing.T) {
	f, admin, root := computerConsole(t)
	if err := errors.Join(os.WriteFile(filepath.Join(root, "ca.pem"), []byte("synthetic"), 0o600), secrets.InitializeIdentity(filepath.Join(root, "computer"))); err != nil {
		t.Fatal(err)
	}
	recipient, err := secrets.ReadRecipient(filepath.Join(root, "computer/recipient.txt"))
	if err != nil {
		t.Fatal(err)
	}
	block := computerRequest(t, filepath.Join(root, "request"), filepath.Join(root, "computer/recipient.txt"), recipient)
	send := func(csrf string, extra ...string) int {
		boundary := "xxBOUNDARYxx"
		var body strings.Builder
		fields := append([]string{"csrf", csrf, "name", "laptop", "path", "/home/data", "retention", "14", "quota", "500", "unit", "GB", "time", "02:30", "zone", "Europe/Berlin", "way", "file"}, extra...)
		for i := 0; i < len(fields); i += 2 {
			body.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + fields[i] + "\"\r\n\r\n" + fields[i+1] + "\r\n")
		}
		body.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"request\"; filename=\"pc-anfrage.txt\"\r\nContent-Type: text/plain\r\n\r\n" + block + "\r\n--" + boundary + "--\r\n")
		r, _ := http.NewRequest("POST", f.URL+connectPath, strings.NewReader(body.String()))
		r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		r.Header.Set("Origin", f.URL)
		for _, c := range admin.cookies {
			r.AddCookie(c)
		}
		res, err := admin.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := send("wrong"); code != 403 {
		t.Fatal("form protection", code)
	}
	if code := send(admin.csrf, "name", "twice"); code != 400 {
		t.Fatal("field twice", code)
	}
	if code := send(admin.csrf, "agent", "x"); code != 400 {
		t.Fatal("unknown field", code)
	}
	if code := send(admin.csrf); code != 303 {
		t.Fatal("import", code)
	}
	f.server.browser.computers.work.Wait()
	if _, err := f.server.browser.computers.read("laptop"); err != nil {
		t.Fatal(err)
	}
}
