package server

// browserPlansView lists the plans of computers and why one does not run.
type browserPlansView struct {
	Rows []browserPlanRow
}

type browserPlanRow struct {
	ID, State, Text string
}

func plansView(v browserView, s PlanStatus) *browserPlansView {
	out := &browserPlansView{}
	phase, state := v.Text("Wartet auf den Speicher"), "queued"
	switch s.Phase {
	case PlansActive:
		phase, state = v.Text("Aktiv"), "succeeded"
	case PlansStopped:
		phase, state = v.Text("Aufträge gesperrt"), "failed"
	case PlansPending:
		phase, state = v.Text("Wird übernommen, sobald kein Auftrag läuft"), "queued"
	}
	for _, id := range s.New {
		out.Rows = append(out.Rows, browserPlanRow{id, state, phase})
	}
	for _, b := range s.Held {
		state := "queued"
		if b.Reason == PlanTooSlow {
			state = "failed"
		}
		out.Rows = append(out.Rows, browserPlanRow{b.ID, state, planReasonText(v, b.Reason)})
	}
	for _, id := range s.Active {
		if blockedPlan(s.Held, id) {
			continue
		}
		out.Rows = append(out.Rows, browserPlanRow{id, state, phase})
	}
	for _, b := range s.Blocked {
		if contains(s.New, b.ID) {
			continue // an interrupted setup that was repeated since the start
		}
		id := b.ID
		if id == "" {
			id = v.Text("Alle Pläne")
		}
		out.Rows = append(out.Rows, browserPlanRow{id, "failed", planReasonText(v, b.Reason)})
	}
	if len(out.Rows) == 0 {
		return nil
	}
	return out
}

func blockedPlan(list []BlockedPlan, id string) bool {
	for _, b := range list {
		if b.ID == id {
			return true
		}
	}
	return false
}

func planReasonText(v browserView, reason PlanReason) string {
	switch reason {
	case PlanIncomplete:
		return v.Text("Einrichtung unvollständig")
	case PlanDamaged:
		return v.Text("Plandaten beschädigt")
	case PlanMismatch:
		return v.Text("Passt nicht zum gespeicherten Plan")
	case PlanTooMany:
		return v.Text("Mehr als acht Pläne")
	case PlanDirectory:
		return v.Text("Wiederherstellungsordner nicht wiedererkannt")
	case PlanSlow:
		return v.Text("Startprüfung dauert zu lange, wird wiederholt")
	case PlanTooSlow:
		return v.Text("Startprüfung dauert zu lange. Appliance neu starten.")
	case PlanUnreadable:
		return v.Text("Planverzeichnis nicht lesbar")
	}
	return v.Text("Schlüssel, Programme oder Wiederherstellung nicht nutzbar")
}

// planRunText is the cell of the plan list: one state, never a promise.
func planRunText(v browserView, r PlanRun) string {
	switch r.State {
	case PlanRuns:
		return v.Text("Läuft gerade")
	case PlanNext:
		return v.Text("Nächster Lauf") + " " + v.Date(r.Next)
	case PlanManual:
		return v.Text("Nur von Hand")
	}
	switch r.Gap {
	case GapRecovery:
		return v.Text("Recoverybetrieb · ausschließlich lesend")
	case GapUnresolved:
		return v.Text("Abgleich erforderlich")
	case GapNoPool:
		return v.Text("Kein Speicherpool")
	case GapTakingOver:
		return v.Text("Wird übernommen, sobald kein Auftrag läuft")
	case GapStorage:
		return v.Text("Wartet auf den Speicher")
	case GapStopped:
		return v.Text("Aufträge gesperrt")
	case GapBlocked:
		return v.Text("Gesperrt") + ": " + planReasonText(v, r.Reason)
	case GapAgent:
		return v.Text("Agent nicht angebunden")
	case GapAgentUnknown:
		return v.Text("Verbindung des Agenten unbekannt")
	case GapAway:
		return v.Text("Rechner meldet sich nicht")
	}
	return v.Text("Rechner nicht eingerichtet")
}

// planRunHref is the page where the viewer can act on the state, "" if none.
func (b *browserUI) planRunHref(v browserView, r PlanRun) string {
	if r.JobID != "" {
		return "/admin/jobs/detail?id=" + r.JobID
	}
	switch r.Gap {
	case GapNoPool:
		if v.CanStorage {
			return "/admin/storage/pool"
		}
	case GapStorage:
		if v.CanStorage {
			return "/admin/storage"
		}
	case GapNotSetUp, GapAgent, GapBlocked:
		if v.CanConnect && b.computers != nil && r.Gap != GapAgent {
			return "/admin/agents/setup"
		}
		if v.CanConnect {
			return "/admin/agents/connect"
		}
	}
	return ""
}
