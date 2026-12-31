package server

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/state"
)

// browserUsersView is the page "Benutzer": the list, one account, the form for
// a new one, a one-time password, or the change of the own password.
type browserUsersView struct {
	List              bool
	Rows              []browserUserRow
	New, Own          bool
	User              *browserUserRow
	ID, Role          string
	Sources, Targets  []browserUserScope
	Password, ForUser string
	Mail              *browserOwnMailView
	Session           *browserSessionView
}

type browserUserRow struct {
	ID, Role, Sources, Targets, State, Locked string
	Factor, Disabled, Self                    bool
}

type browserUserScope struct {
	ID      string
	Checked bool
}

// userFields are the form fields below /admin/users.
func userFields(path string) ([]string, bool) {
	switch path {
	case "/admin/users/new", "/admin/users/rights":
		return []string{"csrf", "id", "role", "source", "target", "code"}, true
	case "/admin/users/reset", "/admin/users/disable", "/admin/users/enable", "/admin/users/remove":
		return []string{"csrf", "id", "code"}, true
	case sessionPath:
		return []string{"csrf", "minutes", "own"}, true
	case ownMailPath, ownMailRemove:
		return []string{"csrf", "address", "code"}, true
	case ownMailConfirm:
		return []string{"csrf", "mail"}, true
	case "/admin/users/password":
		return []string{"csrf", "old", "password", "password2", "code"}, true
	}
	return nil, false
}

func userScopeField(path, field string, n int) bool {
	return (path == "/admin/users/new" || path == "/admin/users/rights") && (field == "source" || field == "target") && n >= 1 && n <= 64
}

