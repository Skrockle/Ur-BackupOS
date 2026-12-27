package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"ur-backupos/internal/state"
)

const (
	diagnosticsPath = "/admin/system/diagnostics"
	diagnosticsKeep = 30 * time.Minute
)

// diagnosticsOffer is the package that was shown last. It lies in memory only,
// and exactly these bytes are downloaded.
type diagnosticsOffer struct {
	mu   sync.Mutex
	data []byte
	sum  string
	at   time.Time
}

func (o *diagnosticsOffer) put(data []byte, at time.Time) string {
	sum := sha256.Sum256(data)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.data, o.sum, o.at = data, hex.EncodeToString(sum[:16]), at
	return o.sum
}

func (o *diagnosticsOffer) take(sum string, now time.Time) ([]byte, time.Time, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if now.Sub(o.at) > diagnosticsKeep {
		o.data = nil
	}
	return o.data, o.at, o.data != nil && o.sum == sum
}

type browserDiagnosticsView struct {
	Content, ID, Size string
	Parts             []browserDiagnosticsPart
	JournalError      bool
}

type browserDiagnosticsPart struct{ Name, Holds string }

func (b *browserUI) diagnosticsPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.CanManage || b.recovery {
		fail(http.StatusForbidden, "Das Diagnosepaket benötigt Administratorrechte.")
		return
	}
	now := time.Now().UTC()
	v.Title = "Diagnose"
	v.Section = "diagnostics"
	view := &browserDiagnosticsView{}
	v.Diagnostics = view
	switch {
	case r.URL.Path == diagnosticsPath+"/download" && r.Method == http.MethodGet:
		q, err := url.ParseQuery(r.URL.RawQuery)
		data, at, ok := b.diagnostics.take(q.Get("id"), now)
		if err != nil || !ok {
			fail(http.StatusNotFound, "Dieses Paket gibt es nicht mehr. Bitte neu erstellen.")
			return
		}
		if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "diagnostics-download"}) != nil {
			fail(http.StatusServiceUnavailable, systemNotRecorded)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="ur-backupos-diagnose-`+at.Format("20060102-150405")+`.json"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data)
		return
	case r.URL.RawQuery != "" || (r.URL.Path == diagnosticsPath) != (r.Method == http.MethodGet):
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	case r.URL.Path == diagnosticsPath:
	case r.URL.Path == diagnosticsPath+"/create":
		data, d, err := b.collectDiagnostics(r.Context(), c, now)
		if err != nil {
			fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
			return
		}
		view.ID, view.Content, view.Size = b.diagnostics.put(data, now), string(data), v.FileSize(uint64(len(data)))
		view.JournalError = d.JournalError
		jobs := 0
		for _, n := range d.Jobs {
			jobs += n
		}
		disks := 0
		if d.Pool != nil {
			disks = len(d.Pool.Slots)
		}
		view.Parts = []browserDiagnosticsPart{
			{v.Text("Version"), d.Build.Commit[:min(12, len(d.Build.Commit))]},
			{v.Text("Dienste"), v.Number(len(d.Services))},
			{v.Text("Platten im Pool"), v.Number(disks)},
			{v.Text("Aufträge"), v.Number(jobs)},
			{v.Text("Fehlgeschlagene Aufträge mit Ursache"), v.Number(len(d.Failures))},
			{v.Text("Zertifikate"), v.Number(len(d.Certificates))},
			{v.Text("Warnungen und Fehler der letzten 7 Tage"), v.Number(len(d.Journal))},
		}
	default:
		fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
		return
	}
	b.render(w, http.StatusOK, v)
}
