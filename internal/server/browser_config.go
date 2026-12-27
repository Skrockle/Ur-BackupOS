package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

const (
	configPath = "/admin/system/config"
	// configAnswer is how long the helper may take to pick up a request,
	// configWork is longer than it may run (TimeoutStartSec, 10 min).
	configAnswer = 90 * time.Second
	configWork   = 11 * time.Minute
	// configOffer is how long a finished file can be fetched. After that a new
	// one is made, with a new code.
	configOffer    = 30 * time.Minute
	configReserve  = 1 << 30
	configSend     = 25 * time.Minute
	configKeepFile = "downloaded.json"
	configAskFile  = "asked.json"
)

// configHandoff asks the root helper urbackupos-config for the encrypted file
// and hands it to the browser. The server never sees its content.
type configHandoff struct {
	dir, spool, recipient string
	store                 *state.Store
	plans                 *AgentPlans
	pool                  *poolHandoff
	notify                *notifier
	free                  func(string) (uint64, error)

	mu sync.Mutex

	keyDir  string     // in memory; empty: files cannot be put back here
	upload  sync.Mutex // one upload at a time
	askedMu sync.Mutex
	asked   configbackup.RestoreRequest

	copied configbackup.CopyRequest // the watcher's last request
}

// configRecord remembers which state a file holds.
type configRecord struct {
	At   time.Time `json:"at"`
	Mark string    `json:"mark"`
}

type browserConfigView struct {
	Ready, Busy, Offer, Code, Key bool
	Changed                       bool // since the last download
	Last                          string
	Size                          string
	KeyGood                       bool
	Restore                       *browserConfigRestoreView
	Release                       *browserConfigRelease
	Copies                        *browserConfigCopies
}

func newConfigHandoff(dir, requests string, store *state.Store, plans *AgentPlans, pool *poolHandoff) (*configHandoff, error) {
	for _, d := range []string{dir, requests} {
		info, err := os.Lstat(d)
		if err != nil || !filepath.IsAbs(d) || filepath.Clean(d) != d || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
			return nil, errors.New("invalid configuration backup directory")
		}
	}
	h := &configHandoff{dir: dir, spool: requests, store: store, plans: plans, pool: pool, free: freeSpace}
	if plans != nil && plans.Setup != nil {
		h.recipient = plans.Setup.RecoveryRecipient
	}
	return h, nil
}

func configFormFields(path string) ([]string, bool) {
	switch path {
	case configPath + "/restore/apply", configPath + "/restore/discard":
		return []string{"csrf", "code", "content"}, true
	case configReleasePath:
		return []string{"csrf", "locked"}, true
	case configCopyPath:
		return []string{"csrf", "copy", "key"}, true
	}
	return []string{"csrf", "code", "key"}, strings.HasPrefix(path, configPath+"/")
}

func (h *configHandoff) at(name string) string { return filepath.Join(h.dir, name) }

func (h *configHandoff) read(name string, value any) bool {
	data, err := spool.Read(h.at(name), 8<<10)
	return err == nil && strictjson.Decode(data, value) == nil
}

// look is the last answer of the helper, or the request it has not answered.
func (h *configHandoff) look(now time.Time) configbackup.Status {
	var st configbackup.Status
	var asked configRecord
	known := h.read(configbackup.StatusFile, &st)
	if h.read(configAskFile, &asked) && (!known || !st.Asked.Equal(asked.At)) {
		st = configbackup.Status{State: configbackup.Working, Asked: asked.At, At: asked.At}
		if now.Sub(asked.At) > configAnswer {
			st.State, st.Reason = configbackup.Failed, "silent"
		}
		return st
	}
	if st.State == configbackup.Working && now.Sub(st.At) > configWork {
		st.State, st.Reason = configbackup.Failed, "interrupted"
	}
	return st
}

func (h *configHandoff) report() (systemReport, bool) {
	var st configbackup.Status
	if !h.read(configbackup.StatusFile, &st) || st.Actor == "" || st.State != configbackup.Done && st.State != configbackup.Failed {
		return systemReport{}, false
	}
	subject := "config-created"
	if st.State == configbackup.Failed {
		subject = "config-failed"
	}
	return systemReport{actor: st.Actor, change: state.SystemChange{Subject: subject}, ok: st.State == configbackup.Done, at: st.At}, true
}

