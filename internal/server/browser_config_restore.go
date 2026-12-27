package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

const (
	configUploadPath  = configPath + "/restore/upload"
	configReleasePath = configPath + "/release"
	// configSwap is longer than the helper may run (TimeoutStartSec, 30 min).
	configSwap = 32 * time.Minute
)

// browserConfigRestoreView is the way back: a file, what is in it, and after
// the restore the computers that wait for their release.
type browserConfigRestoreView struct {
	Checking, Applying, Uploading bool
	Offer                         *browserConfigOffer
	MaxBytes                      int64
}

type browserConfigOffer struct {
	Content, Device, Version, Created, LastBackup, Address, Accounts string
	Computers                                                        string
	Pool                                                             string
	Moved                                                            bool
}

type browserConfigRelease struct {
	Created, Name string
	Newer         string // a copy in the pool that is newer than this state
	Computers     []browserReleaseRow
	Blocked       []string
}

type browserReleaseRow struct{ ID, Name, LastBackup string }

func (h *configHandoff) file() fileUpload {
	return fileUpload{dir: h.dir, file: configbackup.UploadFile, limit: configbackup.MaxUpload, free: h.free}
}

// restoreLook is the last answer of the helper about a file to put back.
func (h *configHandoff) restoreLook(now time.Time) configbackup.RestoreStatus {
	h.askedMu.Lock()
	asked := h.asked
	h.askedMu.Unlock()
	var st configbackup.RestoreStatus
	data, err := spool.Read(h.at(configbackup.RestoreStatusFile), 64<<10)
	known := err == nil && strictjson.Decode(data, &st) == nil
	if asked.Action != "" && (!known || !st.Asked.Equal(asked.At)) {
		st = configbackup.RestoreStatus{Action: asked.Action, State: configbackup.Working, Asked: asked.At, At: asked.At}
		if now.Sub(asked.At) > configAnswer {
			st.State, st.Reason = configbackup.Failed, "silent"
		}
		return st
	}
	if st.State == configbackup.Working && now.Sub(st.At) > configSwap {
		st.State, st.Reason = configbackup.Failed, "interrupted"
	}
	return st
}

// offered tells whether a checked file may still be applied.
func offered(st configbackup.RestoreStatus, now time.Time) bool {
	return st.Action == configbackup.ActionCheck && st.State == configbackup.Done && st.Summary != nil && now.Sub(st.At) < configbackup.OfferTime
}

func (h *configHandoff) restoreAsk(action, actor, content string, now time.Time) error {
	return h.restoreRequest(configbackup.RestoreRequest{Action: action, Actor: actor, At: now, Content: content})
}

func (h *configHandoff) restoreRequest(req configbackup.RestoreRequest) error {
	if err := spool.Write(filepath.Join(h.spool, configbackup.RestoreRequestFile), req, 0o600); err != nil {
		return err
	}
	h.askedMu.Lock()
	h.asked = req
	h.askedMu.Unlock()
	return nil
}

// configRestoreReporter records a restore that did not happen. A completed one
// is the first entry of the state it brought back.
type configRestoreReporter struct{ h *configHandoff }

func (c configRestoreReporter) report() (systemReport, bool) {
	var st configbackup.RestoreStatus
	data, err := spool.Read(c.h.at(configbackup.RestoreStatusFile), 64<<10)
	if err != nil || strictjson.Decode(data, &st) != nil || st.Action != configbackup.ActionApply || st.State != configbackup.Failed || st.Actor == "" {
		return systemReport{}, false
	}
	return systemReport{actor: st.Actor, change: state.SystemChange{Subject: "config-restore-failed"}, at: st.At}, true
}

