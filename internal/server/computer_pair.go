package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// A computer is connected by one command that the console creates
// (docs/architecture/2026-12-31-pair-computer.md). The command carries a code
// for exactly one planned computer; the computer sends its request with it and
// gets its setup file back. Name, directory and rights come from the console.

const (
	pairFormat   = 1
	pairLifetime = 30 * time.Minute // until the computer reports
	pairKept     = 24 * time.Hour   // for the computer that reported
	pairDone     = 15 * time.Minute // a finished one stays on the page
	pairFileLife = 9 * time.Minute  // shorter than the token in the file
)

var (
	errPairPackage = errors.New("this appliance has no agent package")
	errPairStored  = errors.New("pairing not saved")
)

// pairing is one planned computer. The code itself is not stored. Which
// computer it belongs to is decided by the saved setup, which is written once.
type pairing struct {
	Format      int           `json:"format"`
	Setup       ComputerSetup `json:"setup"`
	CodeSHA256  string        `json:"code_sha256"`
	Created     time.Time     `json:"created"`
	Actor       string        `json:"actor"` // who created it; checked again at every use
	Fingerprint string        `json:"fingerprint"`
	Address     string        `json:"address"` // of the computer
	Refused     bool          `json:"refused"` // another computer used the code
	Done        time.Time     `json:"done"`
}

func (p pairing) until() time.Time { return p.Created.Add(pairLifetime) }

type pairOwner struct {
	computers *computerSetupOwner
	programs  *agentPackage
	address   string // of the web listener
	now       func() time.Time
	trial     func() bool // the appliance checks a new version and takes nothing

	mu      sync.Mutex
	records map[string]pairing
	// Only in memory: the code for the session that created it, who it acts for,
	// and the setup file for a computer that lost the answer.
	codes   map[string]pairCode
	callers map[string]state.VaultCaller
	files   map[string]pairFile
	loads   chan struct{}
}

type pairCode struct{ code, session string }

type pairFile struct {
	setup agentsetup.Setup
	until time.Time
}

func newPairOwner(computers *computerSetupOwner, programs *agentPackage, address string) *pairOwner {
	p := &pairOwner{computers: computers, programs: programs, address: address, now: time.Now, records: map[string]pairing{}, codes: map[string]pairCode{}, callers: map[string]state.VaultCaller{}, files: map[string]pairFile{}, loads: make(chan struct{}, 2)}
	entries, _ := os.ReadDir(p.directory())
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		var r pairing
		data, err := privatefs.ReadPrivate(filepath.Join(p.directory(), e.Name()), 32<<10)
		if err == nil && strictjson.Decode(data, &r) == nil && r.Format == pairFormat && r.Setup.Name == name && r.Setup.invalidChoice() == "" && len(r.CodeSHA256) == 2*sha256.Size {
			p.records[name] = r
		}
	}
	return p
}

// caller is who the pairing acts for. The store checks today's rights at every
// use. After a restart only a console account can still be checked; a fixed
// certificate of the configuration has to continue the pairing on the page.
func (p *pairOwner) caller(r pairing) state.VaultCaller {
	if c, ok := p.callers[r.Setup.Name]; ok {
		return c
	}
	// Only an administrator creates pairings. Every use below asks the store,
	// which takes the role from the account and not from here.
	return state.VaultCaller{Principal: access.Principal{ID: r.Actor, Role: access.Administrator}, Fingerprint: r.Fingerprint}
}

func (p *pairOwner) directory() string {
	return filepath.Join(p.computers.cfg.AgentPlans.RuntimeDirectory, "pair")
}

func (p *pairOwner) save(r pairing) error {
	if err := os.Mkdir(p.directory(), 0o700); err != nil && !os.IsExist(err) {
		return errPairStored
	}
	info, err := os.Lstat(p.directory())
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) || spool.Write(filepath.Join(p.directory(), r.Setup.Name+".json"), r, 0o600) != nil {
		return errPairStored
	}
	p.records[r.Setup.Name] = r
	return nil
}

