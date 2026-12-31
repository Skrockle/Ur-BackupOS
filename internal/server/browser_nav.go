package server

// browserNavItem is one link. Current is the aria-current value: "page" for
// the open page, "true" for the area that contains it, empty otherwise.
type browserNavItem struct{ Label, Href, Current string }

// browserNavArea is one of the main navigation points with the pages below it.
type browserNavArea struct {
	browserNavItem
	Key   string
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
	}
	storage := v.Section
	if v.Pool != nil {
		storage = "storage-pool"
	}
	areas := []struct {
		key, label, current string
		pages               []page
	}{
		{"overview", v.Text("Übersicht"), v.Section, []page{
			{"overview", true, v.Text("Übersicht"), "/admin/overview"},
			{"activity", true, v.Text("Vorgänge"), activityPath},
			{"jobs", true, v.Text("Aufträge"), "/admin/jobs"}}},
		{"machines", v.Text("Rechner"), v.Section, []page{
			{"sources", true, v.Text("Rechner"), "/admin/sources"},
			{"plans", true, v.Text("Backuppläne"), "/admin/plans"},
			{"pools", v.CanManage, v.Text("Jobpools"), "/admin/pools"},
			{"agents", v.CanConnect, v.Text("Agent anbinden"), "/admin/agents/connect"}}},
		{"storage", v.Text("Speicher"), storage, []page{
			{"storage", v.CanStorage, v.Text("Speicher"), "/admin/storage"},
			{"storage-pool", v.CanStorage, v.Text("Pool"), "/admin/storage/pool"},
			{"targets", true, v.Text("Sicherungsziele"), "/admin/targets"}}},
		{"restore", v.Text("Wiederherstellen"), v.Section, []page{
			{"restores", true, v.Text("Wiederherstellen"), "/admin/restores/new"}}},
		{"system", v.Text("System"), v.Section, []page{
			{"system", v.CanManage, v.Text("Systemleistung"), "/admin/system"},
			{"network", v.CanManage, v.Text("Netzwerk"), "/admin/system/network"},
			{"firewall", v.CanManage, v.Text("Firewall"), "/admin/setup/firewall"},
			{"host", v.CanManage, v.Text("Name und Zeit"), "/admin/system/host"},
			{"services", v.CanManage, v.Text("Dienste"), servicesPath},
			{"power", v.CanManage, v.Text("Neustart"), "/admin/system/power"},
			{"certificates", v.CanManage, v.Text("Zertifikate"), certificatesPath},
			{"updates", v.CanManage, v.Text("Updates"), "/admin/system/updates"},
			{"config", v.CanManage, v.Text("Konfiguration"), configPath},
			{"notify", v.CanManage, v.Text("Benachrichtigungen"), notifyPath},
			{"journal", v.CanManage, v.Text("Protokoll"), "/admin/system/journal"},
			{"diagnostics", v.CanManage, v.Text("Diagnose"), diagnosticsPath},
			{"energy", v.CanManage, v.Text("Energie"), "/admin/energy"},
			{"users", v.CanManage && v.Accounts, v.Text("Benutzer"), "/admin/users"},
			{"identities", v.CanManage, v.Text("Identitäten"), "/admin/identities"},
			{"vault", true, v.Text("Schlüssel-Metadaten"), "/admin/vault"},
			{"audit", v.CanAudit, v.Text("Sicherheitsnachweise"), "/admin/audit"}}},
	}
	var nav []browserNavArea
	for _, a := range areas {
		area := browserNavArea{Key: a.key}
		area.Label = a.label
		for _, p := range a.pages {
			if !p.allowed {
				continue
			}
			item := browserNavItem{Label: p.label, Href: p.href}
			if p.section == a.current {
				item.Current, area.Current = "page", "true"
			}
			area.Pages = append(area.Pages, item)
		}
		if len(area.Pages) == 0 {
			continue
		}
		area.Href = area.Pages[0].Href
		if len(area.Pages) == 1 {
			// A single page needs no second row; the area link is the page.
			area.Current, area.Pages = area.Pages[0].Current, nil
		}
		nav = append(nav, area)
	}
	return nav
}
