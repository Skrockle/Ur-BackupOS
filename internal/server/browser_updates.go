package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
)

const (
	// updateAnswer is how long the helper may take to pick up a request.
	updateAnswer = 90 * time.Second
	// updateWork is longer than the helper may run (TimeoutStartSec, 45 min).
	updateWork = 50 * time.Minute
	// uploadPause bounds a stalled upload, uploadLimit a slow one.
	uploadPause = 30 * time.Second
	uploadLimit = 25 * time.Minute
	// updateReserve stays free for the state database and its backup.
	updateReserve = 512 << 20
	uploadPart    = sysupdate.PackageFile + ".part"
)

// systemShare holds what the running slot says about itself.
var systemShare = "/usr/share/urbackupos"

// updateHandoff passes an uploaded package to the root helper
// urbackupos-sysupdate. The helper trusts nothing but the signature; this side
// only stores the file, asks and shows the answer.
type updateHandoff struct {
	dir, spool, bootID string
	system             sysupdate.System
	free               func(string) (uint64, error)

	upload sync.Mutex // one upload at a time
	mu     sync.Mutex
	asked  sysupdate.Request // not answered yet
}

type browserUpdateView struct {
	Ready, Busy, Uploading, Trial bool
	Name, Phase, Reason           string
	New                           string // version of the package
	Next                          string // prepare or start
	Changed                       string
	Success                       bool
	MaxBytes                      int64
	Steps                         []browserUpdateStep
	Code                          bool // the second factor is asked again
}

type browserUpdateStep struct{ Text, State string }

func newUpdateHandoff(dir, requests string) (*updateHandoff, error) {
	for _, d := range []string{dir, requests} {
		info, err := os.Lstat(d)
		if err != nil || !filepath.IsAbs(d) || filepath.Clean(d) != d || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
			return nil, errors.New("invalid update directory")
		}
	}
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return nil, errors.New("boot identity not readable")
	}
	h := &updateHandoff{dir: dir, spool: requests, bootID: strings.TrimSpace(string(id)), free: freeSpace}
	// An interrupted upload is worth nothing.
	_ = os.Remove(filepath.Join(dir, uploadPart))
	// Without a version there is no update, but the server has to start.
	h.system, _ = sysupdate.ReadSystem(systemShare)
	return h, nil
}

// updateFields are the form fields of the page; the upload reads its own.
func updateFields(path string) ([]string, bool) {
	return []string{"csrf", "code"}, strings.HasPrefix(path, "/admin/system/updates/")
}

func (h *updateHandoff) readStatus() (sysupdate.Status, bool) {
	var st sysupdate.Status
	data, err := spool.Read(filepath.Join(h.dir, sysupdate.StatusFile), 8<<10)
	if err != nil || strictjson.Decode(data, &st) != nil {
		return sysupdate.Status{}, false
	}
	return st, true
}

// trial tells whether this start is the attempt with a new version. Everything
// written now is lost if the appliance returns to the old version, so the
// console only reads, agents wait and no audit state leaves the appliance.
func (h *updateHandoff) trial() bool {
	if h == nil {
		return false
	}
	st, ok := h.readStatus()
	return ok && st.Action == sysupdate.ActionStart && st.BootID != h.bootID && (st.State == sysupdate.Trying || st.State == sysupdate.Working)
}

// look is the last answer of the helper, or the request it has not answered.
func (h *updateHandoff) look(now time.Time) sysupdate.Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, ok := h.readStatus()
	if h.asked.Action != "" && (!ok || st.At.Before(h.asked.At)) {
		st = sysupdate.Status{Action: h.asked.Action, Actor: h.asked.Actor, State: sysupdate.Working, BootID: h.bootID, At: h.asked.At}
		if now.Sub(h.asked.At) > updateAnswer {
			st.State, st.Reason = sysupdate.Failed, "silent"
		}
		return st
	}
	if st.State == sysupdate.Working && st.Action != sysupdate.ActionStart && (st.BootID != h.bootID || now.Sub(st.At) > updateWork) {
		st.State, st.Reason = sysupdate.Failed, "interrupted"
	}
	return st
}

