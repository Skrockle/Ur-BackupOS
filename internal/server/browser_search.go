package server

import (
	"context"

	"ur-backupos/internal/access"
)

// browserFindItem is one line of the search: a computer or a page. The search
// runs in the browser over this list, so typed text never leaves it.
type browserFindItem struct{ Label, Kind, Href string }

// maxFindMachines bounds what every page carries for the search. The list of
// computers has its own search for more.
const maxFindMachines = 500

// findMachines are the computers of the search. Without them, for example while
// the store is busy, the search still knows the pages.
func (b *browserUI) findMachines(ctx context.Context, v browserView) []browserFindItem {
	sources, err := b.store.Sources(ctx)
	if err != nil {
		return nil
	}
	var out []browserFindItem
	for _, s := range sources {
		if len(out) < maxFindMachines && v.Principal.Allows(access.ReadSource, access.Scope{SourceID: s.ID}) {
			out = append(out, browserFindItem{Label: s.ID, Kind: platformLabel(s.Kind), Href: "/admin/sources/detail?id=" + s.ID})
		}
	}
	return out
}

// Find lists what the search offers: computers first, then every page of the
// navigation. Both are already limited to what the principal may open.
func (v browserView) Find() []browserFindItem {
	if v.CSRF == "" {
		return nil
	}
	out := v.FindMachines
	for _, area := range v.Nav() {
		for _, group := range area.All {
			for _, page := range group.Pages {
				kind := area.Label
				if group.Label != "" {
					kind += " · " + group.Label
				}
				if page.Label == area.Label {
					kind = v.Text("Seite")
				}
				out = append(out, browserFindItem{Label: page.Label, Kind: kind, Href: page.Href})
			}
		}
	}
	return out
}
