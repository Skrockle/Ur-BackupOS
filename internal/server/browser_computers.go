package server

import (
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentsetup"
	"ur-backupos/internal/state"
)

// browserComputersView is the one page that connects a computer: those on the
// way with their next step, the connected ones, and one form for the next.
type browserComputersView struct {
	Free     float64 // of the pool; 0 is unknown
	Over     string  // a limit above it, sent once and not yet confirmed
	Commands []browserCommand
	Pairs    []browserPairing
	Rows     []browserComputerRow
	Fields   []browserField
	Known    []string // registered computers without an agent
	NoPool   bool
	// CanPair is false without an own web listener or without the programs.
	CanPair, Import bool
	RequestError    string
	// The package with the programs for a computer, empty without one.
	Package, PackageSum, PackageSize string
	Outdated                         bool // a computer has an older agent
}

// Pace is the live refresh in seconds: short while something happens here.
func (v browserComputersView) Pace() string {
	for _, p := range v.Pairs {
		if p.Busy {
			return "3"
		}
	}
	if len(v.Rows) > 0 {
		return "10"
	}
	return ""
}

// Said is what a screen reader hears when it changes.
func (v browserComputersView) Said() string {
	var out []string
	for _, p := range v.Pairs {
		out = append(out, p.Name+": "+p.Text)
	}
	return strings.Join(out, ", ")
}

type browserCommand struct{ Name, Until, Text string }

// browserPairing is a computer that is not connected yet, or just now.
type browserPairing struct {
	Name, Path, State, Text, Reason, Fingerprint, Address string
	Steps                                                 []browserPairStep
	Again, Resume, Rescue, File, Done                     bool // the one next button
	Used, Busy                                            bool
}

// suggestQuota offers half of what is free, down to one leading digit: the
// pool then keeps room for other computers. Below 2 GB there is no offer.
func suggestQuota(free float64) (amount, unit string) {
	half := free / 2
	if half < minQuotaBytes {
		return "", "GB"
	}
	step := math.Pow(10, math.Floor(math.Log10(half)))
	bytes := math.Floor(half/step) * step
	if bytes >= 1e12 {
		return strconv.FormatFloat(math.Round(bytes/1e12), 'f', -1, 64), "TB"
	}
	return strconv.FormatFloat(math.Round(bytes/1e9), 'f', -1, 64), "GB"
}

// offerQuota fills in the suggestion and shows the free space next to it.
func (view *browserComputersView) offerQuota(v browserView, free float64) {
	view.Free = free
	amount, unit := suggestQuota(free)
	for i := range view.Fields {
		switch f := &view.Fields[i]; f.Name {
		case "quota":
			f.Value, f.Hint = amount, v.Text("Frei im Speicherpool")+": "+v.size(free)
		case "unit":
			f.Value = unit
		}
	}
}

type browserPairStep struct{ State, Text string }

const (
	connectPath      = "/admin/agents/setup"
	invitePath       = "/admin/agents/connect"
	agentPackagePath = connectPath + "/program"
)

