package server

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/networkprov"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// networkHandoff is the only link to the root helper urbackupos-network: a
// private spool directory. The console writes a small request, a root-owned
// systemd path unit starts the helper, which validates it again, keeps the
// change on trial and writes the status.
type networkHandoff struct {
	dir          string
	listen       netip.Addr
	serverCAFile string
	// current finds the interface of the listen address; tests replace it.
	current func(netip.Addr) (string, netip.Prefix, error)
}

type networkStatus struct {
	Actor     string              `json:"actor"`
	State     string              `json:"state"`
	Config    networkprov.Config  `json:"config"`
	Digest    string              `json:"digest"`
	Address   string              `json:"address"`
	At        time.Time           `json:"at"`
	ExpiresAt *time.Time          `json:"expires_at"`
	Saved     *networkprov.Config `json:"saved"`
	Error     string              `json:"error"`
}

type networkRequest struct {
	Action string             `json:"action"`
	Actor  string             `json:"actor"`
	Config networkprov.Config `json:"config"`
	Digest string             `json:"digest"`
}

type browserNetworkView struct {
	Interface, Address, Mode            string // now
	State, Expires, Trial, TrialAddress string
	CanConfirm, Failed, Working         bool
	Problem                             string
	ServerCA                            string
	FormMode, FormAddress, FormGateway  string
	FormDNS                             string
}

func interfaceOf(want netip.Addr) (string, netip.Prefix, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", netip.Prefix{}, err
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if prefix, err := netip.ParsePrefix(a.String()); err == nil && prefix.Addr().Unmap() == want {
				return iface.Name, prefix, nil
			}
		}
	}
	return "", netip.Prefix{}, errors.New("listen address not found")
}

func newNetworkHandoff(dir string, listen netip.Addr, serverCAFile string) (*networkHandoff, error) {
	info, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("invalid network spool directory")
	}
	return &networkHandoff{dir: dir, listen: listen, serverCAFile: serverCAFile, current: interfaceOf}, nil
}

func (h *networkHandoff) readStatus() (networkStatus, bool) {
	var st networkStatus
	f, err := os.OpenFile(filepath.Join(h.dir, "status.json"), os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return st, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<10 {
		return st, false
	}
	data, err := io.ReadAll(io.LimitReader(f, 8<<10))
	if err != nil || strictjson.Decode(data, &st) != nil {
		return networkStatus{}, false
	}
	if st.State == "trial" && (st.ExpiresAt == nil || !time.Now().Before(*st.ExpiresAt)) {
		st.State = "expired"
	}
	return st, true
}

func (h *networkHandoff) writeRequest(action, actor string, cfg networkprov.Config, digest string) error {
	data, err := json.Marshal(networkRequest{action, actor, cfg, digest})
	if err != nil {
		return err
	}
	tmp := filepath.Join(h.dir, "request.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(h.dir, "request.json"))
}

func (h *networkHandoff) webURL(host, address string) string {
	_, port, err := net.SplitHostPort(host)
	if err != nil {
		return ""
	}
	return "https://" + net.JoinHostPort(address, port)
}

func (b *browserUI) networkPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Die Netzwerkeinstellungen benötigen Administratorrechte.")
		return
	}
	if (r.URL.Path == "/admin/system/network") != (r.Method == http.MethodGet) || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Netzwerk"
	v.Section = "network"
	h := b.network
	if h == nil {
		v.Network = &browserNetworkView{}
		v.Notice = "Die Netzwerkeinstellungen sind auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	view := &browserNetworkView{FormMode: networkprov.ModeDHCP, Mode: v.Text("Automatisch (DHCP)")}
	v.Network = view
	name, prefix, err := h.current(h.listen)
	if err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	view.Interface, view.Address, view.FormAddress = name, prefix.String(), prefix.String()
	if h.serverCAFile != "" {
		view.ServerCA = certificateFingerprint(h.serverCAFile)
	}
	st, known := h.readStatus()
	if known && st.Saved != nil && st.Saved.Mode == networkprov.ModeStatic {
		view.Mode, view.FormMode = v.Text("Fest eingetragen"), networkprov.ModeStatic
		view.FormAddress, view.FormGateway, view.FormDNS = st.Saved.Address, st.Saved.Gateway, strings.Join(st.Saved.DNS, "\n")
	}
	if known && st.State == "trial" && st.Address == h.listen.String() {
		view.Mode = v.Text("Automatisch (DHCP)")
		if st.Config.Mode == networkprov.ModeStatic {
			view.Mode = v.Text("Fest eingetragen")
		}
	}
	const page = "/admin/system/network"
	status := http.StatusOK
	stage := handoffStage(h.dir, networkWait, time.Now())
	switch r.URL.Path {
	case "/admin/system/network/apply":
		// The address of this page may go away at once, so the answer stays
		// here and goes on asking instead of leading to a page that is gone.
		if status = b.networkApply(r, c, &v, view, st); v.Error == "" {
			v.LiveView, view.Working = page, true
		}
	case "/admin/system/network/confirm", "/admin/system/network/revert":
		confirm := r.URL.Path == "/admin/system/network/confirm"
		action := "revert"
		if confirm {
			action = "confirm"
		}
		switch {
		case !known || st.State != "trial" || r.PostForm.Get("digest") != st.Digest:
			v.Error, status = "Es läuft kein Test, der bestätigt werden kann.", http.StatusConflict
		case confirm && st.Address != h.listen.String():
			// Only a browser that came in through the new address proves that
			// it can be reached.
			v.Error, status = "Bestätigen geht nur über die neue Adresse.", http.StatusConflict
		case b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "network-" + action, Detail: networkDetail(st.Config)}) != nil:
			v.Error, status = systemNotRecorded, http.StatusServiceUnavailable
		case h.writeRequest(action, v.Principal.ID, st.Config, st.Digest) != nil:
			v.Error, status = "Anfrage konnte nicht abgelegt werden.", http.StatusServiceUnavailable
		case confirm:
			http.Redirect(w, r, page, http.StatusSeeOther)
			return
		default:
			v.Notice = "Rücknahme gesendet. Gleich gilt wieder die vorherige Einstellung."
			v.LiveView, view.Working = page, true
		}
	}
	if r.Method == http.MethodGet && stage == handoffWorking {
		view.Working = true
		if asked := (networkRequest{}); handoffRequest(h.dir, &asked) && asked.Action == "apply" && asked.Config.Mode == networkprov.ModeStatic {
			address, _, _ := strings.Cut(asked.Config.Address, "/")
			view.TrialAddress = h.webURL(b.host, address)
		}
	} else if r.Method == http.MethodGet && stage == handoffSilent {
		view.Problem = helperSilent
	}
	if view.Working {
		view.State = v.Text("Wird übernommen")
	} else if known {
		switch st.State {
		case "trial":
			view.State, view.Trial, view.Expires = v.Text("Test läuft"), st.Digest, v.Date(*st.ExpiresAt)
			view.CanConfirm = st.Address == h.listen.String()
			if !view.CanConfirm {
				view.TrialAddress = h.webURL(b.host, st.Address)
			}
		case "expired":
			view.State = v.Text("Test abgelaufen")
		case "reverted":
			view.State = v.Text("Zurückgenommen")
		case "failed":
			view.State, view.Failed = v.Text("Fehlgeschlagen"), true
		case "saved":
			view.State = v.Text("Dauerhaft aktiv")
		}
	}
	b.render(w, status, v)
}