// mark changes when a file made earlier no longer rebuilds this appliance.
func (h *configHandoff) mark(ctx context.Context) (string, error) {
	mark, err := h.store.ConfigurationMark(ctx)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	io.WriteString(sum, mark+"\n")
	if h.plans != nil {
		names, err := agentPlanNames(*h.plans)
		if err != nil {
			return "", err
		}
		for _, name := range names {
			if _, reason := readAgentPlan(*h.plans, name); reason == "" {
				io.WriteString(sum, name+"\n")
			}
		}
	}
	if h.notify != nil {
		if s, err := h.notify.settings(); err == nil {
			_ = json.NewEncoder(sum).Encode(s)
		}
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// last is the newest download. changed also covers a pool that was created or
// rebuilt since: its disks have new keys.
func (h *configHandoff) last(ctx context.Context) (at time.Time, changed bool, err error) {
	var got configRecord
	if !h.read(configKeepFile, &got) {
		return time.Time{}, false, nil
	}
	mark, err := h.mark(ctx)
	if err != nil {
		return got.At, false, err
	}
	changed = mark != got.Mark
	if h.pool != nil {
		if st, ok := h.pool.readStatus(); ok && st.State == "done" && st.At.After(got.At) {
			changed = true
		}
	}
	return got.At, changed, nil
}

var errConfigSpace = errors.New("Auf der Systemplatte fehlt der Platz.")

// create hands the helper a finished copy of the state database.
func (h *configHandoff) create(ctx context.Context, actor string, now time.Time) error {
	if free, err := h.free(h.dir); err != nil || free < configReserve {
		return errConfigSpace
	}
	mark, err := h.mark(ctx)
	if err != nil {
		return err
	}
	snapshot := h.at(configbackup.SnapshotName)
	if err = os.RemoveAll(snapshot); err != nil {
		return err
	}
	if err = h.store.Backup(ctx, snapshot); err != nil {
		return err
	}
	if err = spool.Write(h.at(configAskFile), configRecord{now, mark}, 0o600); err != nil {
		return err
	}
	return spool.Write(filepath.Join(h.spool, configbackup.RequestFile), configbackup.Request{Actor: actor, At: now}, 0o600)
}

// offer opens the finished file as long as it may be fetched.
func (h *configHandoff) offer(now time.Time) (*os.File, configbackup.Status, bool) {
	st := h.look(now)
	if st.State != configbackup.Done || now.Sub(st.At) > configOffer {
		return nil, st, false
	}
	f, err := os.OpenFile(h.at(configbackup.PackageFile), os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return nil, st, false
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != st.Size {
		f.Close()
		return nil, st, false
	}
	return f, st, true
}

func configReason(reason string) string {
	switch reason {
	case "space":
		return errConfigSpace.Error()
	case "recipient":
		return "Der Wiederherstellungsschlüssel dieser Appliance ist nicht hinterlegt."
	case "content":
		return "Die Konfiguration ist unvollständig oder ändert sich gerade. In ein paar Minuten erneut versuchen."
	case "silent":
		return "Der Helfer antwortet nicht. Protokoll prüfen."
	}
	return "Die Sicherung wurde nicht fertig. Bitte erneut versuchen."
}

func (b *browserUI) configPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage || b.recovery {
		fail(http.StatusForbidden, "Die Konfiguration sichern nur Administratoren.")
		return
	}
	step := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, configPath), "/")
	method := http.MethodPost
	if step == "" || step == "download" {
		method = http.MethodGet
	}
	if r.URL.RawQuery != "" || r.Method != method {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Konfiguration"
	v.Section = "config"
	h := b.config
	if h == nil {
		v.Notice = "Die Konfigurationssicherung ist auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	view := &browserConfigView{}
	v.Config = view
	status := http.StatusOK
	now := time.Now().UTC()
	switch step {
	case "":
	case "create":
		status, v.Error = b.configCreate(r, c, v, now)
	case "download":
		b.configDownload(w, r, c, v, fail)
		return
	case "key":
		typed := r.PostForm.Get("key")
		status, v.Error = h.checkKey(typed)
		view.KeyGood = v.Error == ""
	case "restore/copy":
		status, v.Error = b.configCopyCheck(r, c, v, now)
	case "restore/apply":
		status, v.Error = b.configApply(r, c, v, now)
	case "restore/discard":
		status, v.Error = b.configDiscard(v, now)
	case "release":
		status, v.Error = b.configRelease(r, c, now)
	default:
		fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
		return
	}
	b.configView(r.Context(), w, status, c, v, fail)
}

func (b *browserUI) configView(ctx context.Context, w http.ResponseWriter, status int, c state.VaultCaller, v browserView, fail func(int, string)) {
	v.Title = "Konfiguration"
	v.Section = "config"
	if v.Config == nil {
		v.Config = &browserConfigView{}
	}
	h, view, now := b.config, v.Config, time.Now().UTC()
	view.Code = v.Accounts
	at, changed, err := h.last(ctx)
	if err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	view.Ready, view.Key, view.Changed = true, h.recipient != "", changed
	if !at.IsZero() {
		view.Last = v.Date(at)
	}
	f, st, ok := h.offer(now)
	if ok {
		f.Close()
		view.Offer, view.Size = true, v.FileSize(uint64(st.Size))
	}
	view.Busy = st.State == configbackup.Working
	if st.State == configbackup.Failed && v.Error == "" && now.Sub(st.At) < configOffer {
		v.Error = configReason(st.Reason)
	}
	if b.configRestoreView(ctx, c, &v, now) != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	b.configCopiesView(&v)
	b.render(w, status, v)
}

func (b *browserUI) configCreate(r *http.Request, c state.VaultCaller, v browserView, now time.Time) (int, string) {
	h := b.config
	if !h.mu.TryLock() {
		return http.StatusConflict, "Es wird schon eine Sicherung erstellt."
	}
	defer h.mu.Unlock()
	if h.look(now).State == configbackup.Working {
		return http.StatusConflict, "Es wird schon eine Sicherung erstellt."
	}
	// A console account repeats its second factor; a certificate is one.
	proven := v.Accounts || (r.TLS != nil && len(r.TLS.PeerCertificates) != 0)
	if !proven || (v.Accounts && b.store.ConfirmConsoleCode(r.Context(), c.Fingerprint, r.PostForm.Get("code"), now) != nil) {
		return http.StatusUnauthorized, "Der Code stimmt nicht oder wurde schon benutzt. Den nächsten Code aus der App eingeben."
	}
	// The next request replaces the answer that watchSystem may not have seen.
	if last, ok := h.report(); ok {
		_ = b.store.CompleteSystemChange(r.Context(), last.actor, last.change, last.ok, last.at)
	}
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "config-create"}) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	if err := h.create(r.Context(), v.Principal.ID, now); err != nil {
		_ = b.store.CompleteSystemChange(r.Context(), v.Principal.ID, state.SystemChange{Subject: "config-failed"}, false, now)
		if errors.Is(err, errConfigSpace) {
			return http.StatusInsufficientStorage, err.Error()
		}
		return http.StatusServiceUnavailable, configReason("")
	}
	return http.StatusOK, ""
}