// tidy forgets what no computer can use any more. Only the record of the code
// goes; a computer that was set up stays as it is.
func (p *pairOwner) tidy() {
	now := p.now()
	for name, r := range p.records {
		if now.Sub(r.Created) > pairKept || (!r.Done.IsZero() && now.Sub(r.Done) > pairDone) {
			if err := os.Remove(filepath.Join(p.directory(), name+".json")); err == nil || os.IsNotExist(err) {
				delete(p.records, name)
				delete(p.codes, name)
				delete(p.callers, name)
				delete(p.files, name)
			}
		}
	}
}

// create plans a computer and returns nothing but success: the page shows the
// command to the session that asked. A new code for the same name replaces the
// old one as long as no computer reported.
func (p *pairOwner) create(ctx context.Context, caller state.VaultCaller, c ComputerSetup) error {
	if !caller.Principal.Allows(access.ManageConfiguration, access.Scope{}) || !caller.Principal.Allows(access.ManageIdentities, access.Scope{}) {
		return errors.New("computer setup requires an administrator")
	}
	if c.invalidChoice() != "" || c.Request != "" {
		return errors.New("computer setup rejected")
	}
	if _, _, err := p.programs.facts(); err != nil {
		return errPairPackage
	}
	if _, err := p.computers.cfg.AgentEndpoint(p.now()); err != nil {
		return errAgentEndpoint
	}
	if err := p.computers.free(ctx, caller, c); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tidy()
	saved, err := p.computers.saved()
	if err != nil {
		return err
	}
	if contains(saved, c.Name) {
		return errComputerExists
	}
	planned := len(saved)
	for name, r := range p.records {
		if name != c.Name && !contains(saved, name) && p.now().Before(r.until()) {
			planned++
		}
	}
	if planned >= maxAgentPlans {
		return errComputerLimit
	}
	secret := make([]byte, 16)
	if _, err = rand.Read(secret); err != nil {
		return errPairStored
	}
	code := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret))
	if err = p.computers.store.RequestSystemChange(ctx, caller, state.SystemChange{Subject: "pair-create", Detail: c.Name}); err != nil {
		return err
	}
	if err = p.save(pairing{Format: pairFormat, Setup: c, CodeSHA256: codeHash(code), Created: p.now().UTC(), Actor: caller.Principal.ID, Fingerprint: caller.Fingerprint}); err != nil {
		return err
	}
	p.codes[c.Name], p.callers[c.Name] = pairCode{code, caller.Fingerprint}, caller
	return nil
}

// again creates a new code with the values of an unused or expired one.
func (p *pairOwner) again(ctx context.Context, caller state.VaultCaller, name string) error {
	p.mu.Lock()
	r, ok := p.records[name]
	p.mu.Unlock()
	if !ok {
		return errComputerUnknown
	}
	return p.create(ctx, caller, r.Setup)
}

// renew lets an administrator who continues a setup on the page vouch for it,
// so it does not end with the session that began it.
func (p *pairOwner) renew(caller state.VaultCaller, name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r, ok := p.records[name]; ok && caller.Principal.Allows(access.ManageIdentities, access.Scope{}) {
		r.Actor, r.Fingerprint = caller.Principal.ID, caller.Fingerprint
		p.callers[name] = caller
		_ = p.save(r)
	}
}

// list returns the pairings and the commands this session may still see.
func (p *pairOwner) list(session string) ([]pairing, map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tidy()
	var out []pairing
	commands := map[string]string{}
	for name, r := range p.records {
		out = append(out, r)
		if c := p.codes[name]; c.code != "" && c.session == session && p.now().Before(r.until()) {
			if text, err := p.command(c.code); err == nil {
				commands[name] = text
			}
		}
	}
	return out, commands
}

