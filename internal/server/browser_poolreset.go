package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/strictjson"
)

// poolResetPhrase must be typed by the administrator; the helper checks it
// again. The console never runs disk commands itself.
const poolResetPhrase = "POOL LOESCHEN"

// poolCreatePhrase confirms building the first pool on eight empty disks.
const poolCreatePhrase = "POOL ANLEGEN"

// poolHandoff is the link to the root helper urbackupos-pool: a private spool
// directory with request.json (written here) and status.json (written there).
type poolHandoff struct {
	dir       string
	mountRoot string
}

type poolStatus struct {
	State          string    `json:"state"`
	Step           string    `json:"step"`
	At             time.Time `json:"at"`
	Digest         string    `json:"digest"`
	BundleRequired bool      `json:"bundle_required"`
	Error          string    `json:"error"`
}

type browserPoolResetView struct {
	Members        []browserPoolSlot
	Digest         string
	Phrase         string
	State, Step    string
	Running, Done  bool
	Failed         bool
	BundleRequired bool
}

var errPoolConfig = errors.New("invalid pool spool directory or mount root")

func newPoolHandoff(dir, mountRoot string) (*poolHandoff, error) {
	info, err := os.Lstat(dir)
	if err != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !info.IsDir() || info.Mode().Perm()&0o077 != 0 || !filepath.IsAbs(mountRoot) || filepath.Clean(mountRoot) != mountRoot {
		return nil, errPoolConfig
	}
	return &poolHandoff{dir: dir, mountRoot: mountRoot}, nil
}

func (h *poolHandoff) readStatus() (poolStatus, bool) {
	var st poolStatus
	f, err := os.OpenFile(filepath.Join(h.dir, "status.json"), os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return st, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<10 {
		return st, false
	}
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil || strictjson.Decode(data, &st) != nil {
		return poolStatus{}, false
	}
	return st, true
}

func (h *poolHandoff) writeRequest(digest string) error {
	data, _ := json.Marshal(map[string]string{"action": "reset", "digest": digest, "confirm": poolResetPhrase})
	return h.publish(data)
}

func (h *poolHandoff) writeCreate(digest string, targets []storageprov.Target) error {
	data, _ := json.Marshal(struct {
		Action  string               `json:"action"`
		Digest  string               `json:"digest"`
		Confirm string               `json:"confirm"`
		Targets []storageprov.Target `json:"targets"`
	}{"create", digest, poolCreatePhrase, targets})
	return h.publish(data)
}

func (h *poolHandoff) publish(data []byte) error {
	tmp := filepath.Join(h.dir, "request.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(h.dir, "request.json"))
}

// poolReset fills the reset panel and handles the POST. It reports whether
// the page should be rendered with the given status code.
func (b *browserUI) poolReset(r *http.Request, v *browserView, view *browserPoolView, devices []storageprov.Device) int {
	h := b.poolSpool
	if h == nil {
		return http.StatusOK
	}
	members, err := storageprov.PoolMembers(devices, h.mountRoot)
	if err != nil || len(members) != storageprov.PoolSlots {
		return http.StatusOK
	}
	rv := &browserPoolResetView{Digest: storageprov.ResetDigest(members), Phrase: poolResetPhrase}
	for _, m := range members {
		rv.Members = append(rv.Members, browserPoolSlot{Slot: m.Slot, Serial: m.Serial})
	}
	for i := range rv.Members {
		for _, d := range devices {
			if d.Serial == rv.Members[i].Serial {
				rv.Members[i].Size = v.size(float64(d.Size))
			}
		}
	}
	view.Reset = rv
	status := http.StatusOK
	if r.URL.Path == "/admin/storage/pool/reset" && r.Method == http.MethodPost {
		switch {
		case r.PostForm.Get("confirm") != poolResetPhrase || r.PostForm.Get("digest") != rv.Digest:
			v.Error = "Die Bestätigung stimmt nicht oder der Pool hat sich geändert. Seite neu laden und erneut prüfen."
			status = http.StatusConflict
		case h.writeRequest(rv.Digest) != nil:
			v.Error = "Anfrage konnte nicht abgelegt werden."
			status = http.StatusServiceUnavailable
		default:
			v.Notice = "Auftrag übergeben. Der Status erscheint hier; Seite neu laden."
		}
	}
	if st, ok := h.readStatus(); ok {
		rv.Step, rv.BundleRequired = st.Step, st.BundleRequired
		switch st.State {
		case "running":
			rv.Running, rv.State = true, v.Text("Läuft")
		case "done":
			rv.Done, rv.State = true, v.Text("Abgeschlossen")
		default:
			rv.Failed, rv.State = true, v.Text("Fehlgeschlagen")
		}
	}
	return status
}