func configRestoreReason(reason string) string {
	switch reason {
	case "key":
		return "Der Schlüssel öffnet diese Datei nicht."
	case "content":
		return "Die Datei ist beschädigt oder keine Sicherung der Konfiguration."
	case "newer":
		return "Die Datei stammt von einer neueren Version. Zuerst diese Appliance aktualisieren."
	case "witness":
		return "Diese Konfiguration ist an einen unabhängigen Nachweis gebunden und lässt sich hier nicht zurückspielen."
	case "pool":
		return "Auf diesem Gerät gibt es schon einen anderen Pool. Er bleibt unverändert."
	case "nopool":
		return "Diese Kopie braucht den vorhandenen Pool. Zuerst die heruntergeladene Datei zurückspielen."
	case "copy":
		return "Die Kopie ist nicht erreichbar. Pool prüfen."
	case "busy":
		return "Eine andere Systemaufgabe oder ein Auftrag läuft noch."
	case "start":
		return "Mit dieser Konfiguration startete die Appliance nicht. Es gilt wieder der Stand davor."
	case "interrupted":
		return "Der Vorgang wurde unterbrochen. Es gilt der Stand davor."
	case "request":
		return "Die geprüfte Datei ist abgelaufen. Bitte erneut hochladen."
	}
	return configReason(reason)
}

// configUpload takes the file and the recovery key. The key goes to the helper
// through memory and is deleted there as soon as it is read.
func (b *browserUI) configUpload(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	h := b.config
	if !v.CanManage || b.recovery {
		fail(http.StatusForbidden, "Die Konfiguration sichern nur Administratoren.")
		return
	}
	if h == nil || h.keyDir == "" {
		fail(http.StatusNotFound, "Die Konfigurationssicherung ist auf diesem System nicht eingerichtet.")
		return
	}
	if r.URL.RawQuery != "" || len(r.Header.Values("X-CSRF-Token")) != 0 {
		fail(http.StatusBadRequest, "Ungültiges Verwaltungsformular.")
		return
	}
	now := time.Now().UTC()
	if !h.upload.TryLock() {
		fail(http.StatusConflict, "Es wird schon eine Datei hochgeladen.")
		return
	}
	unlock := func() { h.upload.Unlock() }
	if h.restoreLook(now).State == configbackup.Working {
		unlock()
		fail(http.StatusConflict, "Dieser Schritt ist gerade nicht möglich.")
		return
	}
	fields, err := h.file().receive(w, r, b.formAlive(r, c, v), "key")
	if err == nil && strings.TrimSpace(fields["key"]) == "" {
		_ = os.Remove(h.file().target())
		err = errors.New("Bitte den Schlüssel vom Papier eingeben.")
	}
	status, message := http.StatusOK, ""
	switch {
	case errors.Is(err, errUploadSession):
		unlock()
		fail(http.StatusForbidden, err.Error())
		return
	case err != nil:
		status, message = http.StatusUnprocessableEntity, err.Error()
	case b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "config-check"}) != nil:
		status, message = http.StatusServiceUnavailable, systemNotRecorded
	case writeSecret(filepath.Join(h.keyDir, configbackup.KeyFile), fields["key"]) != nil || h.restoreAsk(configbackup.ActionCheck, v.Principal.ID, "", time.Now().UTC()) != nil:
		_ = os.Remove(filepath.Join(h.keyDir, configbackup.KeyFile))
		status, message = http.StatusServiceUnavailable, "Anfrage konnte nicht abgelegt werden."
	}
	unlock()
	if message != "" {
		v.Error = message
		b.configView(r.Context(), w, status, c, v, fail)
		return
	}
	http.Redirect(w, r, configPath, http.StatusSeeOther)
}

func writeSecret(path, value string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(value)
	return errors.Join(err, f.Close())
}

