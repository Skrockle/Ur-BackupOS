package server

import (
	"net/http"

	"ur-backupos/internal/state"
)

// livePath answers what an open page asks by itself to stay current. It is the
// same handler as the page, so nobody sees more through it than on the page;
// only the frame around the content is left out.
const livePath = "/admin/live"

// liveViews are the pages that may ask, by the name that they send.
var liveViews = map[string]string{"pool": "/admin/storage/pool"}

// live turns the request into one for the page behind it. A repeated question
// is no activity, so the session ends as if nobody had asked.
func (b *browserUI) live(w http.ResponseWriter, r *http.Request, c state.VaultCaller, v *browserView) bool {
	if v.CSRF == "" || b.sessions.Peek(r, c.Fingerprint) != nil {
		http.Error(w, "session ended", http.StatusUnauthorized)
		return false
	}
	path, known := "", false
	if q := r.URL.Query(); len(q) == 1 && len(q["view"]) == 1 {
		path, known = liveViews[q.Get("view")]
	}
	if r.Method != http.MethodGet || !known {
		http.Error(w, "unknown view", http.StatusNotFound)
		return false
	}
	u := *r.URL
	u.Path, u.RawQuery = path, ""
	r.URL, v.Live = &u, true
	return true
}
