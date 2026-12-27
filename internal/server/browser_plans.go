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
	for _, id := range s.Active {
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
	case PlanUnreadable:
		return v.Text("Planverzeichnis nicht lesbar")
	}
	return v.Text("Schlüssel, Programme oder Wiederherstellung nicht nutzbar")
}