// configApply replaces the state of this device. The server is stopped for it.
func (b *browserUI) configApply(r *http.Request, c state.VaultCaller, v browserView, now time.Time) (int, string) {
	h := b.config
	if !h.upload.TryLock() {
		return http.StatusConflict, "Es wird schon eine Datei hochgeladen."
	}
	defer h.upload.Unlock()
	st := h.restoreLook(now)
	if !offered(st, now) || r.PostForm.Get("content") != st.Content || h.keyDir == "" {
		return http.StatusConflict, configRestoreReason("request")
	}
	if drained, err := b.store.Drained(r.Context(), now); err != nil || !drained || b.power != nil && b.power.waiting() || b.updates.trial() {
		return http.StatusConflict, configRestoreReason("busy")
	}
	// Everything after this belongs to the state in the file.
	proven := v.Accounts || (r.TLS != nil && len(r.TLS.PeerCertificates) != 0)
	if !proven || (v.Accounts && b.store.ConfirmConsoleCode(r.Context(), c.Fingerprint, r.PostForm.Get("code"), now) != nil) {
		return http.StatusUnauthorized, "Der Code stimmt nicht oder wurde schon benutzt. Den nächsten Code aus der App eingeben."
	}
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "config-restore", Detail: st.Content[:32]}) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	if h.restoreAsk(configbackup.ActionApply, v.Principal.ID, st.Content, now) != nil {
		return http.StatusServiceUnavailable, "Anfrage konnte nicht abgelegt werden."
	}
	return http.StatusOK, ""
}

func (b *browserUI) configDiscard(v browserView, now time.Time) (int, string) {
	h := b.config
	if h.keyDir == "" || h.restoreLook(now).State == configbackup.Working || h.restoreAsk(configbackup.ActionDiscard, v.Principal.ID, "", now) != nil {
		return http.StatusConflict, "Dieser Schritt ist gerade nicht möglich."
	}
	return http.StatusOK, ""
}

// configRelease lets the computers in again, except those that stay out.
func (b *browserUI) configRelease(r *http.Request, c state.VaultCaller, now time.Time) (int, string) {
	if !b.restored.closed() {
		return http.StatusConflict, "Die Rechner sind schon freigegeben."
	}
	rows, err := b.releaseRows(r.Context(), c, browserView{})
	if err != nil {
		return http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen."
	}
	locked := r.PostForm["locked"]
	for _, id := range locked {
		if !slices.ContainsFunc(rows, func(row browserReleaseRow) bool { return row.ID == id }) {
			return http.StatusBadRequest, "Diese Anfrage ist ungültig."
		}
	}
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "config-release"}) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	for _, id := range locked {
		if b.store.RevokeIdentityAuthorized(r.Context(), id, c.Principal, c.Fingerprint, c.Bootstrap, now) != nil {
			return http.StatusServiceUnavailable, "Widerruf nicht bestätigt. Aktuellen Zustand prüfen und erneut versuchen."
		}
	}
	if b.restored.release(c.Principal.ID, now) != nil {
		return http.StatusServiceUnavailable, "Die Freigabe konnte nicht gespeichert werden."
	}
	return http.StatusOK, ""
}