// waiting names what a computer on its way waits for: itself or a person.
func (p *pairOwner) waiting() map[string]string {
	out := map[string]string{}
	if p == nil {
		return out
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, r := range p.records {
		if !r.Done.IsZero() {
			continue
		}
		if _, err := p.computers.read(name); err != nil {
			if p.now().Before(r.until()) {
				out[name] = "Wartet auf den Rechner"
			}
		} else if p.computers.prepared(name) && !p.computers.rescued(name) {
			out[name] = "Rettungsbündel herunterladen"
		}
	}
	return out
}

func codeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// find compares hashes of a random 128-bit code; the time tells nothing.
func (p *pairOwner) find(code string) (pairing, bool) {
	hash := codeHash(code)
	for _, r := range p.records {
		if r.CodeSHA256 == hash {
			return r, true
		}
	}
	return pairing{}, false
}

// redeem answers one question of a computer. It may be repeated any time.
func (p *pairOwner) redeem(ctx context.Context, code, block, address string) agentsetup.PairAnswer {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tidy()
	answer := func(s agentsetup.PairState) agentsetup.PairAnswer {
		return agentsetup.PairAnswer{Format: 1, State: s}
	}
	r, ok := p.find(code)
	if !ok {
		return answer(agentsetup.PairUnknown)
	}
	name := r.Setup.Name
	saved, err := p.computers.read(name)
	known := err == nil
	if !known && !p.now().Before(r.until()) {
		return answer(agentsetup.PairExpired)
	}
	if block == "" {
		out := answer(agentsetup.PairAsk)
		out.SourcePath = r.Setup.SourcePath
		return out
	}
	request, err := agentsetup.DecodeRequest(block)
	if err != nil {
		return answer(agentsetup.PairRefused)
	}
	if p.trial != nil && p.trial() {
		return answer(agentsetup.PairWait)
	}
	caller := p.caller(r)
	if !known {
		if p.computers.busy() {
			return answer(agentsetup.PairWait)
		}
		if p.computers.store.RequestSystemChange(ctx, caller, state.SystemChange{Subject: "pair-accept", Detail: name}) != nil {
			return answer(agentsetup.PairRefused)
		}
		setup := r.Setup
		setup.Request = block
		switch err := p.computers.begin(ctx, caller, setup); {
		case errors.Is(err, errComputerBusy):
			return answer(agentsetup.PairWait)
		case err != nil:
			return answer(agentsetup.PairRefused)
		}
		delete(p.codes, name)
		r.Address = address
		_ = p.save(r)
		return answer(agentsetup.PairWorking)
	}
	if first, err := agentsetup.DecodeRequest(saved.Request); err != nil || first.Fingerprint() != request.Fingerprint() {
		if !r.Refused {
			r.Refused = true
			_ = p.save(r)
		}
		return answer(agentsetup.PairUsed)
	}
	identities, err := p.computers.store.ListIdentities(ctx, caller)
	if err != nil {
		return answer(agentsetup.PairRefused)
	}
	for _, m := range identities {
		if m.ID == saved.agent() && m.State == "active" {
			if r.Done.IsZero() {
				r.Done = p.now().UTC()
				_ = p.save(r)
			}
			delete(p.files, name)
			return answer(agentsetup.PairConnected)
		}
	}
	all, err := p.computers.status()
	if err != nil {
		return answer(agentsetup.PairStopped)
	}
	for _, st := range all {
		if st.Setup.Name != name {
			continue
		}
		switch {
		case st.Running:
			return answer(agentsetup.PairWorking)
		case st.Step != ComputerPrepared:
			return answer(agentsetup.PairStopped)
		case !st.Rescued:
			return answer(agentsetup.PairRescue)
		}
	}
	out := answer(agentsetup.PairReady)
	if f, ok := p.files[name]; ok && p.now().Before(f.until) {
		out.Setup = &f.setup
		return out
	}
	data, err := p.computers.setupFile(ctx, caller, name, p.now())
	if errors.Is(err, errInvitationOpen) {
		return answer(agentsetup.PairWait) // the answer was lost in a restart
	}
	if err != nil {
		return answer(agentsetup.PairStopped)
	}
	setup, err := agentsetup.DecodeSetup(data)
	if err != nil {
		return answer(agentsetup.PairStopped)
	}
	p.files[name] = pairFile{setup, p.now().Add(pairFileLife)}
	out.Setup = &setup
	return out
}

// valid reports whether the code may still load the programs.
func (p *pairOwner) valid(code string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.find(code)
	if !ok {
		return false
	}
	_, err := p.computers.read(r.Setup.Name)
	return err == nil || p.now().Before(r.until())
}

// serve is reached without a session: the code is the only way in.
func (p *pairOwner) serve(w http.ResponseWriter, r *http.Request) {
	code, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if len(r.Header.Values("Authorization")) != 1 || !bearer || len(code) != 26 || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" {
		http.Error(w, "code required", http.StatusUnauthorized)
		return
	}
	switch {
	case r.URL.Path == agentsetup.PairProgramPath && r.Method == http.MethodGet:
		if !p.valid(code) {
			http.Error(w, "the code has expired or is unknown", http.StatusForbidden)
			return
		}
		select {
		case p.loads <- struct{}{}:
			defer func() { <-p.loads }()
		default:
			w.Header().Set("Retry-After", "5")
			http.Error(w, "server busy", http.StatusServiceUnavailable)
			return
		}
		_, size, err := p.programs.facts()
		if err != nil {
			http.Error(w, "agent package missing", http.StatusNotFound)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(agentPackageSend))
		w.Header().Set("Content-Type", "application/x-tar")
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		_, _ = p.programs.write(w)
	case r.URL.Path == agentsetup.PairPath && r.Method == http.MethodPost:
		var in agentsetup.PairRequest
		if decodeClientJSON(w, r, &in, 2*agentsetup.MaxRequestBytes) != 0 || in.Format != 1 {
			http.Error(w, "request rejected", http.StatusBadRequest)
			return
		}
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if ip, err := netip.ParseAddr(host); err == nil {
			host = ip.Unmap().String()
		}
		out := p.redeem(r.Context(), code, in.Request, host)
		w.Header().Set("Content-Type", "application/json")
		if out.State == agentsetup.PairUnknown {
			w.WriteHeader(http.StatusForbidden)
		}
		_ = json.NewEncoder(w).Encode(out)
	default:
		http.Error(w, "route not found", http.StatusNotFound)
	}
}

