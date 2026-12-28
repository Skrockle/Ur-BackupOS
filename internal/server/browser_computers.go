package server

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/state"
)

// browserComputersView is the page that sets up a computer: the computers
// known so far and one form for the next.
type browserComputersView struct {
	Rows   []browserComputerRow
	Fields []browserField
	Known  []string // registered computers without an agent
	NoPool bool
	// The package with the programs for a computer, empty without one.
	Package, PackageSum, PackageSize string
	Connect, Outdated                bool // a computer waits for its setup file or has an older agent
}

const agentPackagePath = "/admin/agents/setup/program"

// The commands name the files of the package; they are run by the user who
// owns the files to back up.
const (
	agentUnpack  = "sudo tar -xf " + agentPackageName + " -C /usr/libexec/urbackupos --strip-components=1\n"
	agentPrepare = "sudo mkdir -p /usr/libexec/urbackupos\n" + agentUnpack + "sudo install -d -m 0700 -o \"$USER\" /var/lib/urbackupos-agent\n/usr/libexec/urbackupos/urbackupos-agent prepare"
	agentConnect = "/usr/libexec/urbackupos/urbackupos-agent install *-setup.json\nsudo cp /usr/libexec/urbackupos/urbackupos-agent@.service /etc/systemd/system/\nsudo systemctl enable --now \"urbackupos-agent@$USER\""
	agentUpdate  = agentUnpack + "sudo systemctl restart \"urbackupos-agent@$USER\""
)

func (browserComputersView) Prepare() string { return agentPrepare }
func (browserComputersView) Install() string { return agentConnect }
func (browserComputersView) Update() string  { return agentUpdate }

type browserComputerRow struct {
	Name, Path, State, Text, Reason, Fingerprint string
	Resume, Rescue, Setup, Outdated              bool
	Limit                                        string // target whose reached limit can be raised
}

func computerFields() []browserField {
	return []browserField{
		{Name: "name", Label: "Name des Rechners", Hint: "Kleinbuchstaben, Ziffern und Bindestrich, zum Beispiel buero-pc."},
		{Name: "request", Label: "Anfrage des Rechners", Multiline: true, Hint: "Ausgabe von „urbackupos-agent prepare“ auf dem Rechner."},
		{Name: "path", Label: "Zu sicherndes Verzeichnis", Value: "/home"},
		{Name: "time", Label: "Uhrzeit", Value: "02:00", Hint: "24-Stunden-Format HH:MM."},
		{Name: "zone", Label: "Zeitzone", Value: "Europe/Berlin"},
		{Name: "retention", Label: "Löschschutz in Tagen", Value: "14"},
		{Name: "quota", Label: "Speicherlimit"},
		{Name: "unit", Label: "Einheit", Value: "GB", Options: []browserOption{{"GB", "GB"}, {"TB", "TB"}}},
	}
}

var computerFieldErrors = map[string]string{
	"name":      "Kleinbuchstaben, Ziffern und Bindestrich verwenden.",
	"request":   "Die Anfrage ist unvollständig oder beschädigt. Den ganzen Block einfügen.",
	"path":      "Einen vollständigen Pfad unterhalb von / eingeben.",
	"retention": "Eine Zahl von 1 bis 365 eingeben.",
	"quota":     "Ein Limit zwischen 1 GB und 1 PB eingeben.",
	"time":      "Eine gültige Uhrzeit im Format HH:MM eingeben.",
	"zone":      "Eine gültige IANA-Zeitzone eingeben.",
}

