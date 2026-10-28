package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/load"
	"ur-backupos/internal/state"
)

func poolForm(snapshot state.Snapshot, pools []state.JobPool) *browserConfigurationForm {
	f := &browserConfigurationForm{Action: "/admin/pools/new", Back: "/admin/pools", Submit: "Jobpool anlegen"}
	f.Fields = []browserField{
		{Name: "id", Label: "Kennung", Hint: "Kleinbuchstaben, Ziffern, Bindestrich oder Unterstrich; maximal 64 Zeichen."},
		{Name: "time", Label: "Fensterbeginn", Value: "02:00", Hint: "Täglicher Beginn im 24-Stunden-Format HH:MM."},
		{Name: "zone", Label: "Zeitzone", Value: "Europe/Berlin", Hint: "IANA-Zeitzone, zum Beispiel Europe/Berlin oder UTC."},
		{Name: "window", Label: "Startfenster in Minuten", Value: "240", Hint: "1 bis 720 Minuten. Danach beginnen keine weiteren Jobs; laufende Sicherungen dürfen fertig werden."},
		{Name: "parallel", Label: "Maximal parallele Jobs", Value: "2", Hint: "1 bis 8. Gemeinsame Quellen und Ziele bleiben exklusiv gesperrt."},
		{Name: "cpu", Label: "CPU-Grenze in Prozent", Value: "75", Hint: "Neue Jobs starten nur unterhalb dieser Grenze. Erlaubt: 1 bis 95."},
		{Name: "memory", Label: "RAM-Grenze in Prozent", Value: "85", Hint: "Belegter Arbeitsspeicher unter Berücksichtigung von MemAvailable. Erlaubt: 1 bis 95."},
		{Name: "io", Label: "I/O-Druckgrenze in Prozent", Value: "10", Hint: "PSI some avg10: Anteil der Wartezeit auf I/O, keine Laufwerksauslastung. Erlaubt: 1 bis 50."},
		{Name: "network", Label: "Netzbudget in Mbit/s", Value: "800", Hint: "Summe aus Empfang und Versand aller Netzschnittstellen ohne Loopback. Erlaubt: 1 bis 1000000."},
		{Name: "gap", Label: "Abstand zwischen Starts in Sekunden", Value: "20", Hint: "5 bis 300 Sekunden, damit die Last neuer Jobs messbar wird."},
		{Name: "policy", Label: "Backuppläne im Pool", Multiple: true, Hint: "1 bis 32 Pläne. Der Pool ersetzt deren einzelne Zeitpläne. Bereits gestartete oder ungeklärte Jobs verhindern die Zuordnung."},
	}
	used := map[string]bool{}
	for _, p := range pools {
		for _, id := range p.PolicyIDs {
			used[id] = true
		}
	}
	for _, p := range snapshot.Policies {
		if !used[p.ID] {
			f.Fields[len(f.Fields)-1].Options = append(f.Fields[len(f.Fields)-1].Options, browserOption{p.ID, p.ID})
		}
	}
	return f
}
func poolWindowLabel(p state.JobPool) string {
	return fmt.Sprintf("%02d:%02d · %s · %d min", p.Hour, p.Minute, p.Zone, p.WindowMinutes)
}
func (b *browserUI) poolRoute(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string)) bool {
	if !strings.HasPrefix(r.URL.Path, "/admin/pools/") {
		return false
	}
	if !c.Principal.Allows(access.ManageConfiguration, access.Scope{}) {
		fail(403, "Jobpools benötigen Administrationsrechte.")
		return true
	}
	if r.URL.Path != "/admin/pools/new" && r.URL.Path != "/admin/pools/detail" {
		fail(404, "Diese Verwaltungsseite ist nicht verfügbar.")
		return true
	}
	pools, err := b.store.JobPools(r.Context())
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	if !load.HostCountersAvailable(r.Context()) {
		v.Notice = "Hostmessung unvollständig: CPU-, RAM-, Netzwerk- und PSI-I/O-Zähler werden benötigt. Neue Poolstarts bleiben gesperrt."
	}
	v.Section = "pools"
	v.ListPath = "/admin/pools"
	if r.URL.Path == "/admin/pools/detail" {
		if r.Method != "GET" {
			fail(405, "Für diese Ansicht sind keine Änderungen verfügbar.")
			return true
		}
		q, e := url.ParseQuery(r.URL.RawQuery)
		if e != nil || len(q) != 1 || len(q["id"]) != 1 || !identifiers.Valid(q.Get("id")) {
			fail(400, "Eine gültige öffentliche Kennung ist erforderlich.")
			return true
		}
		for _, p := range pools {
			if p.ID == q.Get("id") {
				now := time.Now().UTC()
				window, e := p.Window(now)
				if e != nil {
					fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
					return true
				}
				stats, e := b.store.JobPoolStatus(r.Context(), p.ID, now)
				if e != nil {
					fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
					return true
				}
				status := v.Text("Wartet auf Startfenster")
				if window.Open {
					status = v.Text("Startfenster geöffnet")
				}
				v.Title = p.ID
				detail := &browserWorkspace{ID: p.ID, Kind: "pool", Back: "/admin/pools", BackLabel: "Jobpools", Description: "Gemeinsames Startfenster mit lastabhängiger Freigabe. Fehlende oder veraltete Messwerte verhindern neue Starts. Die Ausführung benötigt weiterhin ein freigegebenes Backupbackend."}
				detail.Facts = []browserFact{
					{Label: "Startfenster", Value: poolWindowLabel(p)}, {Label: "Zustand", Value: status},
					{Label: "Fensterbeginn (UTC)", Value: v.Date(window.Start)}, {Label: "Fensterende (UTC)", Value: v.Date(window.End)},
					{Label: "Maximal parallele Jobs", Value: v.Number(p.MaxParallel)},
					{Label: "Lastgrenzen", Value: fmt.Sprintf("CPU %d%% · RAM %d%% · PSI I/O %d%% · %d Mbit/s", p.CPU, p.Memory, p.IOPressure, p.NetworkMbps)},
					{Label: "Abstand zwischen Starts in Sekunden", Value: v.Number(p.StartGapSeconds)},
					{Label: "Wartende Jobs", Value: v.Number(stats.Queued)}, {Label: "Aktive oder ungeklärte Jobs", Value: v.Number(stats.Active)},
					{Label: "Verpasstes Startfenster", Value: v.Number(stats.Missed)},
				}
				for _, id := range p.PolicyIDs {
					detail.Related = append(detail.Related, browserFact{Label: "Backupplan", Value: id, Href: "/admin/plans/detail?id=" + id})
				}
				v.Workspace = detail
				b.render(w, 200, *v)
				return true
			}
		}
		fail(404, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben.")
		return true
	}
	if b.recovery {
		fail(403, "Konfiguration benötigt einen Administrator außerhalb des Recoverybetriebs.")
		return true
	}
	snapshot, e := b.store.Snapshot(r.Context())
	if e != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	v.Title = "Jobpool anlegen"
	v.Form = poolForm(snapshot, pools)
	if r.Method == "GET" {
		if r.URL.RawQuery != "" {
			fail(400, "Ungültiger Verwaltungsaufruf.")
		} else {
			b.render(w, 200, *v)
		}
		return true
	}
	if r.Method != "POST" {
		fail(405, "Für diese Ansicht sind keine Änderungen verfügbar.")
		return true
	}
	values := map[string]string{}
	for i := range v.Form.Fields {
		f := &v.Form.Fields[i]
		f.Value = r.PostForm.Get(f.Name)
		values[f.Name] = f.Value
		if f.Multiple {
			f.Values = append([]string(nil), r.PostForm[f.Name]...)
		}
	}
	setError := func(name, message string) {
		for i := range v.Form.Fields {
			if v.Form.Fields[i].Name == name {
				v.Form.Fields[i].Error = message
			}
		}
		v.Error = "Eingaben prüfen. Die Konfiguration wurde nicht gespeichert."
	}
	p := state.JobPool{ID: values["id"], Zone: values["zone"], PolicyIDs: append([]string(nil), r.PostForm["policy"]...)}
	if !identifiers.Valid(p.ID) {
		setError("id", "Eine gültige öffentliche Kennung ist erforderlich.")
	}
	for _, old := range pools {
		if old.ID == p.ID {
			setError("id", "Diese Kennung ist bereits registriert.")
		}
	}
	raw := values["time"]
	if len(raw) == 5 && raw[2] == ':' {
		p.Hour, _ = strconv.Atoi(raw[:2])
		p.Minute, _ = strconv.Atoi(raw[3:])
	}
	if len(raw) != 5 || fmt.Sprintf("%02d:%02d", p.Hour, p.Minute) != raw || p.Hour < 0 || p.Hour > 23 || p.Minute < 0 || p.Minute > 59 {
		setError("time", "Eine gültige Uhrzeit im Format HH:MM eingeben.")
	}
	if _, e := (state.Schedule{ID: "pool", PolicyID: "pool", Zone: p.Zone, Hour: 2}).DueOn("2026-10-28"); e != nil {
		setError("zone", "Eine gültige IANA-Zeitzone eingeben.")
	}
	for _, limit := range []struct {
		name     string
		value    *int
		min, max int
	}{{"window", &p.WindowMinutes, 1, 720}, {"parallel", &p.MaxParallel, 1, 8}, {"cpu", &p.CPU, 1, 95}, {"memory", &p.Memory, 1, 95}, {"io", &p.IOPressure, 1, 50}, {"network", &p.NetworkMbps, 1, 1000000}, {"gap", &p.StartGapSeconds, 5, 300}} {
		n, e := strconv.Atoi(values[limit.name])
		if e != nil || n < limit.min || n > limit.max || strconv.Itoa(n) != values[limit.name] {
			setError(limit.name, "Eine ganze Zahl im angegebenen Bereich eingeben.")
		}
		*limit.value = n
	}
	offered := map[string]bool{}
	for _, o := range v.Form.Fields[len(v.Form.Fields)-1].Options {
		offered[o.Value] = true
	}
	if len(p.PolicyIDs) < 1 || len(p.PolicyIDs) > 32 {
		setError("policy", "1 bis 32 verfügbare Backuppläne auswählen.")
	}
	seen := map[string]bool{}
	for _, id := range p.PolicyIDs {
		if !offered[id] || seen[id] {
			setError("policy", "1 bis 32 verfügbare Backuppläne auswählen.")
		}
		seen[id] = true
	}
	if v.Error != "" {
		b.render(w, 422, *v)
		return true
	}
	if e = b.store.CreateJobPool(r.Context(), c, p); e != nil {
		v.Error = "Pool nicht bestätigt. Kennung, Mitgliedschaft, laufende Jobs und Auditkapazität prüfen; nicht automatisch erneut anlegen."
		b.render(w, 409, *v)
		return true
	}
	http.Redirect(w, r, "/admin/pools/detail?id="+url.QueryEscape(p.ID), 303)
	return true
}