func (h *updateHandoff) send(action, actor string, now time.Time) error {
	request := sysupdate.Request{Action: action, Actor: actor, BootID: h.bootID, At: now}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := spool.Write(filepath.Join(h.spool, sysupdate.RequestFile), request, 0o600); err != nil {
		return err
	}
	h.asked = request
	return nil
}

// refused reports whether the helper declined the start asked for at sent.
func (h *updateHandoff) refused(sent time.Time) bool {
	st, ok := h.readStatus()
	return ok && st.Action == sysupdate.ActionStart && st.State == sysupdate.Failed && !st.At.Before(sent)
}

func (h *updateHandoff) report() (systemReport, bool) {
	st, ok := h.readStatus()
	if !ok || st.Actor == "" {
		return systemReport{}, false
	}
	switch st.State {
	case sysupdate.Checked, sysupdate.Prepared, sysupdate.Done, sysupdate.Returned, sysupdate.Failed:
	default:
		return systemReport{}, false
	}
	good := st.State != sysupdate.Failed && st.State != sysupdate.Returned
	return systemReport{actor: st.Actor, change: state.SystemChange{Subject: "update-" + st.State, Detail: updateDetail(st.Release)}, ok: good, at: st.At}, true
}

// updateDetail names the version in the audit ledger, which takes identifiers.
func updateDetail(r *sysupdate.Release) string {
	if r == nil {
		return ""
	}
	return strings.ReplaceAll(r.Name, ".", "-")
}

// room is the largest file that may be uploaded now.
func (h *updateHandoff) room() int64 {
	free, err := h.free(h.dir)
	if err != nil {
		return 0
	}
	if info, err := os.Lstat(filepath.Join(h.dir, sysupdate.PackageFile)); err == nil && info.Mode().IsRegular() {
		free += uint64(info.Size()) // a new upload replaces it
	}
	if free <= updateReserve {
		return 0
	}
	return int64(min(free-updateReserve, sysupdate.MaxPackage))
}

var (
	errUploadForm    = errors.New("Ungültiges Verwaltungsformular.")
	errUploadSession = errors.New("Sitzung oder Formularschutz ungültig. Erneut anmelden.")
	errUploadRoom    = errors.New("Die Datei ist zu groß, oder auf der Appliance fehlt der Platz.")
	errUploadBroken  = errors.New("Das Hochladen wurde unterbrochen. Bitte erneut versuchen.")
	errUploadStore   = errors.New("Die Datei konnte nicht gespeichert werden.")
)

// receive stores the upload. The form sends its token first, so nothing is
// written for a request without session and form protection. alive repeats the
// session check: a long upload counts as activity, and a signed-out session
// ends it.
func (h *updateHandoff) receive(w http.ResponseWriter, r *http.Request, alive func(token string) bool) error {
	control := http.NewResponseController(w)
	started := time.Now()
	// The server's short limits suit forms, not a file of several hundred MB.
	extend := func() error {
		now := time.Now()
		if now.Sub(started) > uploadLimit {
			return errUploadBroken
		}
		if control.SetReadDeadline(now.Add(uploadPause)) != nil || control.SetWriteDeadline(now.Add(2*uploadPause)) != nil {
			return errUploadBroken
		}
		return nil
	}
	if err := extend(); err != nil {
		return err
	}
	if r.ContentLength <= 0 {
		return errUploadForm
	}
	const envelope = 64 << 10
	r.Body = http.MaxBytesReader(w, r.Body, sysupdate.MaxPackage+envelope)
	form, err := r.MultipartReader()
	if err != nil {
		return errUploadForm
	}
	part, err := form.NextPart()
	if err != nil || part.FormName() != "csrf" || part.FileName() != "" {
		return errUploadForm
	}
	raw, err := io.ReadAll(io.LimitReader(part, 256))
	if err != nil {
		return errUploadForm
	}
	token := string(raw)
	if !alive(token) {
		return errUploadSession
	}
	room := h.room()
	if r.ContentLength > room+envelope {
		return errUploadRoom
	}
	if part, err = form.NextPart(); err != nil || part.FormName() != "package" {
		return errUploadForm
	}
	if part.FileName() == "" {
		return errors.New("Bitte zuerst eine Datei auswählen.")
	}
	return h.store(part, form, room, func() error {
		if err := extend(); err != nil {
			return err
		}
		if !alive(token) {
			return errUploadSession
		}
		return nil
	})
}

