package server

import "net/http"

// liveHeader marks what an open page asks by itself to stay current. The
// question goes to the page's own address and through its own handler, so
// nobody sees more through it than on the page. It is no activity: the session
// ends as if nobody had asked.
const liveHeader = "X-Ubos-Live"

func liveQuestion(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get(liveHeader) == "1"
}
