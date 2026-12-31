package server

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/state"
)

type browserFact struct{ Label, Value, Href string }
type browserWorkspace struct {
	ID, Kind, Description, Back, BackLabel string
	Facts                                  []browserFact
	Related                                []browserFact
	Selection                              []string
	RunPath                                string
	RestorePath                            string // of a job that is a restore point
	Quota                                  *browserQuotaForm
	Abandon                                *browserAbandonView
}
type browserOption struct{ Value, Label string }
type browserField struct {
	Name, Label, Value, Hint, Error string
	Options                         []browserOption
	Multiple                        bool
	Values                          []string
	Hidden, Multiline, ReadOnly     bool
}

func (f browserField) Selected(value string) bool { return contains(f.Values, value) }

// emptyAction is the one button of an empty list: the way to its first entry.
func (b *browserUI) emptyAction(v browserView, plans bool) browserFact {
	switch v.Section {
	case "sources", "plans", "jobs":
		switch {
		case v.Section == "jobs" && plans:
			return browserFact{Label: "Backuppläne", Href: "/admin/plans"}
		case b.agentConnectable(v):
			return browserFact{Label: "Rechner anbinden", Href: connectPath}
		case v.CanManage && !b.recovery:
			return browserFact{Label: "Rechner registrieren", Href: "/admin/sources/new"}
		}
	case "targets":
		if b.poolSpool != nil && v.CanStorage && !b.recovery {
			return browserFact{Label: "Speicherpool einrichten", Href: "/admin/storage/pool"}
		}
	}
	return browserFact{}
}

type browserConfigurationForm struct {
	Action, Back, Submit                           string
	Fields                                         []browserField
	Heading, Role, AlternateAction, AlternateLabel string
	Facts                                          []browserFact
	Disabled                                       bool
	Unsaved                                        bool
	FactsLabel                                     string
	Catalog                                        *browserCatalog
	AlternateName, AlternateValue                  string
}

func (f browserConfigurationForm) Title() string {
	if f.Heading != "" {
		return f.Heading
	}
	return "Konfiguration"
}
func (f browserConfigurationForm) ContextLabel() string {
	if f.Role != "" {
		return f.Role
	}
	return "Administrator"
}

func browserAllowedFields(path string) []string {
	switch path {
	case "/admin/restores/catalog/load":
		return []string{"csrf", "id", "point", "destination", "paths"}
	case "/admin/restores/catalog/browse":
		return []string{"csrf", "id", "point", "destination", "paths", "catalog", "directory", "at", "add", "remove", "open", "page", "use"}
	case "/admin/restores/new", "/admin/restores/preview", "/admin/restores/create":
		return []string{"csrf", "id", "point", "destination", "paths"}
	case "/admin/prune/new":
		return []string{"csrf", "policy", "window", "keep"}
	case "/admin/pools/new":
		return []string{"csrf", "id", "time", "zone", "window", "parallel", "cpu", "memory", "io", "network", "gap", "policy"}
	case "/admin/storage/pool/reset":
		return []string{"csrf", "digest", "confirm"}
	case "/admin/setup/firewall/apply":
		return []string{"csrf", "scope", "networks"}
	case "/admin/system/network/apply":
		return []string{"csrf", "mode", "address", "gateway", "dns"}
	case "/admin/system/network/confirm", "/admin/system/network/revert":
		return []string{"csrf", "digest"}
	case invitePath:
		return []string{"csrf", "source", "target", "certificate"}
	case connectPath:
		return []string{"csrf", "name", "request", "way", "path", "retention", "quota", "unit", "over", "time", "zone"}
	case "/admin/setup/firewall/confirm":
		return []string{"csrf"}
	case "/admin/targets/quota":
		return []string{"csrf", "id", "limit", "unit"}
	case "/admin/storage/pool/plan":
		return []string{"csrf", "serial"}
	case "/admin/storage/pool/create":
		return []string{"csrf", "serial", "digest", "confirm"}
	case "/admin/sources/new", "/admin/targets/new":
		return []string{"csrf", "id", "kind"}
	case abandonPath:
		return []string{"csrf", "id", "execution", "code"}
	case "/admin/plans/new":
		return []string{"csrf", "id", "source", "target", "schedule", "time", "zone"}
	default:
		return []string{"csrf", "id", "confirmation"}
	}
}
func visibleInventory(snapshot state.Snapshot, p access.Principal) state.Snapshot {
	out := state.Snapshot{}
	for _, v := range snapshot.Sources {
		if p.Allows(access.ReadSource, access.Scope{SourceID: v.ID}) {
			out.Sources = append(out.Sources, v)
		}
	}
	for _, v := range snapshot.Targets {
		if p.Allows(access.ReadRepository, access.Scope{RepositoryIDs: []string{v.ID}}) {
			out.Targets = append(out.Targets, v)
		}
	}
	for _, v := range snapshot.Policies {
		if p.Allows(access.ReadObject, access.Scope{SourceID: v.SourceID, RepositoryIDs: []string{v.TargetID}}) {
			out.Policies = append(out.Policies, v)
		}
	}
	return out
}