func (b *browserUI) networkApply(r *http.Request, c state.VaultCaller, v *browserView, view *browserNetworkView, st networkStatus) int {
	view.FormMode = r.PostForm.Get("mode")
	view.FormAddress, view.FormGateway, view.FormDNS = strings.TrimSpace(r.PostForm.Get("address")), strings.TrimSpace(r.PostForm.Get("gateway")), r.PostForm.Get("dns")
	cfg := networkprov.Config{Interface: view.Interface, Mode: view.FormMode}
	if cfg.Mode == networkprov.ModeStatic {
		cfg.Address, cfg.Gateway, cfg.DNS = view.FormAddress, view.FormGateway, parseNetworks(view.FormDNS)
	}
	cfg, err := networkprov.Normalize(cfg)
	if err != nil {
		v.Error = "Die Angaben passen nicht zusammen. Adresse mit Präfix eintragen, zum Beispiel 192.168.1.20/24. Das Gateway muss im selben Netz liegen."
		return http.StatusUnprocessableEntity
	}
	if st.State == "trial" {
		v.Error = "Es läuft schon ein Test. Erst bestätigen, zurücknehmen oder ablaufen lassen."
		return http.StatusConflict
	}
	active, err := b.store.ActiveExecutions(r.Context())
	if err != nil {
		v.Error = "Zustand konnte nicht geladen werden. Seite erneut öffnen."
		return http.StatusServiceUnavailable
	}
	if active != 0 {
		v.Error = "Es laufen noch Aufträge. Die Änderung würde sie unterbrechen. Bitte warten, bis sie fertig sind."
		return http.StatusConflict
	}
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "network-apply", Detail: networkDetail(cfg)}) != nil {
		v.Error = systemNotRecorded
		return http.StatusServiceUnavailable
	}
	if b.network.writeRequest("apply", v.Principal.ID, cfg, networkprov.Digest(cfg)) != nil {
		v.Error = "Anfrage konnte nicht abgelegt werden."
		return http.StatusServiceUnavailable
	}
	v.Notice = "Test gestartet. In etwa einer halben Minute an der neuen Adresse anmelden und dort bestätigen. Ohne Bestätigung gilt nach zwei Minuten wieder die alte Einstellung."
	if cfg.Mode == networkprov.ModeStatic {
		address, _, _ := strings.Cut(cfg.Address, "/")
		view.TrialAddress = b.network.webURL(b.host, address)
	}
	return http.StatusOK
}

// networkDetail is the setup as an identifier for the audit ledger.
func networkDetail(c networkprov.Config) string {
	if c.Mode != networkprov.ModeStatic {
		return c.Mode
	}
	return c.Mode + "-" + strings.NewReplacer(".", "-", "/", "-").Replace(c.Address)
}

// report turns the status of the helper into an outcome for the audit ledger.
// A running trial and the setup restored at system start are none.
func (h *networkHandoff) report() (systemReport, bool) {
	st, ok := h.readStatus()
	if !ok || st.Actor == "" {
		return systemReport{}, false
	}
	out := systemReport{actor: st.Actor, change: state.SystemChange{Subject: "network-" + st.State, Detail: networkDetail(st.Config)}, at: st.At}
	switch st.State {
	case "saved", "reverted", "default":
		out.ok = true
	case "expired":
		if st.ExpiresAt == nil {
			return systemReport{}, false
		}
		out.at = *st.ExpiresAt
	case "failed":
	default:
		return systemReport{}, false
	}
	return out, true
}