func (b *browserUI) computerPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !b.agentConnectable(v) || b.computers == nil {
		fail(http.StatusForbidden, "Rechner einrichten benötigt Administratorrechte und einen Speicherpool dieser Appliance.")
		return
	}
	if r.URL.Path == agentPackagePath {
		if r.Method != http.MethodGet || r.URL.RawQuery != "" {
			w.Header().Set("Allow", "GET")
			fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
			return
		}
		b.agentPackageDownload(w, fail)
		return
	}
	action := strings.TrimPrefix(r.URL.Path, "/admin/agents/setup")
	if action != "" && r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	view := &browserComputersView{Fields: computerFields(), NoPool: b.noPool()}
	v.Title = "Rechner einrichten"
	v.Section = "agents"
	v.Agents = &browserAgentsView{Computers: view}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		var data []byte
		var err error
		id := r.PostForm.Get("id")
		switch action {
		case "":
			status, v.Error = b.beginComputer(r, c, view)
		case "/resume":
			err = b.computers.resume(c, id)
		case "/rescue":
			data, err = b.computers.rescue(r.Context(), c, id)
			id += "-rescue.age"
		case "/file":
			data, err = b.computers.setupFile(r.Context(), c, id, time.Now())
			id += "-setup.json"
		}
		if err != nil {
			status, v.Error = computerError(err)
		}
		if data != nil && err == nil {
			// The identifier was checked with its saved setup.
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="`+id+`"`)
			_, _ = w.Write(data)
			return
		}
		if v.Error == "" {
			http.Redirect(w, r, "/admin/agents/setup", http.StatusSeeOther)
			return
		}
	}
	all, err := b.computers.status()
	snapshot, snapshotErr := b.store.Snapshot(r.Context())
	schedules, scheduleErr := b.store.Schedules(r.Context())
	identities, identityErr := b.store.ListIdentities(r.Context(), c)
	pools, poolErr := b.store.JobPools(r.Context())
	if errors.Join(err, snapshotErr, scheduleErr, identityErr, poolErr) != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	facts := b.planRunFacts(r.Context(), c, snapshot.Jobs, schedules, pools)
	for _, s := range all {
		row := computerRow(v, s, facts)
		view.Rows = append(view.Rows, row)
		view.Connect, view.Outdated = view.Connect || row.Setup, view.Outdated || row.Outdated
	}
	for _, s := range snapshot.Sources {
		taken := s.Kind != "linux" || slices.ContainsFunc(all, func(c ComputerStatus) bool { return c.Setup.Name == s.ID })
		for _, m := range identities {
			taken = taken || (m.Role == access.Agent && m.State != "revoked" && contains(m.SourceIDs, s.ID))
		}
		if !taken {
			view.Known = append(view.Known, s.ID)
		}
	}
	if sum, size, err := b.agentPackage.facts(); err == nil {
		view.Package, view.PackageSum, view.PackageSize = agentPackagePath, sum, v.FileSize(uint64(size))
	}
	b.render(w, status, v)
}

func (b *browserUI) beginComputer(r *http.Request, c state.VaultCaller, view *browserComputersView) (int, string) {
	values := map[string]string{}
	for i := range view.Fields {
		f := &view.Fields[i]
		f.Value = strings.TrimSpace(r.PostForm.Get(f.Name))
		values[f.Name] = f.Value
	}
	if view.NoPool {
		return http.StatusConflict, "Zuerst einen Speicherpool anlegen."
	}
	setup := ComputerSetup{Format: 1, Name: values["name"], Platform: "linux", Request: values["request"], SourcePath: values["path"], Zone: values["zone"], Hour: -1}
	setup.RetentionDays, _ = strconv.Atoi(values["retention"])
	setup.QuotaBytes, _ = parseQuota(values["quota"], values["unit"])
	if h, m, ok := strings.Cut(values["time"], ":"); ok && len(h) == 2 && len(m) == 2 {
		hour, hourErr := strconv.ParseUint(h, 10, 8)
		minute, minuteErr := strconv.ParseUint(m, 10, 8)
		if hourErr == nil && minuteErr == nil {
			setup.Hour, setup.Minute = int(hour), int(minute)
		}
	}
	mark := func(name, message string) {
		for i := range view.Fields {
			if view.Fields[i].Name == name {
				view.Fields[i].Error = message
			}
		}
	}
	if field := setup.invalidField(); field != "" {
		mark(field, computerFieldErrors[field])
		return http.StatusUnprocessableEntity, "Eingaben prüfen. Die Konfiguration wurde nicht gespeichert."
	}
	err := b.computers.begin(r.Context(), c, setup)
	if errors.Is(err, errComputerExists) {
		mark("name", "Dieser Name ist schon vergeben.")
	}
	return computerError(err)
}

func computerError(err error) (int, string) {
	switch {
	case err == nil:
		return http.StatusOK, ""
	case errors.Is(err, errComputerBusy):
		return http.StatusConflict, "Es wird gerade ein anderer Rechner eingerichtet."
	case errors.Is(err, errComputerExists):
		return http.StatusConflict, "Eingaben prüfen. Die Konfiguration wurde nicht gespeichert."
	case errors.Is(err, errComputerLimit):
		return http.StatusConflict, "Mehr als acht Rechner sind nicht möglich."
	case errors.Is(err, errRescueMissing):
		return http.StatusConflict, "Zuerst das Rettungsbündel herunterladen."
	case errors.Is(err, errInvitationOpen):
		return http.StatusConflict, "Die letzte Einrichtungsdatei gilt noch. Nach zehn Minuten eine neue herunterladen."
	case errors.Is(err, errComputerConnected):
		return http.StatusConflict, "Dieser Rechner ist bereits angebunden."
	case errors.Is(err, errAgentEndpoint):
		return http.StatusServiceUnavailable, "Rechner würden das Zertifikat dieses Servers ablehnen. Zuerst Adresse und Zertifikat der Appliance prüfen."
	case errors.Is(err, errComputerUnknown):
		return http.StatusNotFound, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben."
	}
	return http.StatusServiceUnavailable, "Vorgang fehlgeschlagen. Seite erneut öffnen."
}

// limitReached reports whether the backup of a plan that ended last failed
// because the storage limit of the computer is reached.
func limitReached(all []state.Job, policy string) bool {
	var last state.Job
	for _, j := range all {
		if j.PolicyID == policy && j.Kind == "backup" && j.FinishedAt > last.FinishedAt {
			last = j
		}
	}
	return last.State == "failed" && last.FailureClass == "quota"
}

func computerRow(v browserView, s ComputerStatus, facts planRunFacts) browserComputerRow {
	row := browserComputerRow{Name: s.Setup.Name, Path: s.Setup.SourcePath, State: "running", Reason: s.Reason}
	if request, err := agentsetup.DecodeRequest(s.Setup.Request); err == nil {
		row.Fingerprint = request.Fingerprint()
	}
	switch s.Step {
	case ComputerRegister:
		row.Text = v.Text("Plan wird angelegt")
	case ComputerStorage:
		row.Text = v.Text("Speicher wird angelegt")
	case ComputerRepository, ComputerPlan:
		row.Text = v.Text("Repository wird angelegt")
	case ComputerPrepared:
		run := planRun(state.Policy{ID: s.Setup.policy(), SourceID: s.Setup.source(), TargetID: s.Setup.repository()}, facts)
		row.Text, row.State = planRunText(v, run), "queued"
		row.Outdated = facts.Outdated[s.Setup.policy()]
		row.Rescue, row.Setup = true, s.Rescued && facts.Known && !facts.Agents[s.Setup.source()]
		if !s.Rescued {
			row.Text = v.Text("Rettungsbündel fehlt")
			return row
		}
		if run.State != PlanMissing {
			row.State = "succeeded"
		}
		if run.State != PlanRuns && limitReached(facts.Jobs, s.Setup.policy()) {
			row.State, row.Text, row.Limit = "failed", v.Text("Speicherlimit erreicht"), s.Setup.repository()
		}
		return row
	}
	if s.Failed {
		row.State, row.Text = "failed", v.Text("Einrichtung unterbrochen")
		row.Resume = s.Setup.Format != 0
		if !row.Resume {
			row.Text = v.Text("Plandaten beschädigt")
		}
	}
	return row
}
