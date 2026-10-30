# Untrusted Agentenstatus: Protokoll- und Bindungsgrundlage

AP05/#15 mit AP03/#13 und AP04/#14, 30. Oktober 2026. Entwicklungsgrundlage, noch keine Auftragszustellung oder neue Netzwerkroute.

`internal/agentwire` begrenzt Statusnachrichten auf 4096 Bytes, feste Version und Felder, gültige Job-/Ausführungsidentitäten, begrenzte Zähler und eine positive Sequenznummer. Unbekannte/mehrdeutige Felder, freie Fehlertexte, Secrets, Befehle, Rollen und angebliche Erfolgs-/Commitphasen werden abgewiesen. Zulässige Phasen sind Beobachtungen, keine vertrauenswürdigen nativen Ergebnisse.

`Store.CheckAgentStatus` prüft innerhalb derselben Transaktion aktuelle eingeschriebene Agentenidentität, Source-/Repository-/Policyzuordnung, laufende Backupausführung, aktuelle Epoche/Lease/Token und alle vorhandenen Ressourcenlocks. Recovery blockiert. Geprüft werden auch abgelaufene Claims, fremde Execution-ID, fehlende Locks, andere Sourcebindung, Widerruf und Controllerneustart. Die Prüfung verändert weder Jobstatus noch Referenz oder Claim.

Wichtig: dies ist ausschließlich eine aktuelle Bindungsprüfung. Es gibt noch keine dauerhafte Agentendispatchbindung, keine gespeicherte Sequenz, keine Statusannahme-API, keine Secretfreigabe und keine Ableitung von state.Outcome aus Agenten-JSON. Die Sequenz wird hier nur syntaktisch begrenzt; Wiederholung/Reihenfolge werden erst vom anschließenden persistenten Dispatchowner beurteilt. Keine Nebenablage als Ersatz für gemeinsame atomare State-/Migrationsregeln.

Die Protokoll-/Bindungs-/Negativtests, Vet und vollständige Race-Gesamtprüfung sind bestanden. [Paketresultate](evidence/2026-10-30-agent-status-race.txt). Native opt-in Tests werden in diesem allgemeinen Lauf übersprungen; die bereits dokumentierten realen Backup-/Restorebelege bleiben gesondert.

Nächster Schritt: persistente, migrationsgeprüfte Dispatch-/Sequenzbindung sowie konkret geprüfte Empfänger-/Secret-/Recoverybindung und unabhängiger nativer Ergebnisabgleich. [Sicherheitsentwurf](../architecture/2026-10-30-agent-job-boundary.md). AP05 und alle v1-Produkt-/Labor-/Sicherheitsgates bleiben offen.
