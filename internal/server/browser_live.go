package server

import (
	"html/template"
	"net/http"
)

// liveHeader marks what an open page asks by itself to stay current. The
// question goes to the page's own address and through its own handler, so
// nobody sees more through it than on the page. It is no activity: the session
// ends as if nobody had asked.
const liveHeader = "X-Ubos-Live"

func liveQuestion(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get(liveHeader) == "1"
}

// follow lets the answer to a form go on asking like the page it belongs to.
// It is for steps that may stop the server or take its address away: a
// redirect would lead to a page that is gone. The script then puts the address
// of the page in the place of the form's, so that a reload sends nothing again.
func (v *browserView) follow(page string) {
	if v.Error == "" {
		v.LiveView = page
	}
}

// LiveWhole marks the content of a page that only shows state: the page asks
// again for all of it. Pages with a form to fill in mark their own parts
// instead. It is the attributes of the element around the content.
func (v browserView) LiveWhole() template.HTMLAttr {
	restarting := (v.Services != nil || v.Power != nil) && v.Power != nil && v.Power.Waiting != "" && v.Update == nil
	switch {
	case v.LiveView == "" || v.Error != "" || v.Form != nil:
		return ""
	case v.Overview, v.Machines != nil, v.Machine != nil, v.Storage != nil, v.System != nil, v.Services != nil, v.Certificates != nil, v.Power != nil && v.Update == nil:
	case (v.Workspace != nil || v.Columns != nil) && (v.Section == "jobs" || v.Section == "plans" || v.Section == "pools" || v.Section == "sources" || v.Section == "targets"):
	default:
		return ""
	}
	switch {
	case restarting:
		return `data-live="content" data-live-busy data-live-restart`
	case v.Activity > 0:
		return `data-live="content" data-live-busy="10"`
	}
	return `data-live="content"`
}

// Heading is what the page is headed with; a new one is read out.
func (v browserView) Heading() string {
	if v.Headline != "" {
		return v.Headline
	}
	return v.Text(v.Title)
}
