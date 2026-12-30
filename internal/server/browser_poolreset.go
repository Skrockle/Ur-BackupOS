package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/strictjson"
)

// poolResetPhrase must be typed by the administrator; the helper checks it
// again. The console never runs disk commands itself.
const poolResetPhrase = "POOL LOESCHEN"

// poolCreatePhrase confirms building the first pool on empty disks.
const poolCreatePhrase = "POOL ANLEGEN"

// poolHandoff is the link to the root helper urbackupos-pool: a private spool
// directory with request.json (written here) and status.json (written there).
type poolHandoff struct {
	dir       string
	mountRoot string

	mu    sync.Mutex
	asked poolAsked // the last request of this process
}

type poolStatus struct {
	State          string    `json:"state"`
	Step           string    `json:"step"`
	At             time.Time `json:"at"`
	Digest         string    `json:"digest"`
	BundleRequired bool      `json:"bundle_required"`
	Error          string    `json:"error"`
	Action         string    `json:"action"`
	Started        time.Time `json:"started"`
	Disk           int       `json:"disk"`
	Disks          int       `json:"disks"`
}

type browserPoolResetView struct {
	Digest, Phrase string
	Open           bool // the form was refused and stays in view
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
	return h.publish(data, "reset", digest)
}

// writeCreate names the layout only where it is not the standard pool.
func (h *poolHandoff) writeCreate(digest string, targets []storageprov.Target, shape storageprov.Shape) error {
	if shape.Layout == storageprov.StandardLayout() && len(shape.Reserve) == 0 {
		shape = storageprov.Shape{}
	}
	data, _ := json.Marshal(struct {
		Action  string               `json:"action"`
		Digest  string               `json:"digest"`
		Confirm string               `json:"confirm"`
		Targets []storageprov.Target `json:"targets"`
		Layout  storageprov.Layout   `json:"layout,omitzero"`
		Reserve []string             `json:"reserve,omitempty"`
	}{"create", digest, poolCreatePhrase, targets, shape.Layout, shape.Reserve})
	return h.publish(data, "create", digest)
}

func (h *poolHandoff) publish(data []byte, action, digest string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	asked := poolAsked{action, digest, time.Now().UTC()}
	tmp := filepath.Join(h.dir, "request.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(h.dir, "request.json")); err != nil {
		return err
	}
	h.asked = asked
	return nil
}

// poolReset offers the rebuild of a complete pool and handles the POST. asked
// says that the request was handed over.
func (b *browserUI) poolReset(r *http.Request, v *browserView, view *browserPoolView, members []storageprov.Member, shape storageprov.Shape) (status int, asked bool) {
	if len(members) != shape.Layout.Disks() {
		return http.StatusOK, false
	}
	h := b.poolSpool
	view.Reset = &browserPoolResetView{Digest: storageprov.PoolResetDigest(members, shape), Phrase: poolResetPhrase}
	if r.URL.Path != "/admin/storage/pool/reset" {
		return http.StatusOK, false
	}
	switch {
	case r.PostForm.Get("confirm") != poolResetPhrase || r.PostForm.Get("digest") != view.Reset.Digest:
		view.Reset.Open = true
		v.Error = "Die Bestätigung stimmt nicht oder der Pool hat sich geändert. Seite neu laden und erneut prüfen."
		return http.StatusConflict, false
	case h.writeRequest(view.Reset.Digest) != nil:
		v.Error = "Anfrage konnte nicht abgelegt werden."
		return http.StatusServiceUnavailable, false
	}
	return http.StatusOK, true
}