// The commands name the files of the package; they are run by the user who
// owns the files to back up.
const (
	agentUnpack  = "sudo tar -xf " + agentPackageName + " -C /usr/libexec/urbackupos --strip-components=1\n"
	agentPrepare = "sudo mkdir -p /usr/libexec/urbackupos\n" + agentUnpack + "sudo install -d -m 0700 -o \"$USER\" /var/lib/urbackupos-agent\n/usr/libexec/urbackupos/urbackupos-agent prepare > \"$HOSTNAME-anfrage.txt\""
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

func computerFields(zone string) []browserField {
	return []browserField{
		{Name: "name", Label: "Name des Rechners", Hint: "Kleinbuchstaben, Ziffern und Bindestrich, zum Beispiel buero-pc."},
		{Name: "path", Label: "Zu sicherndes Verzeichnis", Value: "/home"},
		{Name: "time", Label: "Uhrzeit", Value: "02:00", Hint: "24-Stunden-Format HH:MM."},
		{Name: "zone", Label: "Zeitzone", Value: zone},
		{Name: "retention", Label: "Löschschutz in Tagen", Value: "14"},
		{Name: "quota", Label: "Speicherlimit"},
		{Name: "unit", Label: "Einheit", Value: "GB", Options: []browserOption{{"GB", "GB"}, {"TB", "TB"}}},
	}
}

var computerFieldErrors = map[string]string{
	"name":      "Kleinbuchstaben, Ziffern und Bindestrich verwenden.",
	"request":   "Das ist keine vollständige Anfragedatei.",
	"path":      "Einen vollständigen Pfad unterhalb von / eingeben.",
	"retention": "Eine Zahl von 1 bis 365 eingeben.",
	"quota":     "Ein Limit zwischen 1 GB und 1 PB eingeben.",
	"time":      "Eine gültige Uhrzeit im Format HH:MM eingeben.",
	"zone":      "Eine gültige IANA-Zeitzone eingeben.",
}

// connectPage is the only way to connect a computer. The invitation for a
// foreign certificate is the collapsed part for experts on the same page.
func (b *browserUI) connectPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !b.agentConnectable(v) {
		fail(http.StatusForbidden, "Rechner anbinden benötigt Administratorrechte im Normalbetrieb.")
		return
	}
	action, setup := strings.CutPrefix(r.URL.Path, connectPath)
	if r.URL.Path == agentPackagePath {
		if r.Method != http.MethodGet || r.URL.RawQuery != "" {
			w.Header().Set("Allow", "GET")
			fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
			return
		}
		if b.agentPackage == nil {
			fail(http.StatusNotFound, "Diese Appliance enthält das Programm für Rechner nicht.")
			return
		}
		b.agentPackageDownload(w, fail)
		return
	}
	if setup && !contains([]string{"", "/again", "/resume", "/rescue", "/file"}, action) {
		fail(http.StatusNotFound, "Objekt nicht gefunden oder nicht für Ihren Bereich freigegeben.")
		return
	}
	if action != "" && setup && r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	if !setup && r.Method == http.MethodGet {
		http.Redirect(w, r, connectPath, http.StatusSeeOther)
		return
	}
	if setup && r.Method == http.MethodPost && b.computers == nil {
		fail(http.StatusForbidden, "Rechner anbinden benötigt einen Speicherpool dieser Appliance.")
		return
	}
	v.Title = "Rechner anbinden"
	v.Section = "agents"
	v.Agents = &browserAgentsView{}
	status := http.StatusOK
	var view *browserComputersView
	if b.computers != nil {
		view = &browserComputersView{Fields: computerFields(b.zone().String()), NoPool: b.noPool()}
		if sum, size, err := b.agentPackage.facts(); err == nil {
			view.Package, view.PackageSum, view.PackageSize = agentPackagePath, sum, v.FileSize(uint64(size))
		}
		view.CanPair = b.pairs != nil && view.Package != ""
		view.Import = !view.CanPair
		if free, ok := b.freeSpace(r.Context(), time.Now()); ok && !view.NoPool {
			view.offerQuota(v, free)
		}
		v.Agents.Computers = view
	}
	if setup && r.Method == http.MethodPost {
		var data []byte
		var err error
		id := r.PostForm.Get("id")
		switch action {
		case "":
			status, v.Error = b.beginComputer(r, c, view)
		case "/again":
			if b.pairs == nil {
				err = errComputerUnknown
			} else {
				err = b.pairs.again(r.Context(), c, id)
			}
		case "/resume":
			if err = b.computers.resume(c, id); err == nil && b.pairs != nil {
				b.pairs.renew(c, id)
			}
		case "/rescue":
			if data, err = b.computers.rescue(r.Context(), c, id); err == nil && b.pairs != nil {
				b.pairs.renew(c, id)
			}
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
			http.Redirect(w, r, connectPath, http.StatusSeeOther)
			return
		}
	}
	snapshot, err := b.store.Snapshot(r.Context())
	if err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	if !setup {
		status, v.Error = b.expertInvite(r, v, snapshot)
	}
	if err = errors.Join(b.expertAgents(r, c, v, snapshot), b.fillComputers(r, c, v, snapshot)); err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	b.render(w, status, v)
}

