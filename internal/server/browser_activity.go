package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/state"
	"ur-backupos/internal/sysupdate"
)

// The page "Vorgänge" gathers what is going on from where each kind of work
// already keeps its state. It stores nothing itself and shows nobody more than
// the page of that work does.

const (
	activityPath = "/admin/activity"
	// maxActivities bounds each of the three lists; the jobs page has the rest.
	maxActivities = 30
	// jobPace is how often the page asks while only jobs run: they report no
	// steps, so just their duration moves.
	jobPace = "10"
)

type browserActivity struct {
	Title, Object string // what it is, and on what
	Href          string
	State, Text   string // for the mark, and in words
	Step          string // what it is doing or waiting for
	Percent       string // empty: nobody knows how much is left
	Since, Lasted string
	at            time.Time
	job           bool
}

type browserActivities struct {
	Running, Waiting, Done []browserActivity
	Count                  int // what runs, also beyond the list
	More                   bool
	Pace                   string // seconds between two questions, empty for the usual
	Connect                bool
}

func (v browserView) activity(state, text string, a browserActivity, at, now time.Time) browserActivity {
	a.State, a.Text, a.at = state, v.Text(text), at
	if !at.IsZero() {
		a.Since = v.Date(at)
		if state == "running" {
			a.Lasted = shortDuration(max(0, now.Sub(at)))
		}
	}
	return a
}