func (h *updateHandoff) store(part *multipart.Part, form *multipart.Reader, room int64, tick func() error) (err error) {
	target, tmp := filepath.Join(h.dir, sysupdate.PackageFile), filepath.Join(h.dir, uploadPart)
	for _, old := range []string{target, tmp} {
		if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errUploadStore
		}
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errUploadStore
	}
	defer func() {
		_ = f.Close()
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	buffer := make([]byte, 256<<10)
	last := time.Now()
	for size := int64(0); ; {
		n, readErr := part.Read(buffer)
		if size += int64(n); size > room {
			return errUploadRoom
		}
		if _, err = f.Write(buffer[:n]); err != nil {
			return errUploadStore
		}
		if readErr == io.EOF {
			if size == 0 {
				return errors.New("Bitte zuerst eine Datei auswählen.")
			}
			break
		}
		if readErr != nil {
			return errUploadBroken
		}
		if time.Since(last) > uploadPause/3 {
			if err = tick(); err != nil {
				return err
			}
			last = time.Now()
		}
	}
	if _, more := form.NextPart(); more != io.EOF {
		return errUploadForm
	}
	if f.Sync() != nil || f.Close() != nil || os.Rename(tmp, target) != nil {
		return errUploadStore
	}
	return tick()
}

// updateReason explains a refusal of the helper.
func updateReason(reason string) string {
	switch reason {
	case "not-newer":
		return "Diese Version ist nicht neuer als die installierte."
	case "too-old":
		return "Die installierte Version ist für dieses Update zu alt. Zuerst eine Zwischenversion einspielen."
	case "schema":
		return "Diese Version kann die vorhandenen Verwaltungsdaten nicht lesen."
	case "restic":
		return "Dieses Update bringt eine andere restic-Version mit. Solche Updates sind noch nicht möglich, weil bestehende Pläne sonst gesperrt würden."
	case "rustfs":
		return "Dieses Update bringt eine andere RustFS-Version mit. Solche Updates sind noch nicht möglich, weil ein Rückfall den Pool sonst vielleicht nicht mehr lesen könnte."
	case "package":
		return "Die Datei ist kein vollständiges Updatepaket."
	case "signature":
		return "Die Signatur ist ungültig. Das Paket wird nicht verwendet."
	case "expired":
		return "Die Signatur des Pakets ist abgelaufen. Bitte ein aktuelles Paket verwenden."
	case "no-trust":
		return "Dieses System kennt keinen Schlüssel für Updates."
	case "busy":
		return "Eine andere Systemaufgabe oder ein Auftrag läuft noch."
	case "silent":
		return "Das System hat nicht auf die Anfrage reagiert."
	case "interrupted":
		return "Der Vorgang wurde unterbrochen."
	}
	return "Der Vorgang ist fehlgeschlagen. Einzelheiten stehen im Protokoll."
}

// trialLocked answers every change during the trial of a new version.
const trialLocked = "Die neue Version wird noch geprüft. Änderungen sind erst danach möglich."

// updateNext is the step that the last answer of the helper allows.
func updateNext(st sysupdate.Status) string {
	retry := st.State == sysupdate.Failed && (st.Reason == "busy" || st.Reason == "internal" || st.Reason == "silent" || st.Reason == "interrupted")
	switch {
	case st.State == sysupdate.Checked, retry && st.Action == sysupdate.ActionPrepare:
		return sysupdate.ActionPrepare
	// After a return the version is still in the other slot.
	case st.State == sysupdate.Prepared, st.State == sysupdate.Returned, retry && st.Action == sysupdate.ActionStart:
		return sysupdate.ActionStart
	case retry && st.Action == sysupdate.ActionCheck:
		return sysupdate.ActionCheck
	}
	return ""
}