func (b *browserUI) usersPage(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	if !v.Accounts {
		fail(http.StatusNotFound, "Konten gibt es nur bei der Anmeldung mit Benutzername und Passwort.")
		return
	}
	v.Section = "users"
	view := &browserUsersView{}
	v.Users = view
	if r.URL.Path == "/admin/users/password" {
		b.ownPassword(w, r, c, v, fail)
		return
	}
	if r.URL.Path == ownMailPath || strings.HasPrefix(r.URL.Path, ownMailPath+"/") {
		b.ownMail(w, r, c, v, fail)
		return
	}
	if !v.CanManage {
		fail(http.StatusForbidden, "Die Benutzerverwaltung benötigt Administratorrechte.")
		return
	}
	v.Title = "Benutzer"
	accounts, err := b.store.ConsoleAccounts(r.Context(), c, time.Now())
	if err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	inventory, err := b.store.Snapshot(r.Context())
	if err != nil {
		fail(http.StatusServiceUnavailable, "Zustand konnte nicht geladen werden. Seite erneut öffnen.")
		return
	}
	if b.limit != nil {
		view.Session = newBrowserSessionView(b.limit.minutes())
	}
	if r.URL.Path == sessionPath && r.Method == http.MethodPost && b.limit != nil {
		status, message := b.changeSessionLimit(r, c, view)
		if status == 0 {
			http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
			return
		}
		v.Error, view.List = message, true
		for _, a := range accounts {
			view.Rows = append(view.Rows, userRow(v, a))
		}
		b.render(w, status, v)
		return
	}
	action, status := strings.TrimPrefix(r.URL.Path, "/admin/users/"), http.StatusOK
	if r.Method == http.MethodGet {
		switch {
		case r.URL.Path == "/admin/users" && r.URL.RawQuery == "":
			view.List = true
			for _, a := range accounts {
				view.Rows = append(view.Rows, userRow(v, a))
			}
		case action == "new" && r.URL.RawQuery == "":
			v.Title = "Benutzer anlegen"
			view.New, view.Role = true, string(access.BackupOperator)
			view.scopes(inventory, nil, nil)
		case action == "detail":
			q, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || len(q) != 1 || len(q["id"]) != 1 {
				fail(http.StatusBadRequest, "Ungültiger Verwaltungsaufruf.")
				return
			}
			account, ok := findAccount(accounts, q.Get("id"))
			if !ok {
				fail(http.StatusNotFound, "Diesen Benutzer gibt es nicht.")
				return
			}
			view.show(&v, inventory, account)
		default:
			fail(http.StatusNotFound, "Diese Seite gibt es nicht.")
			return
		}
		b.render(w, status, v)
		return
	}
	target := access.Principal{ID: strings.TrimSpace(r.PostForm.Get("id"))}
	account, known := findAccount(accounts, target.ID)
	kind := state.AccountAction("user-" + action)
	switch kind {
	case "user-new":
		kind = state.AccountCreate
	case state.AccountRights, state.AccountReset, state.AccountDisable, state.AccountEnable, state.AccountRemove:
		if !known {
			fail(http.StatusNotFound, "Diesen Benutzer gibt es nicht.")
			return
		}
	default:
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	if kind == state.AccountCreate || kind == state.AccountRights {
		target.Role = access.Role(r.PostForm.Get("role"))
		if target.Role != access.Administrator {
			target.SourceIDs, target.RepositoryIDs = r.PostForm["source"], r.PostForm["target"]
		}
	}
	if kind == state.AccountCreate {
		v.Title = "Benutzer anlegen"
		view.New, view.ID, view.Role = true, target.ID, string(target.Role)
		view.scopes(inventory, r.PostForm["source"], r.PostForm["target"])
	} else {
		view.show(&v, inventory, account)
		if kind == state.AccountRights {
			view.Role = string(target.Role)
			view.scopes(inventory, r.PostForm["source"], r.PostForm["target"])
		}
	}
	password := ""
	switch {
	case kind == state.AccountCreate && (!identifiers.Valid(target.ID) || target.ID == "local-admin"):
		v.Error, status = "Der Name besteht aus Kleinbuchstaben, Ziffern, Bindestrich oder Unterstrich und hat höchstens 64 Zeichen.", http.StatusUnprocessableEntity
	case (kind == state.AccountCreate || kind == state.AccountRights) && target.Validate() != nil:
		v.Error, status = "Bediener und Prüfer brauchen mindestens einen Rechner und ein Sicherungsziel.", http.StatusUnprocessableEntity
	default:
		password, err = b.store.ChangeConsoleAccount(r.Context(), c, r.PostForm.Get("code"), kind, target, time.Now().UTC())
		switch {
		case err == nil:
		case errors.Is(err, state.ErrConsoleLogin):
			v.Error, status = v.proofRefused(), http.StatusUnauthorized
		case errors.Is(err, state.ErrAccountSelf):
			v.Error, status = "Das eigene Konto kann nur ein anderer Administrator ändern.", http.StatusConflict
		case errors.Is(err, state.ErrAccountName):
			v.Error, status = "Dieser Name ist schon vergeben. Auch entfernte Namen bleiben belegt.", http.StatusConflict
		default:
			v.Error, status = "Die Änderung wurde nicht gespeichert. Seite erneut öffnen.", http.StatusServiceUnavailable
		}
	}
	if v.Error != "" {
		b.render(w, status, v)
		return
	}
	if password != "" {
		// Shown in this answer only; a reload repeats a used code and fails.
		v.Users = &browserUsersView{Password: password, ForUser: target.ID}
		b.render(w, status, v)
		return
	}
	http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
}

func findAccount(accounts []state.ConsoleAccount, id string) (state.ConsoleAccount, bool) {
	for _, a := range accounts {
		if a.ID == id {
			return a, true
		}
	}
	return state.ConsoleAccount{}, false
}

func userRole(v browserView, role access.Role) string {
	switch role {
	case access.Administrator:
		return v.Text("Administrator")
	case access.BackupOperator:
		return v.Text("Bediener")
	}
	return v.Text("Prüfer")
}

func userRow(v browserView, a state.ConsoleAccount) browserUserRow {
	row := browserUserRow{ID: a.ID, Role: userRole(v, a.Role), Sources: strings.Join(a.SourceIDs, ", "), Targets: strings.Join(a.RepositoryIDs, ", "), State: v.Text("Aktiv"), Factor: a.Factor, Disabled: a.Disabled, Self: a.ID == v.Principal.ID}
	if a.Role == access.Administrator {
		row.Sources, row.Targets = v.Text("Alle"), v.Text("Alle")
	}
	switch {
	case a.Disabled:
		row.State = v.Text("Gesperrt")
	case !a.LockedUntil.IsZero():
		row.State = v.Text("Nach Fehlversuchen gesperrt")
	case a.Onetime:
		row.State = v.Text("Wartet auf erste Anmeldung")
	}
	return row
}

func (u *browserUsersView) show(v *browserView, inventory state.Snapshot, a state.ConsoleAccount) {
	row := userRow(*v, a)
	v.Title = a.ID
	u.User, u.ID, u.Role = &row, a.ID, string(a.Role)
	u.scopes(inventory, a.SourceIDs, a.RepositoryIDs)
}

func (u *browserUsersView) scopes(inventory state.Snapshot, sources, targets []string) {
	u.Sources, u.Targets = nil, nil
	for _, s := range inventory.Sources {
		u.Sources = append(u.Sources, browserUserScope{s.ID, contains(sources, s.ID)})
	}
	for _, t := range inventory.Targets {
		u.Targets = append(u.Targets, browserUserScope{t.ID, contains(targets, t.ID)})
	}
}

// ownPassword is open to every account. Afterwards all its sessions are over.
func (b *browserUI) ownPassword(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v browserView, fail func(int, string)) {
	v.Title = "Mein Konto"
	v.Users.Own, v.Users.Mail = true, b.ownMailView(r, c)
	if r.URL.RawQuery != "" {
		fail(http.StatusBadRequest, "Ungültiger Verwaltungsaufruf.")
		return
	}
	if r.Method == http.MethodGet {
		b.render(w, http.StatusOK, v)
		return
	}
	f := r.PostForm
	if f.Get("password") != f.Get("password2") {
		v.Error = "Die neuen Passwörter stimmen nicht überein."
		b.render(w, http.StatusUnprocessableEntity, v)
		return
	}
	switch err := b.store.ChangeOwnPassword(r.Context(), c.Fingerprint, f.Get("old"), f.Get("code"), f.Get("password"), time.Now().UTC()); {
	case err == nil:
	case errors.Is(err, state.ErrConsolePassword):
		v.Error = "Neues Passwort ungültig: 12 bis 256 Zeichen und anders als das bisherige."
		b.render(w, http.StatusUnprocessableEntity, v)
		return
	case errors.Is(err, state.ErrConsoleLogin):
		v.Error = "Das bisherige Passwort stimmt nicht. Nach mehreren Fehlversuchen fünf Minuten warten."
		if v.HasFactor {
			v.Error = "Passwort oder Code stimmt nicht. Jeder Code gilt nur einmal."
		}
		b.render(w, http.StatusUnauthorized, v)
		return
	default:
		v.Error = "Die Änderung wurde nicht gespeichert. Seite erneut öffnen."
		b.render(w, http.StatusServiceUnavailable, v)
		return
	}
	b.endSession(w, r, c)
	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}
