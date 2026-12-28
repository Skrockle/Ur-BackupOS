package server

import (
	"context"
	"time"

	"ur-backupos/internal/state"
)

// ledgerNames says what a record of limited size is called on the pages.
var ledgerNames = map[string]string{
	state.LedgerVaultEvents:    "Sicherheitsprotokoll",
	state.LedgerIdentityEvents: "Anmeldeprotokoll",
	state.LedgerCredentials:    "Verzeichnis der Zertifikate",
	state.LedgerInvitations:    "Verzeichnis der Einladungen",
	state.LedgerJobs:           "Auftragsverzeichnis",
	state.LedgerStateFile:      "Systemdatenbank",
}

func (b *browserUI) ledgers(ctx context.Context, now time.Time) ([]state.LedgerUse, error) {
	if b.ledgerUse != nil {
		return b.ledgerUse(ctx, now)
	}
	if b.store == nil {
		return nil, nil
	}
	return b.store.LedgerUsage(ctx, now)
}

func ledgerText(v browserView, u state.LedgerUse) (title, detail string) {
	title = v.Text(ledgerNames[u.Name]) + ": " + v.Number(u.Percent()) + " % " + v.Text("belegt")
	if u.FullAt > 0 {
		detail = v.Text("Voraussichtlich voll am") + " " + v.UnixDate(u.FullAt)
	}
	return title, detail
}

// ledgerPoints names the records that run full, at the same marks as the
// notification.
func (b *browserUI) ledgerPoints(ctx context.Context, v browserView, now time.Time) (out []browserOpenPoint) {
	if !v.CanManage {
		return nil
	}
	use, err := b.ledgers(ctx, now)
	if err != nil {
		return nil
	}
	for _, u := range use {
		if !u.Warn() {
			continue
		}
		p := browserOpenPoint{State: "attention"}
		if u.Percent() >= 95 {
			p.State = "failed"
		}
		p.Text, p.Detail = ledgerText(v, u)
		switch u.Name {
		case state.LedgerVaultEvents, state.LedgerIdentityEvents:
			p.Href = "/admin/audit"
		case state.LedgerJobs:
			p.Href = "/admin/jobs"
		}
		out = append(out, p)
	}
	return out
}