func (b *browserUI) updatesPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	const page = "/admin/system/updates"
	if !v.CanManage {
		fail(http.StatusForbidden, "Updates benötigen Administratorrechte.")
		return
	}
	if (r.URL.Path == page) != (r.Method == http.MethodGet) || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Updates"
	v.Section = "updates"
	view := &browserUpdateView{}
	v.Update = view
	h := b.updates
	if h == nil || b.power == nil || b.recovery || h.system.Version == 0 {
		v.Notice = "Updates sind auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	// Only a console account can repeat its second factor; a certificate is
	// one. Any other way in may look, but not start.
	view.Code = v.Accounts
	proven := v.Accounts || (r.TLS != nil && len(r.TLS.PeerCertificates) != 0)
	status := http.StatusOK
	step := strings.TrimPrefix(r.URL.Path, page+"/")
	switch r.URL.Path {
	case page:
	case page + "/check", page + "/prepare":
		status, v.Error = b.updateStep(r.Context(), c, v.Principal.ID, step)
	case page + "/start":
		if updateNext(h.look(time.Now().UTC())) != sysupdate.ActionStart {
			status, v.Error = http.StatusConflict, "Dieser Schritt ist gerade nicht möglich."
		} else if !proven || (v.Accounts && b.store.ConfirmConsoleCode(r.Context(), c.Fingerprint, r.PostForm.Get("code"), time.Now()) != nil) {
			status, v.Error = http.StatusUnauthorized, "Der Code stimmt nicht oder wurde schon benutzt. Den nächsten Code aus der App eingeben."
		} else {
			status, v.Error = b.power.start(r.Context(), c, v.Principal.ID, powerUpdate)
		}
	case page + "/cancel":
		if status, v.Error = b.power.cancel(r.Context(), c); v.Error == "" {
			v.Notice = "Abgebrochen. Neue Aufträge starten wieder."
		}
	default:
		fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
		return
	}
	b.updateView(r.Context(), w, status, v, fail)
}

func (b *browserUI) updateView(ctx context.Context, w http.ResponseWriter, status int, v browserView, fail func(int, string)) {
	h, view := b.updates, v.Update
	power := &browserPowerView{}
	if b.powerState(ctx, v, power) != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	v.Power = power // the running jobs
	now := time.Now().UTC()
	st := h.look(now)
	view.Ready, view.Name, view.Trial = true, h.system.Name, h.trial()
	if view.Uploading = !h.upload.TryLock(); !view.Uploading {
		h.upload.Unlock()
	}
	view.Phase, view.Next = st.State, updateNext(st)
	view.Busy = st.State == sysupdate.Working || st.State == sysupdate.Trying || power.Waiting != ""
	if !st.At.IsZero() {
		view.Changed = v.Date(st.At)
	}
	if st.Release != nil {
		view.New = st.Release.Name
	}
	if st.State == sysupdate.Failed {
		view.Reason = updateReason(st.Reason)
	}
	view.Success = st.State == sysupdate.Done
	view.MaxBytes = h.room()
	view.Steps = updateSteps(st, power)
	b.render(w, status, v)
}

// updateSteps shows how far the update is; "" is still to come.
func updateSteps(st sysupdate.Status, power *browserPowerView) []browserUpdateStep {
	at := -1
	switch {
	case power.Waiting == powerUpdate && !power.Sent:
		at = 2
	case power.Waiting == powerUpdate || (st.Action == sysupdate.ActionStart && (st.State == sysupdate.Working || st.State == sysupdate.Trying)):
		at = 3
	case st.State == sysupdate.Working && st.Action == sysupdate.ActionCheck:
		at = 0
	case st.State == sysupdate.Working && st.Action == sysupdate.ActionPrepare:
		at = 1
	}
	if at < 0 {
		return nil
	}
	steps := []browserUpdateStep{{Text: "Paket und Signatur prüfen"}, {Text: "Neue Version vorbereiten"}, {Text: "Laufende Aufträge abwarten"}, {Text: "Neu starten und prüfen"}}
	for i := range steps {
		if i < at {
			steps[i].State = "done"
		} else if i == at {
			steps[i].State = "now"
		}
	}
	return steps
}

