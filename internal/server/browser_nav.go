package server

// browserNavItem is one link. Current is the aria-current value: "page" for
// the open page, "true" for the area that contains it, empty otherwise.
type browserNavItem struct{ Label, Href, Current string }

// browserNavArea is one of the main navigation points with the pages below it.
type browserNavArea struct {
	browserNavItem
	Key   string
	Pages []browserNavItem // the second row: pages, or groups of pages
	Group browserNavGroup  // the open group with its own row
	All   []browserNavGroup
}

// browserNavGroup is a named set of pages. An area without groups has one
// without a name.
type browserNavGroup struct {
	Label string
	Pages []browserNavItem
}

// Nav lists the areas and pages this principal may open. It only decides what
// is shown; every handler checks its own permission again. An area without any
// permitted page is left out, and its link opens the first permitted page.
func (v browserView) Nav() []browserNavArea {
	if v.Login || v.Factor != nil || v.First != nil || v.Forgot != nil {
		return nil
	}
	type page struct {
		section     string
		allowed     bool
		label, href string
		group       string
	}
	status, net, device, entry := v.Text("Status"), v.Text("Netzwerk"), v.Text("Gerät"), v.Text("Zugriff")
	storage := v.Section
	if v.Pool != nil {
		storage = "storage-pool"
	}
	areas := []struct {
		key, label, current string
		pages               []page
	}{
		{"overview", v.Text("Übersicht"), v.Section, []page{
			{"overview", true, v.Text("Übersicht"), "/admin/overview", ""},
			{"activity", true, v.Text("Vorgänge"), activityPath, ""},
			{"jobs", true, v.Text("Aufträge"), "/admin/jobs", ""}}},
		{"machines", v.Text("Rechner"), v.Section, []page{
			{"sources", true, v.Text("Rechner"), "/admin/sources", ""},
			{"plans", true, v.Text("Backuppläne"), "/admin/plans", ""},
			{"pools", v.CanManage, v.Text("Jobpools"), "/admin/pools", ""},
			{"agents", v.CanConnect, v.Text("Rechner anbinden"), connectPath, ""}}},
		{"storage", v.Text("Speicher"), storage, []page{
			{"storage", v.CanStorage, v.Text("Speicher"), "/admin/storage", ""},
			{"storage-pool", v.CanStorage, v.Text("Pool"), "/admin/storage/pool", ""},
			{"targets", true, v.Text("Sicherungsziele"), "/admin/targets", ""}}},
		{"restore", v.Text("Wiederherstellen"), v.Section, []page{
			{"restores", true, v.Text("Wiederherstellen"), "/admin/restores/new", ""}}},
		{"system", v.Text("System"), v.Section, []page{
			{"system", v.CanManage, v.Text("Systemleistung"), "/admin/system", status},
			{"services", v.CanManage, v.Text("Dienste"), servicesPath, status},
			{"journal", v.CanManage, v.Text("Protokoll"), "/admin/system/journal", status},
			{"diagnostics", v.CanManage, v.Text("Diagnose"), diagnosticsPath, status},
			{"network", v.CanManage, v.Text("Netzwerk"), "/admin/system/network", net},
			{"firewall", v.CanManage, v.Text("Firewall"), "/admin/setup/firewall", net},
			{"certificates", v.CanManage, v.Text("Zertifikate"), certificatesPath, net},
			{"host", v.CanManage, v.Text("Name und Zeit"), "/admin/system/host", device},
			{"notify", v.CanManage, v.Text("Benachrichtigungen"), notifyPath, device},
			{"updates", v.CanManage, v.Text("Updates"), "/admin/system/updates", device},
			{"config", v.CanManage, v.Text("Konfiguration"), configPath, device},
			{"energy", v.CanManage, v.Text("Energie"), "/admin/energy", device},
			{"power", v.CanManage, v.Text("Neustart"), "/admin/system/power", device},
			{"users", v.CanManage && v.Accounts, v.Text("Benutzer"), "/admin/users", entry},
			{"identities", v.CanManage, v.Text("Identitäten"), "/admin/identities", entry},
			{"vault", true, v.Text("Schlüssel-Metadaten"), "/admin/vault", entry},
			{"audit", v.CanAudit, v.Text("Sicherheitsnachweise"), "/admin/audit", entry}}},
	}
	var nav []browserNavArea
	for _, a := range areas {
		area := browserNavArea{Key: a.key}
		area.Label = a.label
		for _, p := range a.pages {
			if !p.allowed {
				continue
			}
			if n := len(area.All); n == 0 || area.All[n-1].Label != p.group {
				area.All = append(area.All, browserNavGroup{Label: p.group})
			}
			group := &area.All[len(area.All)-1]
			item := browserNavItem{Label: p.label, Href: p.href}
			if p.section == a.current {
				item.Current, area.Current = "page", "true"
				area.Group.Label = p.group
			}
			group.Pages = append(group.Pages, item)
		}
		if len(area.All) == 0 {
			continue
		}
		area.Href = area.All[0].Pages[0].Href
		if len(area.All) == 1 {
			// One group is no choice: its pages are the second row.
			area.Pages = area.All[0].Pages
		} else {
			for _, g := range area.All {
				item := browserNavItem{Label: g.Label, Href: g.Pages[0].Href}
				if area.Current != "" && g.Label == area.Group.Label {
					item.Current = "true"
					area.Group.Pages = g.Pages
				}
				area.Pages = append(area.Pages, item)
			}
		}
		if len(area.Pages) == 1 {
			// A single page needs no second row; the area link is the page.
			area.Current, area.Pages = area.Pages[0].Current, nil
		}
		nav = append(nav, area)
	}
	return nav
}