// fillComputers lists the computers: on the way above, connected below.
func (b *browserUI) fillComputers(r *http.Request, c state.VaultCaller, v browserView, snapshot state.Snapshot) error {
	view := v.Agents.Computers
	if view == nil {
		return nil
	}
	all, err := b.computers.status()
	schedules, scheduleErr := b.store.Schedules(r.Context())
	identities, identityErr := b.store.ListIdentities(r.Context(), c)
	pools, poolErr := b.store.JobPools(r.Context())
	if err = errors.Join(err, scheduleErr, identityErr, poolErr); err != nil {
		return err
	}
	facts := b.planRunFacts(r.Context(), c, snapshot.Jobs, schedules, pools)
	planned := map[string]pairing{}
	if b.pairs != nil {
		records, commands := b.pairs.list(c.Fingerprint)
		for _, p := range records {
			planned[p.Setup.Name] = p
			if !slices.ContainsFunc(all, func(s ComputerStatus) bool { return s.Setup.Name == p.Setup.Name }) {
				view.Pairs = append(view.Pairs, plannedPairing(v, p, commands[p.Setup.Name] != "", time.Now()))
				if text := commands[p.Setup.Name]; text != "" {
					view.Commands = append(view.Commands, browserCommand{p.Setup.Name, v.Date(p.until()), text})
				}
			}
		}
	}
	for _, s := range all {
		row := computerRow(v, s, facts)
		p, paired := planned[s.Setup.Name]
		connected := facts.Agents[s.Setup.source()]
		if !connected || paired {
			view.Pairs = append(view.Pairs, startedPairing(v, s, row, p, paired, connected))
		}
		if connected {
			view.Rows = append(view.Rows, row)
			view.Outdated = view.Outdated || row.Outdated
		}
	}
	slices.SortFunc(view.Pairs, func(a, b browserPairing) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(view.Commands, func(a, b browserCommand) int { return strings.Compare(a.Name, b.Name) })
	for _, s := range snapshot.Sources {
		taken := s.Kind != "linux" || slices.ContainsFunc(all, func(c ComputerStatus) bool { return c.Setup.Name == s.ID })
		for _, m := range identities {
			taken = taken || (m.Role == access.Agent && m.State != "revoked" && contains(m.SourceIDs, s.ID))
		}
		if !taken {
			view.Known = append(view.Known, s.ID)
		}
	}
	return nil
}

func pairSteps(first string, now int, state string) []browserPairStep {
	steps := []browserPairStep{{Text: first}, {Text: "Speicher anlegen"}, {Text: "Rettungsbündel herunterladen"}, {Text: "Verbinden"}}
	for i := range steps {
		if i < now {
			steps[i].State = "done"
		} else if i == now {
			steps[i].State = state
		}
	}
	return steps
}

const pairCommandStep = "Befehl auf dem Rechner ausführen"

// plannedPairing waits for its computer; nothing was created for it yet.
func plannedPairing(v browserView, p pairing, visible bool, now time.Time) browserPairing {
	out := browserPairing{Name: p.Setup.Name, Path: p.Setup.SourcePath, State: "queued", Text: v.Text("Wartet auf den Rechner"), Steps: pairSteps(pairCommandStep, 0, "now"), Again: !visible, Busy: true}
	if !now.Before(p.until()) {
		out.State, out.Text, out.Steps, out.Again, out.Busy = "failed", v.Text("Befehl abgelaufen"), pairSteps(pairCommandStep, 0, "failed"), true, false
	}
	return out
}

func startedPairing(v browserView, s ComputerStatus, row browserComputerRow, p pairing, paired, connected bool) browserPairing {
	first := "Anfrage übernehmen"
	if paired {
		first = pairCommandStep
	}
	out := browserPairing{Name: row.Name, Path: row.Path, State: row.State, Text: row.Text, Reason: row.Reason, Fingerprint: row.Fingerprint, Address: p.Address, Used: p.Refused, Resume: row.Resume, Busy: true}
	switch {
	case connected:
		out.State, out.Text, out.Done, out.Busy = "succeeded", v.Text("Verbunden"), true, false
		out.Steps = pairSteps(first, 4, "")
	case row.Resume || s.Failed:
		out.Steps, out.Busy = pairSteps(first, 1, "failed"), false
	case s.Running:
		out.Steps = pairSteps(first, 1, "now")
	case !s.Rescued:
		out.Steps, out.Rescue = pairSteps(first, 2, "now"), true
	default:
		out.State, out.Text = "running", v.Text("Rechner verbindet sich")
		out.Steps, out.File = pairSteps(first, 3, "now"), !paired
		if out.File {
			out.State, out.Text = "queued", v.Text("Einrichtungsdatei auf den Rechner kopieren")
		}
	}
	return out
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
	setup := ComputerSetup{Format: 1, Name: values["name"], Platform: "linux", Request: strings.TrimSpace(r.PostForm.Get("request")), SourcePath: values["path"], Zone: values["zone"], Hour: -1}
	setup.RetentionDays, _ = strconv.Atoi(values["retention"])
	setup.QuotaBytes, _ = parseQuota(values["quota"], values["unit"])
	if h, m, ok := strings.Cut(values["time"], ":"); ok && len(h) == 2 && len(m) == 2 {
		hour, hourErr := strconv.ParseUint(h, 10, 8)
		minute, minuteErr := strconv.ParseUint(m, 10, 8)
		if hourErr == nil && minuteErr == nil {
			setup.Hour, setup.Minute = int(hour), int(minute)
		}
	}
	view.Import = view.Import || setup.Request != "" || r.PostForm.Get("way") == "file"
	mark := func(name, message string) {
		if name == "request" {
			view.RequestError = message
		}
		for i := range view.Fields {
			if view.Fields[i].Name == name {
				view.Fields[i].Error = message
			}
		}
	}
	field := setup.invalidChoice()
	if view.Import {
		field = setup.invalidField()
	}
	if field != "" {
		mark(field, computerFieldErrors[field])
		return http.StatusUnprocessableEntity, "Eingaben prüfen. Die Konfiguration wurde nicht gespeichert."
	}
	// More than is free is possible, but only on purpose: the same amount again.
	if amount := strconv.FormatUint(setup.QuotaBytes, 10); view.Free > 0 && float64(setup.QuotaBytes) > view.Free && r.PostForm.Get("over") != amount {
		view.Over = amount
		mark("quota", "Das Limit liegt über dem freien Platz. Zum Bestätigen erneut absenden.")
		return http.StatusUnprocessableEntity, "Eingaben prüfen. Die Konfiguration wurde nicht gespeichert."
	}
	var err error
	if view.Import {
		err = b.computers.begin(r.Context(), c, setup)
	} else {
		err = b.pairs.create(r.Context(), c, setup)
	}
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
	case errors.Is(err, errPairPackage):
		return http.StatusNotFound, "Diese Appliance enthält das Programm für Rechner nicht."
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