// updateStep asks the helper to check or to prepare.
func (b *browserUI) updateStep(ctx context.Context, c state.VaultCaller, actor, action string) (int, string) {
	h := b.updates
	st := h.look(time.Now().UTC())
	if !h.upload.TryLock() {
		return http.StatusConflict, "Es wird schon eine Datei hochgeladen."
	}
	defer h.upload.Unlock()
	if updateNext(st) != action || b.power.waiting() {
		return http.StatusConflict, "Dieser Schritt ist gerade nicht möglich."
	}
	return b.updateAsk(ctx, c, actor, action, updateDetail(st.Release))
}

func (b *browserUI) updateAsk(ctx context.Context, c state.VaultCaller, actor, action, detail string) (int, string) {
	// The next request replaces the answer that watchSystem may not have seen.
	if last, ok := b.updates.report(); ok {
		_ = b.store.CompleteSystemChange(ctx, last.actor, last.change, last.ok, last.at)
	}
	if b.store.RequestSystemChange(ctx, c, state.SystemChange{Subject: "update-" + action, Detail: detail}) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	if b.updates.send(action, actor, time.Now().UTC()) != nil {
		return http.StatusServiceUnavailable, "Anfrage konnte nicht abgelegt werden."
	}
	return http.StatusOK, ""
}

// updateUpload takes the package. It checks session and form protection
// itself, because the common form reader is made for small forms.
func (b *browserUI) updateUpload(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	h := b.updates
	if !v.CanManage || b.recovery {
		fail(http.StatusForbidden, "Updates benötigen Administratorrechte.")
		return
	}
	if h == nil || b.power == nil || h.system.Version == 0 {
		fail(http.StatusNotFound, "Updates sind auf diesem System nicht eingerichtet.")
		return
	}
	if r.URL.RawQuery != "" || len(r.Header.Values("X-CSRF-Token")) != 0 {
		fail(http.StatusBadRequest, "Ungültiges Verwaltungsformular.")
		return
	}
	v.Title = "Updates"
	v.Section = "updates"
	v.Update = &browserUpdateView{Code: v.Accounts}
	refuse := func(status int, message string) {
		v.Error = message
		b.updateView(r.Context(), w, status, v, fail)
	}
	alive := func(token string) bool {
		if v.CSRF == "" || subtle.ConstantTimeCompare([]byte(token), []byte(v.CSRF)) != 1 {
			return false
		}
		r.Header.Set("X-CSRF-Token", token)
		return b.sessions.Check(r, c.Fingerprint, true) == nil
	}
	if !h.upload.TryLock() {
		fail(http.StatusConflict, "Es wird schon eine Datei hochgeladen.")
		return
	}
	st := h.look(time.Now().UTC())
	if st.State == sysupdate.Working || st.State == sysupdate.Trying || b.power.waiting() {
		h.upload.Unlock()
		fail(http.StatusConflict, "Dieser Schritt ist gerade nicht möglich.")
		return
	}
	err := h.receive(w, r, alive)
	h.upload.Unlock()
	switch {
	case errors.Is(err, errUploadSession):
		fail(http.StatusForbidden, err.Error())
		return
	case err != nil:
		refuse(http.StatusUnprocessableEntity, err.Error())
		return
	}
	if status, message := b.updateAsk(r.Context(), c, v.Principal.ID, sysupdate.ActionCheck, ""); message != "" {
		refuse(status, message)
		return
	}
	http.Redirect(w, r, "/admin/system/updates", http.StatusSeeOther)
}

// Step numbers a list from one.
func (v browserView) Step(i int) string { return v.Number(i + 1) }