// targetKindLabels names a target by where the data lives, not by protocol:
// the internal store also speaks S3, so "S3" alone would be ambiguous.
var targetKindLabels = map[string]string{
	"local": "Interner Speicher (Datenplatten dieser Appliance)",
	"usb":   "USB-Datenträger (Archiv)",
	"s3":    "Externer S3-Speicher (andere Appliance oder Cloud)",
}

// A target with a bucket in the engine of this appliance is internal storage,
// although it is registered as S3.
func targetKindLabel(kind string, buckets []string) string {
	if len(buckets) > 0 {
		kind = "local"
	}
	if label, ok := targetKindLabels[kind]; ok {
		return label
	}
	return kind
}

func configFields(section string, snapshot state.Snapshot, zone string) *browserConfigurationForm {
	f := &browserConfigurationForm{Action: "/admin/" + section + "/new", Back: "/admin/" + section, Submit: "Registrieren"}
	f.Fields = []browserField{{Name: "id", Label: "Kennung", Hint: "Kleinbuchstaben, Ziffern, Bindestrich oder Unterstrich; maximal 64 Zeichen."}}
	switch section {
	case "sources":
		f.Fields = append(f.Fields, browserField{Name: "kind", Label: "Plattform", Value: "qnap", Options: []browserOption{{"qnap", "QNAP NAS"}, {"linux", "Linux"}, {"windows", "Windows"}, {"unraid", "Unraid"}}})
	case "targets":
		f.Fields = append(f.Fields, browserField{Name: "kind", Label: "Zieltyp", Value: "local", Hint: "Wo die Sicherungen liegen: auf den Datenplatten dieser Appliance, auf einem USB-Datenträger oder in einem S3-kompatiblen Speicher außerhalb dieser Appliance.", Options: []browserOption{{"local", targetKindLabels["local"]}, {"usb", targetKindLabels["usb"]}, {"s3", targetKindLabels["s3"]}}})
	case "plans":
		f.Submit = "Backupplan anlegen"
		source, target := browserField{Name: "source", Label: "Rechner"}, browserField{Name: "target", Label: "Sicherungsziel"}
		for _, s := range snapshot.Sources {
			source.Options = append(source.Options, browserOption{s.ID, s.ID})
		}
		for _, t := range snapshot.Targets {
			target.Options = append(target.Options, browserOption{t.ID, t.ID})
		}
		f.Fields = append(f.Fields, source, target, browserField{Name: "schedule", Label: "Ausführung", Value: "manual", Hint: "Ein täglicher Plan berücksichtigt auch den letzten fälligen Termin.", Options: []browserOption{{"manual", "Ohne Zeitplan"}, {"daily", "Täglich"}}}, browserField{Name: "time", Label: "Uhrzeit", Value: "02:00", Hint: "24-Stunden-Format HH:MM. Nur für tägliche Pläne."}, browserField{Name: "zone", Label: "Zeitzone", Value: zone, Hint: "IANA-Zeitzone, zum Beispiel Europe/Berlin oder UTC."})
	}
	// Native selects own their OS popup. Empty metadata cannot create a fake choice.
	for i := range f.Fields {
		if len(f.Fields[i].Options) > 0 && f.Fields[i].Value == "" {
			f.Fields[i].Value = f.Fields[i].Options[0].Value
		}
	}
	return f
}
func workspaceTitle(section string) string {
	switch section {
	case "sources":
		return "Rechner"
	case "targets":
		return "Sicherungsziele"
	case "plans":
		return "Backuppläne"
	}
	return "Aufträge"
}
func configurationTitle(section string) string {
	switch section {
	case "sources":
		return "Rechner registrieren"
	case "targets":
		return "Sicherungsziel registrieren"
	}
	return "Backupplan anlegen"
}
func (b *browserUI) workspaceRoute(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView, fail func(int, string)) bool {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/admin/"), "/")
	if len(parts) == 0 || !contains([]string{"sources", "targets", "plans", "jobs"}, parts[0]) {
		return false
	}
	section := parts[0]
	if section == "jobs" && (len(parts) != 2 || parts[1] != "detail") {
		return false
	}
	if len(parts) > 2 || (len(parts) == 2 && parts[1] != "new" && parts[1] != "detail") {
		fail(404, "Diese Verwaltungsseite ist nicht verfügbar.")
		return true
	}
	if r.Method != "GET" && (len(parts) != 2 || parts[1] != "new") {
		fail(405, "Für diese Ansicht sind keine Änderungen verfügbar.")
		return true
	}
	if len(parts) == 1 {
		return false
	}
	snapshot, err := b.store.Snapshot(r.Context())
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	inventory := visibleInventory(snapshot, c.Principal)
	schedules, err := b.store.Schedules(r.Context())
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	v.Pools, err = b.store.JobPools(r.Context())
	if err != nil {
		fail(503, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return true
	}
	v.Section = section
	v.Title = workspaceTitle(section)
	v.ListPath = "/admin/" + section
	if len(parts) == 2 && parts[1] == "new" {
		if !c.Principal.Allows(access.ManageConfiguration, access.Scope{}) || b.recovery {
			fail(403, "Konfiguration benötigt einen Administrator außerhalb des Recoverybetriebs.")
			return true
		}
		if r.Method == "GET" && r.URL.RawQuery != "" {
			fail(400, "Ungültiger Verwaltungsaufruf.")
			return true
		}
		v.Title = configurationTitle(section)
		v.Form = configFields(section, inventory, b.zone().String())
		if section == "plans" && (len(inventory.Sources) == 0 || len(inventory.Targets) == 0) {
			v.Setup, v.OneWay = true, v.CanConnect && b.computers != nil
			v.Form = nil
			status := 200
			if r.Method != "GET" {
				status = 409
			}
			b.render(w, status, *v)
			return true
		}
		if r.Method == "GET" {
			b.render(w, 200, *v)
			return true
		}
		values := map[string]string{}
		for i := range v.Form.Fields {
			field := &v.Form.Fields[i]
			field.Value = r.PostForm.Get(field.Name)
			values[field.Name] = field.Value
		}
		setError := func(name, message string) {
			for i := range v.Form.Fields {
				if v.Form.Fields[i].Name == name {
					v.Form.Fields[i].Error = message
				}
			}
			v.Error = "Eingaben prüfen. Die Konfiguration wurde nicht gespeichert."
		}
		id := values["id"]
		if !identifiers.Valid(id) {
			setError("id", "Eine gültige öffentliche Kennung ist erforderlich.")
		}
		change := state.Configuration{}
		switch section {
		case "sources":
			if !contains([]string{"linux", "windows", "qnap", "unraid"}, values["kind"]) {
				setError("kind", "Einen angebotenen Typ auswählen.")
			}
			for _, s := range snapshot.Sources {
				if s.ID == id {
					setError("id", "Diese Kennung ist bereits registriert.")
				}
			}
			change.Source = &state.Source{ID: id, Kind: values["kind"]}
		case "targets":
			if !contains([]string{"local", "usb", "s3"}, values["kind"]) {
				setError("kind", "Einen angebotenen Typ auswählen.")
			}
			for _, s := range snapshot.Targets {
				if s.ID == id {
					setError("id", "Diese Kennung ist bereits registriert.")
				}
			}
			change.Target = &state.Target{ID: id, Kind: values["kind"]}
		case "plans":
			sourceOK, targetOK := false, false
			for _, s := range inventory.Sources {
				if s.ID == values["source"] {
					sourceOK = true
				}
			}
			for _, t := range inventory.Targets {
				if t.ID == values["target"] {
					targetOK = true
				}
			}
			for _, p := range snapshot.Policies {
				if p.ID == id {
					setError("id", "Diese Kennung ist bereits registriert.")
				}
			}
			if !sourceOK {
				setError("source", "Einen registrierten Rechner auswählen.")
			}
			if !targetOK {
				setError("target", "Ein registriertes Sicherungsziel auswählen.")
			}
			change.Policy = &state.Policy{ID: id, SourceID: values["source"], TargetID: values["target"]}
			if values["schedule"] == "daily" {
				var hour, minute int
				raw := values["time"]
				if len(raw) != 5 || raw[2] != ':' {
					setError("time", "Eine gültige Uhrzeit im Format HH:MM eingeben.")
				} else {
					h, e1 := strconv.Atoi(raw[:2])
					m, e2 := strconv.Atoi(raw[3:])
					hour, minute = h, m
					if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 || fmt.Sprintf("%02d:%02d", h, m) != raw {
						setError("time", "Eine gültige Uhrzeit im Format HH:MM eingeben.")
					}
				}
				schedule := state.Schedule{ID: id, PolicyID: id, Zone: values["zone"], Hour: hour, Minute: minute}
				// The shared scheduler validates DST, calendar and zone rules.
				if _, err := schedule.DueOn("2026-10-28"); err != nil {
					setError("zone", "Eine gültige IANA-Zeitzone eingeben.")
				}
				change.Schedule = &schedule
			} else if values["schedule"] != "manual" {
				setError("schedule", "Einen angebotenen Typ auswählen.")
			}
		}
		if v.Error != "" {
			b.render(w, 422, *v)
			return true
		}
		if err := b.store.CreateConfiguration(r.Context(), c, change); err != nil {
			v.Error = "Speichern nicht bestätigt. Objektkennung und Auditkapazität prüfen; nicht automatisch erneut anlegen."
			b.render(w, 503, *v)
			return true
		}
		http.Redirect(w, r, v.ListPath+"/detail?id="+url.QueryEscape(id), 303)
		return true
	}
	if len(parts) == 2 {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["id"]) != 1 || !identifiers.Valid(query.Get("id")) {
			fail(400, "Eine gültige öffentliche Kennung ist erforderlich.")
			return true
		}
		id := query.Get("id")
		detail := &browserWorkspace{ID: id, Back: v.ListPath, BackLabel: workspaceTitle(section)}
		found := false
		switch section {
		case "targets":
			for _, t := range inventory.Targets {
				if t.ID == id {
					found = true
					detail.Kind = t.Kind
					detail.Description = "Registriertes Sicherungsziel. Backend und Verschlüsselung müssen vor der ersten Sicherung eingerichtet und geprüft werden."
					buckets := b.targetBuckets[t.ID]
					observed, at := b.observedBuckets()
					detail.Facts = []browserFact{{Label: "Zieltyp", Value: v.Text(targetKindLabel(t.Kind, buckets))}, {Label: "Backend", Value: targetBackend(*v, buckets)}, {Label: "Kapazität", Value: targetCapacity(*v, buckets, observed)}}
					if len(buckets) > 0 {
						detail.Description = "Sicherungsziel im RustFS-Pool der Appliance."
						detail.Facts = append(detail.Facts, targetBucketFacts(*v, buckets, observed, at)...)
						if detail.Quota = b.quotaForm(*v, t.ID, buckets, observed, at); detail.Quota != nil {
							detail.Quota.Free = b.poolFree(r.Context(), *v, time.Now())
						}
					}
				}
			}
		case "plans":
			for _, p := range inventory.Policies {
				if p.ID == id {
					found = true
					detail.Kind = "backup"
					detail.Description = "Gespeicherte Zuordnung und Zeitplanung."
					if v.CanManage && !b.recovery {
						detail.RunPath = "/admin/plans/run"
					}
					detail.Facts = []browserFact{{Label: "Rechner", Value: p.SourceID, Href: "/admin/sources/detail?id=" + p.SourceID}, {Label: "Sicherungsziel", Value: p.TargetID, Href: "/admin/targets/detail?id=" + p.TargetID}, {Label: "Zeitplan", Value: "Ohne Zeitplan"}}
					run := planRun(p, b.planRunFacts(r.Context(), c, snapshot.Jobs, schedules, v.Pools))
					execution := browserFact{Label: "Ausführung", Value: planRunText(*v, run), Href: b.planRunHref(*v, run)}
					labels := browserScheduleDescriptions(p.ID, schedules)
					for _, pool := range v.Pools {
						if contains(pool.PolicyIDs, p.ID) {
							labels = []string{v.Text("Jobpool") + " · " + poolWindowLabel(pool)}
						}
					}
					if len(labels) > 0 {
						detail.Facts = detail.Facts[:2]
						for _, label := range labels {
							detail.Facts = append(detail.Facts, browserFact{Label: "Zeitplan", Value: label})
						}
					}
					detail.Facts = append(detail.Facts, execution)
				}
			}
		case "jobs":
			for _, row := range visibleBrowserJobs(snapshot, c.Principal) {
				if row.ID == id {
					found = true
					detail.Kind = row.Cells[1]
					detail.Description = "Auftragszustand aus der dauerhaften Steuerung. Ein wartender Auftrag ist keine abgeschlossene Sicherung."
					detail.Facts = []browserFact{{Label: "Art", Value: row.Cells[1]}, {Label: "Zustand", Value: row.Cells[2]}, {Label: "Rechner", Value: row.Cells[3], Href: "/admin/sources/detail?id=" + row.Cells[3]}, {Label: "Sicherungsziel", Value: row.Cells[4]}}
					if identifiers.Valid(row.Cells[4]) {
						detail.Facts[3].Href = "/admin/targets/detail?id=" + row.Cells[4]
					}
					for _, j := range snapshot.Jobs {
						if j.ID != id {
							continue
						}
						if j.PolicyID != "" {
							detail.Facts = append(detail.Facts, browserFact{Label: "Backupplan", Value: j.PolicyID, Href: "/admin/plans/detail?id=" + url.QueryEscape(j.PolicyID)})
						}
						if points := b.restorePoints(c, *v, visibleJobs(snapshot, c.Principal)); slices.ContainsFunc(points, func(p restorePoint) bool { return p.job.ID == id }) {
							detail.RestorePath = "/admin/restores/new?point=" + url.QueryEscape(id)
						}
						if j.FailureStage != "" {
							detail.Facts = append(detail.Facts, browserFact{Label: "Fehlgeschlagener Schritt", Value: failureStageLabel(j.FailureStage)}, browserFact{Label: "Fehlerart", Value: failureClassLabel(j.FailureClass)})
						}
						detail.Facts = append(detail.Facts, v.backupFacts(j)...)
						if j.Abandoned {
							detail.Facts = append(detail.Facts, browserFact{Label: "Vom Betrieb geschlossen", Value: "Abbruch bestätigt. Zurückgeholte Dateien sind unvollständig."})
						}
					}
					if row.Cells[1] == "restore" {
						intent, err := b.store.RestoreRequest(r.Context(), c, id)
						if err != nil {
							v.Notice = "Gespeicherte Restoreauswahl ist nicht verfügbar. Der Auftragszustand allein erteilt keine neue Restorefreigabe."
						} else {
							detail.Facts = append(detail.Facts, browserFact{Label: "Sicherungspunkt", Value: intent.PointJobID, Href: "/admin/jobs/detail?id=" + url.QueryEscape(intent.PointJobID)}, browserFact{Label: "Restoreziel", Value: intent.DestinationID}, browserFact{Label: "Angelegt", Value: v.Date(intent.Created)})
							detail.Selection = append([]string(nil), intent.Paths...)
							detail.Facts = append(detail.Facts, b.restoredOwnerFacts(r.Context(), c, v, id)...)
						}
						if claim, ok := b.abandonable(r.Context(), *v, id); ok {
							detail.Abandon = &browserAbandonView{JobID: id, ExecutionID: claim.ExecutionID}
						}
					}
				}
			}
		}
		if !found {
			fail(404, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben.")
			return true
		}
		for _, p := range inventory.Policies {
			if section == "targets" && p.TargetID == id {
				detail.Related = append(detail.Related, browserFact{Label: "Backupplan", Value: p.ID, Href: "/admin/plans/detail?id=" + p.ID})
			}
		}
		v.Title = id
		v.Workspace = detail
		b.render(w, 200, *v)
		return true
	}
	// Shared table navigation is handled by the main router below.
	return false
}

func browserPlanRows(inventory state.Snapshot, schedules []state.Schedule, v browserView, facts planRunFacts) []browserRow {
	rows := []browserRow{}
	for _, p := range inventory.Policies {
		labels := browserScheduleDescriptions(p.ID, schedules)
		for _, pool := range v.Pools {
			if contains(pool.PolicyIDs, p.ID) {
				labels = []string{v.Text("Jobpool") + " · " + poolWindowLabel(pool)}
			}
		}
		schedule := v.Text("Ohne Zeitplan")
		if len(labels) == 1 {
			schedule = labels[0]
		} else if len(labels) > 1 {
			schedule = v.Number(len(labels)) + " " + v.Text("Termine")
		}
		rows = append(rows, browserRow{ID: p.ID, Href: "/admin/plans/detail?id=" + p.ID, Cells: []string{p.ID, p.SourceID, p.TargetID, schedule, planRunText(v, planRun(p, facts))}})
	}
	return rows
}

func browserScheduleDescriptions(policy string, schedules []state.Schedule) []string {
	var labels []string
	for _, s := range schedules {
		if s.PolicyID == policy {
			labels = append(labels, fmt.Sprintf("%02d:%02d · %s", s.Hour, s.Minute, s.Zone))
		}
	}
	return labels
}

// failureStageLabel and failureClassLabel translate the bounded failure
// cause of a job (#104). Unknown codes stay visible as they are.
func failureStageLabel(stage string) string {
	switch stage {
	case "execute":
		return "Ausführung"
	case "inspect":
		return "Abgleich"
	case "destination":
		return "Restoreziel prüfen"
	case "process":
		return "Restoreprozess"
	case "root-check":
		return "Zielwurzel prüfen"
	case "verification":
		return "Inhalt und Metadaten prüfen"
	case "evidence":
		return "Belege nach Abbruch prüfen"
	}
	return stage
}

func failureClassLabel(class string) string {
	switch class {
	case "uncertain":
		return "Zustand unklar, Abgleich nötig"
	case "unavailable":
		return "Vorübergehend nicht verfügbar"
	case "identity":
		return "Identität passt nicht"
	case "fenced":
		return "Gesperrt bis zum Neustart mit Abgleich"
	case "canceled":
		return "Abgebrochen oder Zeit überschritten"
	case "other":
		return "Sonstiger Fehler"
	case "quota":
		return "Speicherlimit erreicht"
	}
	return class
}