// command is what the console shows. It trusts only the CA of this appliance,
// ignores curl settings of the user, and checks the programs before it unpacks
// them. The code is never an argument of a program.
func (p *pairOwner) command(code string) (string, error) {
	endpoint, err := p.computers.cfg.AgentEndpoint(p.now())
	if err != nil {
		return "", errAgentEndpoint
	}
	sum, _, err := p.programs.facts()
	if err != nil {
		return "", errPairPackage
	}
	base := "https://" + p.address
	return `bash <<'UR-BACKUPOS'
connect() {
set -euo pipefail
stop() { echo "$1" >&2; exit 1; }
[ "$(uname -s) $(uname -m)" = "Linux x86_64" ] || stop "This agent needs Linux on x86-64."
[ "$(id -u)" != 0 ] || stop "Run this as the user who owns the files, not as root."
command -v curl >/dev/null || stop "curl is missing."
start() { sudo systemctl enable --now "urbackupos-agent@$(id -un)"; }
if [ -e /var/lib/urbackupos-agent/agent.json ]; then start; echo "This computer is already connected."; exit 0; fi
code=` + code + `
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
cat >"$work/ca.pem" <<'CA'
` + strings.TrimSpace(string(endpoint.ServerCAPEM)) + `
CA
printf 'header = "Authorization: Bearer %s"\n' "$code" | curl -q -K - -fS --proto =https --tlsv1.3 --noproxy '*' --cacert "$work/ca.pem" --capath "$work" -o "$work/agent.tar" ` + base + agentsetup.PairProgramPath + `
echo "` + sum + `  $work/agent.tar" | sha256sum -c - >/dev/null || stop "The programs are damaged. Create a new command."
sudo mkdir -p /usr/libexec/urbackupos
sudo tar -xf "$work/agent.tar" -C /usr/libexec/urbackupos --strip-components=1
sudo install -m 0644 "/usr/libexec/urbackupos/urbackupos-agent@.service" /etc/systemd/system/
sudo install -d -m 0700 -o "$(id -un)" /var/lib/urbackupos-agent
UBOS_PAIR_CODE=$code /usr/libexec/urbackupos/urbackupos-agent pair --ca "$work/ca.pem" ` + base + `
start
}
connect </dev/null
UR-BACKUPOS`, nil
}