// releaseRows are the computers that the restored state would let in.
func (b *browserUI) releaseRows(ctx context.Context, c state.VaultCaller, v browserView) ([]browserReleaseRow, error) {
	identities, err := b.store.ListIdentities(ctx, c)
	if err != nil {
		return nil, err
	}
	snapshot, err := b.store.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	source := map[string]string{}
	for _, p := range snapshot.Policies {
		source[p.ID] = p.SourceID
	}
	last := map[string]int64{}
	for _, j := range snapshot.Jobs {
		if j.Kind == "backup" && j.State == "succeeded" {
			last[source[j.PolicyID]] = max(last[source[j.PolicyID]], j.FinishedAt)
		}
	}
	var rows []browserReleaseRow
	for _, m := range identities {
		if m.Role != access.Agent || m.State == "revoked" {
			continue
		}
		row := browserReleaseRow{ID: m.ID, Name: strings.Join(m.SourceIDs, ", "), LastBackup: v.Text("noch nie")}
		if row.Name == "" {
			row.Name = m.ID
		}
		newest := int64(0)
		for _, id := range m.SourceIDs {
			newest = max(newest, last[id])
		}
		if newest > 0 {
			row.LastBackup = v.Date(time.Unix(newest, 0))
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// configRestoreView fills in the part of the page about putting a file back.
func (b *browserUI) configRestoreView(ctx context.Context, c state.VaultCaller, v *browserView, now time.Time) error {
	h, view := b.config, v.Config
	if b.restored.closed() {
		rows, err := b.releaseRows(ctx, c, *v)
		if err != nil {
			return err
		}
		view.Release = &browserConfigRelease{Computers: rows}
		if r := b.restored.last(); r != nil {
			view.Release.Created, view.Release.Name, view.Release.Blocked = v.Date(r.Created), r.Name, r.Blocked
		}
	}
	if h.keyDir == "" {
		return nil
	}
	st := h.restoreLook(now)
	out := &browserConfigRestoreView{MaxBytes: h.file().room()}
	view.Restore = out
	if out.Uploading = !h.upload.TryLock(); !out.Uploading {
		h.upload.Unlock()
	}
	switch {
	case st.State == configbackup.Working:
		out.Checking, out.Applying = st.Action != configbackup.ActionApply, st.Action == configbackup.ActionApply
	case st.State == configbackup.Failed && v.Error == "" && now.Sub(st.At) < configOffer:
		v.Error = configRestoreReason(st.Reason)
	case offered(st, now):
		s := st.Summary
		offer := &browserConfigOffer{Content: st.Content, Device: s.Info.Name, Version: s.Info.Version, Created: v.Date(s.Info.Created), LastBackup: v.Text("noch nie"), Address: s.Address, Accounts: strings.Join(s.Accounts, ", "), Computers: v.Number(s.Computers), Moved: s.Moved}
		if s.LastBackup > 0 {
			offer.LastBackup = v.Date(time.Unix(s.LastBackup, 0))
		}
		switch {
		case s.KeepPool:
			offer.Pool = "Pool dieses Geräts, bleibt unverändert"
		case s.Pool:
			offer.Pool = "Vorhandene Platten werden geöffnet"
		default:
			offer.Pool = "Nicht enthalten"
		}
		out.Offer = offer
	}
	return nil
}

// restoredPoint keeps the closed door on the overview.
func (b *browserUI) restoredPoint(v browserView) (browserOpenPoint, bool) {
	if !v.CanManage || !b.restored.closed() {
		return browserOpenPoint{}, false
	}
	return browserOpenPoint{State: "failed", Text: v.Text("Rechner warten auf die Freigabe"), Detail: v.Text("Bis dahin läuft keine Sicherung."), Href: configPath}, true
}

// neverStarts is the shown state of a restore that belongs to the earlier
// system disk.
const neverStarts = "never-starts"

// markRestored corrects what pages say about jobs from before the restore.
func (b *browserUI) markRestored(v *browserView) {
	record := b.restored.last()
	if record == nil {
		return
	}
	if v.ListPath == "/admin/jobs" {
		for i, row := range v.Rows {
			if len(row.Cells) > 2 && row.Cells[2] == "queued" && slices.Contains(record.Waiting, row.ID) {
				v.Rows[i].Cells[2] = neverStarts
			}
		}
	}
	if v.Workspace == nil || v.Section != "jobs" || v.Workspace.Kind != "restore" {
		return
	}
	id := v.Title
	for i, fact := range v.Workspace.Facts {
		if fact.Label != "Zustand" {
			continue
		}
		if fact.Value == "queued" && slices.Contains(record.Waiting, id) {
			v.Workspace.Facts[i].Value = neverStarts
			v.Workspace.Description = ""
		}
		if fact.Value == "succeeded" && b.finishedBefore(id, record.At) {
			v.Workspace.Facts = append(v.Workspace.Facts, browserFact{Label: "Wiederhergestellte Dateien", Value: v.Text("Nicht auf diesem Gerät")})
		}
		break
	}
}

func (b *browserUI) finishedBefore(id string, at time.Time) bool {
	snapshot, err := b.store.Snapshot(context.Background())
	if err != nil {
		return false
	}
	return slices.ContainsFunc(snapshot.Jobs, func(j state.Job) bool { return j.ID == id && j.FinishedAt > 0 && j.FinishedAt < at.Unix() })
}