func (b *browserUI) configDownload(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	h := b.config
	now := time.Now().UTC()
	f, st, ok := h.offer(now)
	if !ok {
		fail(http.StatusNotFound, "Es liegt keine fertige Sicherung bereit. Bitte eine neue erstellen.")
		return
	}
	defer f.Close()
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "config-download"}) != nil {
		fail(http.StatusServiceUnavailable, systemNotRecorded)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(configSend))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="ur-backupos-konfiguration-`+st.Asked.Format("20060102-150405")+`.age"`)
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size, 10))
	// Only a file that left completely counts as downloaded.
	if n, err := io.Copy(w, io.LimitReader(f, st.Size)); err != nil || n != st.Size || r.Context().Err() != nil {
		return
	}
	var asked configRecord
	if h.read(configAskFile, &asked) && asked.At.Equal(st.Asked) {
		_ = spool.Write(h.at(configKeepFile), asked, 0o600)
	}
}

// checkKey compares the key on paper with the public half on the appliance.
// Nothing is stored.
func (h *configHandoff) checkKey(key string) (int, string) {
	const wrong = "Der Schlüssel passt nicht zu dieser Appliance."
	if h.recipient == "" {
		return http.StatusConflict, configReason("recipient")
	}
	want, err := secrets.ReadRecipient(h.recipient)
	if err != nil {
		return http.StatusServiceUnavailable, configReason("recipient")
	}
	got, err := secrets.RecipientOf(strings.ToUpper(strings.Join(strings.Fields(key), "")))
	if err != nil || got != want {
		return http.StatusUnprocessableEntity, wrong
	}
	return http.StatusOK, ""
}

// configPoint is the open point on the overview.
func (b *browserUI) configPoint(ctx context.Context, v browserView) (browserOpenPoint, bool) {
	if b.config == nil || !v.CanManage || b.recovery {
		return browserOpenPoint{}, false
	}
	at, changed, err := b.config.last(ctx)
	if err != nil || !at.IsZero() && !changed {
		return browserOpenPoint{}, false
	}
	point := browserOpenPoint{State: "attention", Text: v.Text("Konfiguration noch nie heruntergeladen"), Href: configPath}
	if changed {
		point.Text = v.Text("Konfiguration geändert, neue Sicherung nötig")
		point.Detail = v.Text("Zuletzt heruntergeladen") + ": " + v.Date(at)
	}
	return point, true
}
