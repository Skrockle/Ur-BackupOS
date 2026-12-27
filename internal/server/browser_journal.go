package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"time"

	"ur-backupos/internal/journalview"
)

// journalReader is the way to the journal: one question over the socket of
// urbackupos-journal. The server itself has no right to read the journal.
type journalReader func(context.Context, journalview.Request) (journalview.Page, error)

func newJournalReader(socket string) (journalReader, error) {
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return nil, errors.New("invalid journal socket")
	}
	return func(ctx context.Context, r journalview.Request) (journalview.Page, error) {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return journalview.Ask(ctx, socket, r)
	}, nil
}

type browserJournalView struct {
	Services, Levels, Ranges []browserOption
	Service, Level, Range    string
	Rows                     []browserJournalRow
	Older, Newest            string // links to the next and the first page
	Paged                    bool
}

type browserJournalRow struct {
	At, Source, Level, State, Message string
}

// journalQuery reads the filter from the address of the page. Every value is
// one of a fixed list, except the position, which the journal reader checks.
func journalQuery(raw string) (journalview.Request, bool) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return journalview.Request{}, false
	}
	for name, values := range q {
		if len(values) != 1 || (name != "service" && name != "level" && name != "hours" && name != "before") {
			return journalview.Request{}, false
		}
	}
	number := func(name string, fallback int) int {
		if !q.Has(name) {
			return fallback
		}
		n, err := strconv.Atoi(q.Get(name))
		if err != nil {
			return -1
		}
		return n
	}
	r := journalview.Request{Service: q.Get("service"), Level: number("level", 4), Hours: number("hours", 24), Before: q.Get("before")}
	if r.Service == "" {
		r.Service = journalview.All
	}
	_, err = r.Args(time.Now())
	return r, err == nil
}

func (b *browserUI) journalPage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Das Systemprotokoll benötigt Administratorrechte.")
		return
	}
	if r.Method != http.MethodGet {
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	request, ok := journalQuery(r.URL.RawQuery)
	if !ok {
		fail(http.StatusBadRequest, "Ungültiger Filter für das Systemprotokoll.")
		return
	}
	v.Title = "Systemprotokoll"
	v.Section = "journal"
	if b.journal == nil {
		v.Journal = &browserJournalView{}
		v.Notice = "Das Systemprotokoll ist auf diesem System nicht eingerichtet."
		b.render(w, http.StatusOK, v)
		return
	}
	view := &browserJournalView{
		Services: []browserOption{{Value: journalview.All, Label: v.Text("Alle Dienste")}, {Value: "server", Label: v.Text("Server")}, {Value: "storage", Label: v.Text("Speicher")}, {Value: "system", Label: v.Text("Systemdienste")}, {Value: "network", Label: v.Text("Netzwerk")}, {Value: "kernel", Label: v.Text("Kernel")}},
		Levels:   []browserOption{{Value: "3", Label: v.Text("Nur Fehler")}, {Value: "4", Label: v.Text("Warnungen und Fehler")}, {Value: "6", Label: v.Text("Alle Meldungen")}},
		Ranges:   []browserOption{{Value: "1", Label: v.Text("Letzte Stunde")}, {Value: "24", Label: v.Text("Letzte 24 Stunden")}, {Value: "168", Label: v.Text("Letzte 7 Tage")}, {Value: "0", Label: v.Text("Gesamter Zeitraum")}},
		Service:  request.Service, Level: strconv.Itoa(request.Level), Range: strconv.Itoa(request.Hours), Paged: request.Before != "",
	}
	v.Journal = view
	page, err := b.journal(r.Context(), request)
	if err != nil {
		v.Error = "Das Systemprotokoll ist gerade nicht lesbar. Seite erneut öffnen."
		b.render(w, http.StatusServiceUnavailable, v)
		return
	}
	for _, e := range page.Entries {
		row := browserJournalRow{At: v.Date(e.At), Source: e.Source, Level: v.Text("Hinweis"), Message: e.Message}
		switch {
		case e.Level <= 3:
			row.Level, row.State = v.Text("Fehler"), "failed"
		case e.Level == 4:
			row.Level, row.State = v.Text("Warnung"), "attention"
		}
		view.Rows = append(view.Rows, row)
	}
	filter := url.Values{"service": {view.Service}, "level": {view.Level}, "hours": {view.Range}}
	view.Newest = "/admin/system/journal?" + filter.Encode()
	if page.Next != "" {
		filter.Set("before", page.Next)
		view.Older = "/admin/system/journal?" + filter.Encode()
	}
	b.render(w, http.StatusOK, v)
}