// openActivities is what runs and what waits, as far as the viewer may open
// the pages behind it.
func (b *browserUI) openActivities(ctx context.Context, v browserView, now time.Time) (running, waiting []browserActivity, err error) {
	run := func(a browserActivity, at time.Time) {
		running = append(running, v.activity("running", "Läuft", a, at, now))
	}
	wait := func(a browserActivity, at time.Time) {
		waiting = append(waiting, v.activity("queued", "Wartend", a, at, now))
	}
	if v.CanStorage && b.poolSpool != nil {
		if st, ok := b.poolSpool.look(now); ok && st.State == "running" {
			p := poolRunView(v, st, now)
			a := browserActivity{Title: p.Title, Href: "/admin/storage/pool", Step: p.Now}
			at := st.Started
			if at.IsZero() {
				at = st.At
			}
			run(a, at)
		}
	}
	if v.CanManage && !b.recovery {
		b.systemActivities(v, now, run, wait)
	}
	if v.CanConnect && b.computers != nil {
		if s, ok := b.computers.running(); ok {
			run(browserActivity{Title: v.Text("Rechner anbinden"), Object: s.Setup.Name, Href: connectPath, Step: computerRow(v, s, planRunFacts{}).Text}, s.Began)
		}
		for name, step := range b.pairs.waiting() {
			wait(browserActivity{Title: v.Text("Rechner anbinden"), Object: name, Href: connectPath, Step: v.Text(step)}, time.Time{})
		}
	}
	jobs, err := b.store.OpenJobs(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, j := range jobs {
		targets := []string{j.TargetID}
		if j.ArchiveTargetID != "" {
			targets = append(targets, j.ArchiveTargetID)
		}
		if !v.Principal.Allows(access.ReadObject, access.Scope{SourceID: j.SourceID, RepositoryIDs: targets}) {
			continue
		}
		a := browserActivity{Title: v.Text(jobKindLabel(j.Kind)), Object: j.SourceID, Href: "/admin/jobs/detail?id=" + j.ID, job: true}
		switch j.State {
		case "running":
			run(a, j.Began)
		case "reconciling":
			waiting = append(waiting, v.activity("reconciling", "Abgleich erforderlich", a, time.Time{}, now))
		default:
			wait(a, time.Time{})
		}
	}
	return running, waiting, nil
}

// systemActivities is the work on the appliance itself.
func (b *browserUI) systemActivities(v browserView, now time.Time, run, wait func(browserActivity, time.Time)) {
	const updates = "/admin/system/updates"
	var updating bool
	if b.power != nil {
		b.power.mu.Lock()
		var pending powerRequest
		if b.power.pending != nil {
			pending = *b.power.pending
		}
		b.power.mu.Unlock()
		if pending.action != "" {
			a := browserActivity{Title: auditSubject(v, state.VaultEvent{Action: "system.requested", Subject: powerSubject(pending.action)}), Href: "/admin/system/power"}
			if updating = pending.action == powerUpdate; updating {
				a.Href = updates
			} else if strings.HasPrefix(powerSubject(pending.action), "service-") {
				a.Href = servicesPath
			}
			if pending.sent.IsZero() {
				a.Step = v.Text("Laufende Aufträge abwarten")
				wait(a, pending.since)
			} else {
				run(a, pending.sent)
			}
		}
	}
	if b.updates != nil {
		st := b.updates.look(now)
		for _, s := range updateSteps(st, &browserPowerView{}) {
			if s.State == "now" && !updating {
				run(browserActivity{Title: v.Text("Update"), Href: updates, Step: v.Text(s.Text)}, st.At)
			}
		}
		if s := b.searchView(v, st); s != nil && s.Running == "search" {
			run(browserActivity{Title: v.Text("Nach Updates suchen"), Href: updates}, time.Time{})
		} else if s != nil && s.Running == "download" {
			run(browserActivity{Title: v.Text("Update herunterladen"), Object: s.Found, Href: updates, Step: s.Done + " " + v.Text("von") + " " + s.Size, Percent: v.Number(s.Percent)}, time.Time{})
		} else if next := b.updates.next(st); next == sysupdate.ActionStart && st.State == sysupdate.Prepared && !updating {
			wait(browserActivity{Title: v.Text("Neue Version starten"), Object: st.Release.Name, Href: updates, Step: v.Text("Wartet auf Bestätigung")}, st.At)
		}
	}
	if b.config != nil {
		if st := b.config.look(now); st.State == configbackup.Working {
			run(browserActivity{Title: v.Text("Konfiguration sichern"), Href: configPath}, st.At)
		}
		if st := b.config.restoreLook(now); st.State == configbackup.Working {
			run(browserActivity{Title: v.Text("Konfiguration zurückspielen"), Href: configPath}, st.At)
		}
		if st, ok := b.config.copies(); ok && st.State == configbackup.Working && now.Sub(st.At) < configWork {
			run(browserActivity{Title: v.Text("Kopie der Konfiguration"), Href: configPath}, st.At)
		}
	}
	for _, setup := range []struct {
		title, href, dir string
		wait             time.Duration
	}{
		{"Zugang ändern", "/admin/setup/firewall", b.firewall.spool(), handoffWait},
		{"Name und Zeit ändern", "/admin/system/host", b.hostSetup.spool(), handoffWait},
		{"Netzwerk ändern", "/admin/system/network", b.network.spool(), networkWait},
	} {
		if setup.dir != "" && handoffStage(setup.dir, setup.wait, now) == handoffWorking {
			run(browserActivity{Title: v.Text(setup.title), Href: setup.href}, time.Time{})
		}
	}
	if b.network != nil && handoffStage(b.network.dir, networkWait, now) == "" {
		if st, ok := b.network.readStatus(); ok && st.State == "trial" && st.ExpiresAt != nil && now.Before(*st.ExpiresAt) {
			wait(browserActivity{Title: v.Text("Netzwerk ändern"), Href: "/admin/system/network", Step: v.Text("Wartet auf Bestätigung")}, st.At)
		}
	}
	if b.certificates != nil && b.certificates.staged(NextIssuer) {
		wait(browserActivity{Title: v.Text("Ausstellung für Rechner erneuern"), Href: certificatesPath, Step: v.Text("Wartet auf den Neustart des Dienstes")}, time.Time{})
	}
}

// systemPages are the changes of the appliance that belong to the page, by the
// start of their name in the ledger, and where they are made.
var systemPages = map[string]string{
	"update-": "/admin/system/updates", "config-": configPath, "network-": "/admin/system/network", "firewall-": "/admin/setup/firewall",
	"host-": "/admin/system/host", "power-": "/admin/system/power", "service-": servicesPath, "certificate-": certificatesPath, "session-": "/admin/users",
}

func systemPage(subject string) string {
	for start, page := range systemPages {
		if strings.HasPrefix(subject, start) {
			return page
		}
	}
	return ""
}

// endedActivities is what ended last, newest first.
func (b *browserUI) endedActivities(ctx context.Context, v browserView, now time.Time) ([]browserActivity, error) {
	snapshot, err := b.store.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	var out []browserActivity
	end := func(ok bool, a browserActivity, at time.Time) {
		if ok {
			a = v.activity("succeeded", "Abgeschlossen", a, at, now)
		} else {
			a = v.activity("failed", "Fehlgeschlagen", a, at, now)
		}
		out = append(out, a)
	}
	for _, j := range visibleJobs(snapshot, v.Principal) {
		if (j.State == "succeeded" || j.State == "failed") && j.FinishedAt > 0 {
			a := browserActivity{Title: v.Text(jobKindLabel(j.Kind)), Object: j.SourceID, Href: "/admin/jobs/detail?id=" + j.ID, job: true}
			if j.Stats.StartedAt > 0 {
				a.Lasted = shortDuration(time.Duration(j.Stats.EndedAt-j.Stats.StartedAt) * time.Second)
			}
			end(j.State == "succeeded", a, time.Unix(j.FinishedAt, 0))
		}
	}
	if v.CanStorage && b.poolSpool != nil {
		if st, ok := b.poolSpool.look(now); ok && (st.State == "done" || st.State == "failed") {
			a := browserActivity{Title: v.Text("Pool anlegen"), Href: "/admin/storage/pool"}
			if st.Action == "reset" {
				a.Title = v.Text("Pool neu aufsetzen")
			}
			if !st.Started.IsZero() {
				a.Lasted = shortDuration(max(0, st.At.Sub(st.Started)))
			}
			end(st.State == "done", a, st.At)
		}
	}
	if v.CanManage {
		prefixes := []string{}
		for start := range systemPages {
			prefixes = append(prefixes, start)
		}
		events, err := b.store.SystemEvents(ctx, prefixes, maxActivities)
		if err != nil {
			return nil, err
		}
		for _, e := range events {
			end(e.OK, browserActivity{Title: auditSubject(v, state.VaultEvent{Action: "system.completed", Subject: e.Subject}), Href: systemPage(e.Subject)}, e.At)
		}
	}
	slices.SortStableFunc(out, func(a, b browserActivity) int { return b.at.Compare(a.at) })
	return out[:min(len(out), maxActivities)], nil
}

func (b *browserUI) activityPage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	if r.Method != http.MethodGet || r.URL.RawQuery != "" {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	v.Title = "Vorgänge"
	v.Section = "activity"
	now := time.Now().UTC()
	view := &browserActivities{Connect: v.CanConnect}
	v.Activities = view
	var err error
	if view.Running, view.Waiting, err = b.openActivities(r.Context(), v, now); err == nil {
		view.Done, err = b.endedActivities(r.Context(), v, now)
	}
	if err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	view.Count = len(view.Running)
	if !slices.ContainsFunc(view.Running, func(a browserActivity) bool { return !a.job }) {
		view.Pace = jobPace
	}
	slices.SortStableFunc(view.Running, func(a, b browserActivity) int { return cmp.Compare(b.at.Unix(), a.at.Unix()) })
	if len(view.Running) > maxActivities || len(view.Waiting) > maxActivities {
		view.More = true
		view.Running, view.Waiting = view.Running[:min(len(view.Running), maxActivities)], view.Waiting[:min(len(view.Waiting), maxActivities)]
	}
	b.render(w, http.StatusOK, v)
}

// countActivities is the number in the head of every page. It is left out if
// the state cannot be read: the page itself says so.
func (b *browserUI) countActivities(ctx context.Context, v *browserView) {
	running, _, err := b.openActivities(ctx, *v, time.Now().UTC())
	v.ActivityKnown, v.Activity = err == nil, len(running)
}
