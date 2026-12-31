package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ur-backupos/internal/state"
)

// systemNotRecorded: a change that the audit ledger does not hold is not made.
const systemNotRecorded = "Die Änderung konnte nicht protokolliert werden und wurde nicht ausgeführt."

// systemReport is the outcome of a system change as its root helper reported
// it. The helper only knows the actor from the request of this server.
type systemReport struct {
	actor  string
	change state.SystemChange
	ok     bool
	at     time.Time
}

// systemReporter is a handoff to a root helper that reports outcomes.
type systemReporter interface{ report() (systemReport, bool) }

func (b *browserUI) systemReporters() (out []systemReporter) {
	if b.network != nil {
		out = append(out, b.network)
	}
	if b.firewall != nil {
		out = append(out, b.firewall)
	}
	if b.hostSetup != nil {
		out = append(out, b.hostSetup)
	}
	if b.updates != nil {
		out = append(out, b.updates, channelReporter{b})
	}
	if b.config != nil {
		out = append(out, b.config, configRestoreReporter{b.config})
	}
	return out
}

// watchSystem records the outcomes of the helpers. The change itself may have
// restarted this server, so the first look happens at once.
func (b *browserUI) watchSystem(ctx context.Context, reporters []systemReporter, every time.Duration) {
	last := make([]systemReport, len(reporters))
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		for i, reporter := range reporters {
			r, ok := reporter.report()
			if ok && r != last[i] && b.store.CompleteSystemChange(ctx, r.actor, r.change, r.ok, r.at) == nil {
				last[i] = r
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func auditAction(v browserView, e state.VaultEvent) string {
	switch e.Action {
	case "system.requested":
		return v.Text("Systemänderung angefordert")
	case "system.completed":
		return v.Text("Systemänderung beendet")
	}
	return e.Action
}

func auditSubject(v browserView, e state.VaultEvent) string {
	if e.Action == "identity.denied" {
		switch e.Subject {
		case state.DeniedAccess:
			return v.Text("Abgelehnt: keine Berechtigung")
		case state.DeniedRequest:
			return v.Text("Abgelehnt: ungültige Anfrage")
		case state.DeniedSession:
			return v.Text("Abgelehnt: Sitzung beendet")
		}
	}
	if !strings.HasPrefix(e.Action, "system.") {
		return e.Subject
	}
	switch e.Subject {
	case "network-apply":
		return v.Text("Netzwerk: erproben")
	case "network-confirm":
		return v.Text("Netzwerk: dauerhaft übernehmen")
	case "network-revert":
		return v.Text("Netzwerk: zurücknehmen")
	case "network-saved":
		return v.Text("Netzwerk: dauerhaft aktiv")
	case "network-reverted":
		return v.Text("Netzwerk: zurückgenommen")
	case "network-expired":
		return v.Text("Netzwerk: nicht bestätigt, alte Einstellung gilt")
	case "network-failed":
		return v.Text("Netzwerk: fehlgeschlagen")
	case "power-restart":
		return v.Text("Neustart")
	case "power-off":
		return v.Text("Ausschalten")
	case "power-cancel":
		return v.Text("Neustart oder Ausschalten: abgebrochen")
	case "power-failed":
		return v.Text("Neustart oder Ausschalten: nicht ausgeführt")
	case liftSubject:
		return v.Text("Plan arbeitet mit der neuen restic-Version")
	case "diagnostics-download":
		return v.Text("Diagnosepaket heruntergeladen")
	case "certificate-server":
		return v.Text("Serverzertifikat erneuern")
	case "certificate-issuer":
		return v.Text("Ausstellung für Rechner erneuern")
	case "service-restart-server":
		return v.Text("Dienst neu starten: Verwaltung und Aufträge")
	case "service-restart-storage":
		return v.Text("Dienst neu starten: Speicher")
	case "service-restart-time":
		return v.Text("Dienst neu starten: Uhrzeit")
	case "service-cancel":
		return v.Text("Dienst neu starten: abgebrochen")
	case "pair-create":
		return v.Text("Rechner anbinden: Befehl erzeugt")
	case "pair-accept":
		return v.Text("Rechner anbinden: Anfrage angenommen")
	case "session-limit":
		return v.Text("Automatisches Abmelden geändert")
	case "update-source":
		return v.Text("Update: Quelle und Suche geändert")
	case "update-download":
		return v.Text("Update: herunterladen")
	case "update-channel-dev":
		return v.Text("Update: Dev-Stände erlaubt")
	case "update-channel-stable":
		return v.Text("Update: nur noch stabile Versionen")
	case "update-auto":
		return v.Text("Update: Dev-Stände von selbst einspielen geändert")
	case "update-stop":
		return v.Text("Update: Suche oder Herunterladen abgebrochen")
	case "update-check":
		return v.Text("Update: Paket prüfen")
	case "update-checked":
		return v.Text("Update: Paket ist gültig")
	case "update-prepare":
		return v.Text("Update: neue Version vorbereiten")
	case "update-prepared":
		return v.Text("Update: neue Version ist vorbereitet")
	case "update-start":
		return v.Text("Update: starten")
	case "update-cancel":
		return v.Text("Update: Start abgebrochen")
	case "update-confirmed":
		return v.Text("Update: neue Version läuft")
	case "update-returned":
		return v.Text("Update: zur vorherigen Version zurückgekehrt")
	case "update-failed":
		return v.Text("Update: fehlgeschlagen")
	case "config-create":
		return v.Text("Konfiguration: Sicherung erstellen")
	case "config-created":
		return v.Text("Konfiguration: Sicherung erstellt")
	case "config-download":
		return v.Text("Konfiguration: Sicherung heruntergeladen")
	case "config-failed":
		return v.Text("Konfiguration: Sicherung fehlgeschlagen")
	case "config-check":
		return v.Text("Konfiguration: Datei zum Zurückspielen prüfen")
	case "config-restore":
		return v.Text("Konfiguration: zurückspielen")
	case "config-restored":
		return v.Text("Konfiguration: zurückgespielt")
	case "config-restore-failed":
		return v.Text("Konfiguration: nicht zurückgespielt")
	case "config-release":
		return v.Text("Konfiguration: Rechner freigegeben")
	case "restore-abandon":
		return v.Text("Wiederherstellung: Abbruch bestätigt")
	case "notify-mail":
		return v.Text("Benachrichtigungen: Mail gespeichert")
	case "notify-mail-removed":
		return v.Text("Benachrichtigungen: Mail entfernt")
	case "notify-hook":
		return v.Text("Benachrichtigungen: Webhook gespeichert")
	case "notify-hook-removed":
		return v.Text("Benachrichtigungen: Webhook entfernt")
	case "notify-rules":
		return v.Text("Benachrichtigungen: Regeln gespeichert")
	case "user-create":
		return v.Text("Benutzer: angelegt")
	case "user-rights":
		return v.Text("Benutzer: Rechte geändert")
	case "user-reset":
		return v.Text("Benutzer: Zugang zurückgesetzt")
	case "user-disable":
		return v.Text("Benutzer: gesperrt")
	case "user-enable":
		return v.Text("Benutzer: entsperrt")
	case "user-remove":
		return v.Text("Benutzer: entfernt")
	case "user-factor":
		return v.Text("Benutzer: zweiter Faktor eingerichtet")
	case "user-factor-removed":
		return v.Text("Benutzer: zweiter Faktor entfernt")
	case "user-mail":
		return v.Text("Benutzer: Mailadresse bestätigt")
	case "user-mail-removed":
		return v.Text("Benutzer: Mailadresse entfernt")
	case "user-recovery-code":
		return v.Text("Benutzer: Code zum Zurücksetzen angefordert")
	case "user-recovery":
		return v.Text("Benutzer: Passwort per Mail zurückgesetzt")
	case "appliance-setup":
		return v.Text("Appliance: eingerichtet")
	case "recovery-key":
		return v.Text("Wiederherstellungsschlüssel: Aufbewahrung bestätigt")
	case "user-password":
		return v.Text("Benutzer: eigenes Passwort geändert")
	case "firewall-apply":
		return v.Text("Firewall: ändern")
	case "host-apply":
		return v.Text("Name und Zeit: ändern")
	case "host-saved":
		return v.Text("Name und Zeit: übernommen")
	case "host-failed":
		return v.Text("Name und Zeit: fehlgeschlagen")
	case "firewall-saved":
		return v.Text("Firewall: übernommen")
	case "firewall-default":
		return v.Text("Firewall: Grundregel")
	case "network-default":
		return v.Text("Netzwerk: auf DHCP zurückgesetzt")
	case "firewall-failed":
		return v.Text("Firewall: fehlgeschlagen")
	}
	return e.Subject
}

// auditDetail shows the address of a network change the way it was entered and
// the refusals an entry stands for besides its own.
func auditDetail(v browserView, e state.VaultEvent) string {
	if n, first, last, ok := state.HeldDenials(e); ok {
		return fmt.Sprintf(v.Text("%s weitere: %s bis %s"), v.Number(n), v.Date(first), v.Date(last))
	}
	if strings.HasPrefix(e.Subject, "update-") {
		return strings.ReplaceAll(e.JobID, "-", ".")
	}
	if !strings.HasPrefix(e.Subject, "network-") || !strings.HasPrefix(e.Action, "system.") {
		return e.JobID
	}
	part := strings.Split(strings.TrimPrefix(e.JobID, "static-"), "-")
	if len(part) != 5 {
		return strings.ToUpper(e.JobID)
	}
	return strings.Join(part[:4], ".") + "/" + part[4]
}
