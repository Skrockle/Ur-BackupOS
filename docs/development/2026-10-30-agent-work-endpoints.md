# Gebundener Agentenabruf und Fortschrittsannahme

AP05/#15 mit AP03/#13, 30. Oktober 2026. Interner Entwicklungsstand, kein fertiger Agent und keine v1-Freigabe.

`GET /api/v1/agent/offers` liefert höchstens acht bereits intern gebundene, aktuelle geschützte Backupausführungen. Der gemeinsame Store authentifiziert das aktuelle Zertifikat erneut und prüft Agentidentität, Source/Repository, Policy, Controllerepoche, laufenden Job, Lease und Ressourcenlocks in derselben Transaktion. Ohne Bindung keine Offerte. Abgelaufene Ausführungen werden nicht angeboten; pending/widerrufene Zertifikate werden abgewiesen. Keine Claim-/Leaseerneuerung oder neue Ausführung aus einem Abruf.

Das versionierte Angebot enthält nur Job-/Execution-/Policy-/Source-/Repository-ID, Operationsart und Leaseende. Keine internen Claimtoken/Epochen, Secrets, freien Befehle, Dateipfade oder Ziel-URLs. Das Angebot allein ist ausdrücklich keine native Startfreigabe: lokale registrierte Quellprofile, Qualifikation, Secret-/Helperfreigabe und Wiederanlaufabgleich bleiben erforderlich.

`POST /api/v1/agent/status` akzeptiert höchstens 4096 Bytes unter dem vorhandenen nicht-browserfähigen mTLS-Agentenvertrag. Striktes JSON, aktuelle Agentenidentität und persistente Dispatch-/Sequenzprüfung verwenden dieselben bestehenden Owner. Identische Wiederholung 204; widersprüchliche Meldung oder behaupteter Commit wird abgewiesen. Kein Jobabschluss, keine Secretübergabe und keine Lease-/Lockveränderung. Verwaltungsrollen erhalten keinen Agentenendpunktzugriff.

Tatsächliche HTTPS-Integration verwendet die bestehende Agentenaufnahme mit beiden Zertifikatspfaden (externe Zertifikate sowie verschlüsselte Offline-PKI). Auftragsabruf, nicht exportierter Claimtoken, Fortschritt/Wiederholung, Zertifikatsrotation und Widerruf auf bestehender Verbindung sind geprüft. Zusätzlich Queryinjektion, falsche Methode, Browser-Origin, übergroßer Status, unbekannte Befehlsfelder und doppelte JSON-Schlüssel abgewiesen. Übergroße Eingaben dürfen die Verbindung absichtlich schließen; diese Proben verwenden einen getrennten Client, damit der unabhängige Same-Connection-Widerrufsnachweis erhalten bleibt.

Korrigierter vollständiger Server-Race-Lauf bestanden (6,399 Sekunden). Der erste Gesamtlauf scheiterte an der inzwischen korrigierten Annahme, auch nach absichtlich übergroßer Eingabe dieselbe Verbindung wiederzuverwenden. Anschließend vollständigen frischen Race-Gesamtlauf bestanden, einschließlich Server (6,422 s) und State (56,948 s). [Paketresultate](evidence/2026-10-30-agent-endpoints-race.txt). Vet/Format und Cross-Builds Windows/amd64 sowie macOS/arm64 bestanden. Native Engineausführung ist in diesem Metadaten-/Identitätslauf nicht aktiviert; vorhandene echte Schema-9-Backup-/Restorebelege bleiben separat.

Nächste Schritte: begrenzter Go-Agentenclient, registrierte Quell-/Konsistenzprofile, konkrete Empfänger-/Secret-/Recoverybindung, Watchdog und unabhängige native Abschlussbelege. Keine Shell-/Hooksteuerung und kein Import von Agenten-JSON als state.Outcome. VM .173 und Plattform-/Betriebs-/Sicherheitsabnahmen bleiben offen.

## Nachfolgender Stand: dauerhafte Admission

[Schema 10 und Angebotsformat 2](2026-10-30-durable-start-window.md) ergänzen die dauerhafte konkrete Startfrist, explizite Migration aus 1–9 und isolierte alte Recoveryarchive. Angebote, Watchdog, verschlüsselter Secretpayload und privater Launcherplan binden denselben Wert. Format-1-Statusbeobachtungen bleiben erhalten. Die zuvor beschriebene flüchtige Claimfrist ist damit im gemeinsamen Store behoben; konkrete Remoteausführung und Betriebsfreigabe bleiben offen. Die oben genannten Commit-/Teststände bleiben historische Nachweise.
