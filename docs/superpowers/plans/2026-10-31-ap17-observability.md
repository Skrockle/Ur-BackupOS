# AP17: Observability – Superpowers-Umsetzungsplan

> **Für ausführende Agenten:** Vor jeder Umsetzung AGENTS.md, docs/development/agent-guide.md, den aktuellen Code, #62, den Architekturvorschlag und die relevanten REQ-/SEC-Verträge prüfen. Die passende Superpowers-Planungs-/Ausführungs-/Reviewmethode je Task verwenden. Die folgenden Checkboxen sind vollständig **offen**: Dies ist nur Planung, kein Implementierungs- oder Freigabenachweis.

**Datum:** 31. Oktober 2026  
**Anker:** [AP17/#62](https://github.com/Skrockle/Ur-BackupOS/issues/62), [Roadmap/#71](https://github.com/Skrockle/Ur-BackupOS/issues/71)  
**Architekturprüfung:** [Observability-Vorschlag](../../architecture/2026-10-31-observability-extension.md), [verbindliche Monitoringentscheidung](../../architecture/2026-10-25-prometheus-monitoring.md).  
**Goal:** Bestätigte Backup-/Archiv-/Restorezustände, Hostzustände und diagnostische Ereignisketten zuverlässig sichtbar machen, Probleme rechtzeitig alarmieren und optional verteilte Ursachenanalyse ermöglichen – ohne die Wiederherstellbarkeit oder den stromsparenden Appliancebetrieb von externer Telemetrie abhängig zu machen.

**Architecture:** Der bestehende Go-Controller mit internem Prometheus-Snapshotvertrag und getrenntem Node Exporter bleibt maßgeblich. **Loki, Prometheus und Grafana laufen ausschließlich extern** (Nutzerfestlegung); Alertmanager ist gemäß bestehendem Produktvertrag ebenfalls extern. Optionales OTel-Tracing und Logtransport gehen ausgehend an eine qualifizierte externe Annahmestelle. Keine lokale Loki-/Prometheus-/Grafana-/Jaeger-/Tempo-Datenbank, kein zweiter Go-Controller, kein verpflichtendes SaaS.

**Tech Stack:** Bestehendes Go-Modul und Prometheus-Go-Client; offizieller Node Exporter; bestehender externer Prometheus, Alertmanager und Grafana. Geplante Kandidaten (noch nicht eingeführt): Go log/slog, OpenTelemetry Go SDK/OTLP, externer Loki-Ingest und alternativ Jaeger **oder** Tempo als Tracebackend. Upstreamversionen/-APIs vor Implementation anhand Primärquelle und Context7 verifizieren und festpinnen. Keine unkontrollierten latest-Pakete.

## Umfang und Freigabestufen

- **AP17-v1-Kern, release-relevant:** reale persistente Fachmetriken, unabhängiger Hostexporter, mTLS/Managementgrenze, externe Alertregeln samt Frische/RPO/Archiv-/Restore-/RAID-/Reservealarmierung, Ausfall-/Last-/Kardinalitätsnachweise (REQ-MON-001–005).
- **Diagnose-Ergänzung, sinnvoll parallel zu echten Job-/Agentpfaden:** strukturierte bereinigte Go-Logs und Korrelation ohne neue Sicherheitsautorität. Ob dieser Umfang v1-Gate ist, nur anhand bestehender REQ-/SEC-Verträge entscheiden, nicht automatisch als neues Releasehindernis setzen.
- **Optionale Ausbaustufe nach stabiler vernetzter Agent-/Serverkette:** OpenTelemetry-Traces, externer Trace-Storage, Grafana-Trace-Links und SLO-/Error-Budget-Reporting. Kein stilles Aufblähen des offenen AP17-v1-Pakets. Falls separate Entwicklung nötig ist, im bestehenden GitHub-Issuemodell ein neues Folgepaket mit Meilenstein/Abhängigkeiten anlegen.
- **Querschnitt ab dem ersten Task:** Datenschutz/Redaction, Label-/Serienbudget, kleine Queues, Authentisierung, geplante Schlaf-/Offlinezeiten, fail-open nur beim **Telemetry-Export**, nie beim Backup-Commit oder bei Sicherheitsprüfungen.

Die Abhängigkeiten AP03 (Identität), AP04 (echte native Backends) und AP08 (isolierte Restores) sind seit Ende November 2026 auf Entwicklungs-/VM-Stufe abgenommen; der Agentpfad AP05/#52 und der Speicherbezug AP14/#59 bleiben offen. Vorzeitige Teilpläne werden dadurch nicht zur Produktfreigabe und ändern nicht das Label priority:next.

## Global Constraints

1. Projektbasis: Go für eigene Dienste; bestehender Store/Runner/Vault/Agent/Audit/Witness und UI-Vertrag bleiben Owner. Kein zweites Backend, kein Node-/React-Pfad.
2. Vorhandener Monitoringvertrag: 13 Gaugefamilien, Snapshot Validität/Frische getrennt, nur aktuell erlaubte Labels policy_id/target_id/kind, max. 256 Policies, 256 Ziele, 1.024 Paare, 20.000 eigene aktive Serien; aktuell 7.172 Serien im maximalen Modell. Jede Erweiterung braucht separate Serienbudget-/Kontraktprüfung.
3. Offizieller Node Exporter als unprivilegierter eigener systemd-Dienst. Scrape nur mit getrennter mTLS-Scraperidentität und Managementbindung; geplante Ports 9100/9443 sind keine pauschalen Firewallfreigaben. Startwerte 30 s Host, 60 s Fachzustand, 5 s Timeout; echte Lastmessung vor Freigabe.
4. Keine Eingangsroute durch Log-/Traceexport, keine Backup-/Lösch-/Restore-/Secretfunktionen über Telemetrie; keine Anforderung an dauerhafte Cloud-/Observability-Erreichbarkeit. Kein Scannen/Reparieren/Schreiben durch Scrape.
5. Kein Erfolg aus Agentenstatus, Prozess-Exitcode, bloßer Snapshotexistenz, Checksummen- oder Strukturprüfung. Dauerhaft bestätigter Backendabschluss, Archivkopie, Repository-Contentcheck und praktischer isolierter Restore bleiben **getrennte** Evidenzarten. Unbekannter Zustand muss unbekannt bleiben.
6. Keine Schlüssel, Tokens, Passwörter, Klartext-Backupdaten, sensible Pfade, Hostnamen, Bucketnamen, Fremdtool-Fehlertexte oder persönliche IDs in exportierter Telemetrie. Opake Job-/Trace-/Request-IDs sind als bereinigte Log-/Tracefelder möglich, **niemals** ungebundene Metriklabels oder Loki-Indexlabels. Audit/Witness getrennt lassen.
7. Aktivierter Monitoringexport muss an den 512-MiB-Kerndienst-/CPU-Leerlaufzielen gemessen werden; Node Exporter hat zusätzliches 64-MiB-RSS-Qualifikationsziel. Sleep-/Wake-Vertrag, Offline-USB und RPO dürfen nicht durch falsche Silence-/Grünzustände aufgehoben werden.
8. Für echte Host-/Netz-/Cloud-/Produktionsaktionen nur ausdrückliche freigegebene Testressourcen. Rocky10-Checkout 192.168.1.119 und isolierte Labor-VM 192.168.1.173 strikt getrennt. Der dokumentierte SSH-Zugangsblocker zur VM wird nicht durch Credentialraten oder abgeschaltete Hostkeyprüfung umgangen.

## Schnittstellen und Dateiverantwortung (vor der Umsetzung gegen Code abgleichen)

| Bereich | Maßgebliche vorhandene Quelle | Vorgesehene Arbeit |
| --- | --- | --- |
| Zustands-/Fachmetrik | internal/monitoring und docs/development/monitoring-contract.md | Vorhandene Snapshot-Schnittstelle weiterverwenden; reale bestätigte Source aus gemeinsamen Store-/Runnerowners, kein direkter Scrape-Datenbankquery. |
| Controller und mTLS | internal/server, bestehende Identitäts-/Scrapergrenzen | Expositions-/Laufzeitnachweise, aktuelle Identität/Rotation/Widerruf, keine neuen offenen Adminrouten. |
| Job-/Enginepfad | internal/jobs, state, native Runner/Agentadapter | Diagnostische Events an gesicherten Lebenszykluspunkten; Abschluss nur bei vorhandenen dauerhaften Belegen. |
| Bereinigte Diagnostik | Bestehende Go-Ausgaben und Audit-/Witness-Verträge | Möglichst kleine gemeinsame Go-Ereigniskonvention; neues internal/observability nur nach Duplikatprüfung, keine Übernahme des Auditledgers. |
| Externe Integration | deploy/monitoring/lab und bisherige lokale ignored Configs | Allgemeingültige versionierte Rule-/Dashboard-/OTLP-Beispiele; standortbezogene Adressen, Secrets und Schlüssel bleiben unversioniert. |
| Abnahme | docs/development und Issue #62 | Tatsächliche, bereinigte RED→GREEN-, promtool-, echte Scrape-/Ausfall-/Restorebelege, Testumgebung und offene Gates. |

## Task 0 – Baseline, Architekturreview und Dateninventar

**Priorität:** zuerst; reine Analyse/Planung.  
**Produces:** freigegebene Instrumentierungs-/Exportgrenzen; kein neuer Dienst.

- [ ] Aktuellen Stand und Tests in internal/monitoring, internen HTTP-Lesern, Job-/Agent-/Runner-/Auditpfaden per rg prüfen; keine vorhandene Funktion als „fehlend“ neu aufbauen.
- [ ] REQ-MON-001–005 und SEC-001/004/008/011/012/019/022/023 mit konkreten Feldern, Datenflüssen, Rollen und Restorefolgen verknüpfen.
- [ ] Architekturvorschlag durch unabhängigen Sicherheitsreview führen; Logweiterleitungsvariante, OTel-Receiver-TLS, Datenminimierung, Speicher- und Aufbewahrungsfristen als Entscheidungspunkte dokumentieren.
- [ ] Beobachtungsereignisse tabellieren: admission, claim, agent_poll, runner_start, native_exit, commit_confirmed, reconciliation_unknown, archive_confirmed, repository_content_check, restore_readback, wake_resume.
- [ ] Dokumentieren, welche existierenden Produkt-/Betriebszustände tatsächlich gemessen, nur modelliert oder unbekannt sind. Keine Testresultate erfinden.

**Abnahme:** Review hat keine offene wesentliche Datenschutz-/Rechte-/Rückfallfrage für den nächsten implementierten Teil; sonst Status vorgeschlagen lassen.

## Task 1 – Strukturierte und bereinigte Logs

**Priorität:** früh, aber nicht vor den sicherheitsrelevanten Ownern.  
**Consumes:** bereits bestätigte Zustandsübergänge; bestehender Auditvertrag.  
**Produces:** diagnostischer Ereignisvertrag, lokaler Betrieb ohne externes Logbackend.

- [ ] RED-Tests für Ereignisstruktur, Zeit/Komponente/Severity/Reason-Code, stabile correlation_id, Abbruch- und Unknownzustände und verbotene Secret-/PII-/Pfadmarker.
- [ ] Kleinen Go-slog-/JSON-Vertrag an gemeinsamen Übergängen implementieren. Restic-/REST-Fehler aus begrenzten Typ-/Reasoncodes statt unverändertem stderr exportieren. Kontrollierte Zeichen-/Größenlimits.
- [ ] Lokale journald-Rotation, Berechtigungen, Speicherdruck und Ausfall modellieren und unter qualifiziertem Rocky-Profil prüfen; Audit/Witness unabhängig lassen.
- [ ] Optionalen externen Loki-Pfad **nicht** blind als neuen Dienst installieren: Transport (z. B. abgesicherter OTLP-Export oder explizit qualifizierte native Journalweiterleitung), mTLS, Backpressure, Queue-Limit, Ressourcen und Sanitization zunächst testen.
- [ ] Negativtests: kompromittierter Quellagent sendet manipulierten Text, Sonderzeichen, Log-Injection, Hostname/Pfad/Tokenmarker, Timeout am Collector, volles Journal und Neustart.

**Abnahme:** ein synthetischer Backupfehler ist lokal über eindeutige korrelierbare Ereignisse erklärbar; externe Nichterreichbarkeit blockiert keine Sicherung. Kein Geheimnis im Export/Supportbericht, Audit-/Backupsemantik unverändert.

## Task 2 – Bereits bestehende reale Fachmetriken anbinden (AP17-v1-Kern)

**Priorität:** M1 im bestehenden #62; echte Datenpfade aus AP04/AP08 (abgenommen) und AP05/#52 nötig.  
**Consumes:** persistente gemeinsame Job-/Archiv-/Restorezustände.  
**Produces:** unverfälschter read-only Go-Snapshot für vorhandenen Handler.

- [ ] Für jede der 13 bestehenden Gaugefamilien maßgebliche Quelle, bestätigten Commit-/Recoveryzeitpunkt, Neustartsynchronisation und unknown/never/invalid Semantik identifizieren.
- [ ] Tests zunächst RED für neu gestarteten Controller, verzögerten Archivabschluss, partiellen nativen Snapshot, unerreichten Agenten, ausgebliebenen Restore, veralteten Beobachtungszeitpunkt und entferntes Objekt.
- [ ] Keine ad hoc Abfragen oder Backendaktionen im Handler; konsistente begrenzte Kopie im gemeinsamen Owner veröffentlichen, erst nach bestätigtem Abgleich.
- [ ] Getrennt prüfen: lokale Sicherung, unabhängige Kopie, verfügbarer Recovery Point aus **Quellkonsistenzzeit** und praktischer isolierter Restore; kein RPO aus späterer Kopierzeit.
- [ ] Serienbudget bei Worst-Case-Objektanzahl rechnen und testen; neue Histogramme/Counter/Labels erst nach eigenem kleinen Vertragsreview. Keine Job-ID-Labels.
- [ ] mTLS-/Managementlistener und Node-Exporter-Scrape mit korrekt autorisiertem externen Prometheus unter realer qualifizierter Umgebung nachweisen. 30-/60-s-Scrape, 5-s-Grenzen, CPU/RSS/IO messen.

**Abnahme:** reale Fachwerte stimmen mit persistiertem Zustand und unabhängigem Prüfnachweis überein; fehlende und stale Zustände werden nicht grün; Node Exporter bleibt bei Controllerabsturz verfügbar; Backup läuft bei Prometheus-Ausfall.

## Task 3 – Externe Prometheus-Regeln und Alertmanager (AP17-v1-Kern)

**Priorität:** nach realem Task 2; operative Priorität vor umfangreichem Tracing.  
**Consumes:** echte Host-/Fachmetriken und Datenfrische.  
**Produces:** versionierte generische Regeldateien, promtool-Testfälle und optionale externe Dashboards.

- [ ] Generische Regeln für up==0 **und** absent target, Snapshotvalidität/-frische, „nie erfolgreich“, RPO, Archivpending/Frist, überfällige Content-/Restoreprüfung, Agentstatus, md-RAID, Root-/Poolreserve und Bonding definieren.
- [ ] Offline-USB und ausdrücklich qualifizierten Suspend/Wake mit verbindlichem Zeitfenster berücksichtigen; geplantes Offline allein beseitigt keine echte RPO-Verletzung.
- [ ] PromQL-Beispiele mit promtool-Testfällen zuerst RED: Erfolg→Fehler→Genesung, fehlende Serie, Nullzeit, fehlerhafte Quelle, Ziel entfernt, Collector-Lücke, veralteter Snapshot, geplantes Schlafende ohne Wake.
- [ ] Versionierte Rule-/Dashboard-Dateien unter deploy/monitoring/ hinzufügen; echte Managementadressen, Zugangsdaten, Zertifikate und Benutzerempfänger bleiben lokal außerhalb des Repositories.
- [ ] Alertmanager-Meldefluss, Gruppierung, Eskalation und Wiederholung am isolierten Testempfänger nachweisen; keine ungefragte Benachrichtigung an reale Kontakte.
- [ ] Echte Alarm-Auslösung und -Aufhebung am getrennten Labor-/Monitoringprofil mit Zeitstempeln und Zielidentität dokumentieren. Prometheus-Reload und reale Zertifikatsbereitstellung nicht einfach als erledigt annehmen.

**Abnahme:** kein falsches Grün bei fehlender Messung; mindestens alle im Issue #62 verlangten Alarme mit echten/laborisierten Fällen ausgelöst und beendet; Monitoringausfall blockiert keinen Backendabschluss/Restore.

## Task 4 – OpenTelemetry-Traces und Korrelation (optionale Folgephase)

**Zeitpunkt:** wenn die echte Agent→Controller→Runner→Backendkette existiert und Task 1/2 stabil sind. Kein vorgezogenes v1-Gate.

- [ ] OTel-Go-API/SDK- und OTLP-Versionen und Memory-/Batchverhalten anhand aktueller Primärdokumentation qualifizieren und festpinnen; keine direkte ungesicherte Jaeger-/Tempo-Netzfreigabe.
- [ ] Spangrenzen mit tatsächlichen Go-Ownern definieren: schedule, admission, claim, agent_send/receive, runner, native process, backend reconcile, archive, restore verification. Restic bleibt Fremdprozess; nur der eigene Wrapper ist instrumentierbar.
- [ ] Trace-/Correlation-Kontext nur nach authentifizierter Gegenstelle und unter Scopeprüfung annehmen/propagieren. Keine ungeprüften Baggage-/Clientattribute und keine Authentizitätsbehauptung aus Trace-ID.
- [ ] Gebundene Sampling-/Puffer-/Transportgrenzen und Ausfall-/Restart-/Backpressure-Tests; Exportfehler dürfen keine Jobfristen, Locks, Claims oder Restores beeinflussen.
- [ ] Wahl zwischen **externem Jaeger oder Tempo** und optionaler Grafana-Verknüpfung begründen. Keine Trace-Datenbank als Appliance-Dienst. Lokale Diagnose bleibt auch ohne Tracebackend nutzbar.
- [ ] Korrelationstest mit synthetischem Job durch alle tatsächlich implementierten Prozessgrenzen: derselbe opake Vorgang in erlaubten Logfeldern und Spans; Metriken nur per Zeit/Fachdimension, ohne trace_id-Label.

**Abnahme:** technische Ursachenzeit eines Testfehlers sichtbar, keine Secrets/Hostdaten exportiert; fehlender OTLP-Empfänger führt nur zu begrenztem Telemetrieverlust, nicht zu Backupfehlern. Offene Fremdprozessanteile ausdrücklich benennen.

## Task 5 – Backup-spezifische SLIs, SLOs und Error Budgets (optionale Folgephase)

- [ ] SLI 1: Anteil der definierten Beobachtungsintervalle mit **frischem validem** Status und nachgewiesenem verfügbarem Recovery Point innerhalb der Policy-RPO. Unbekannte Daten gelten nicht als Erfolg.
- [ ] SLIs getrennt für termingerecht **bestätigte** Backups, fristgerecht vollständige Archive und bestandene **isolierte** Restoreproben festlegen; Strukturcheck niemals als Restore zählen.
- [ ] Messfenster, Wartung, ausgeschaltete Appliance, verpasste Wakefristen und Offline-USB-Zustände explizit spezifizieren, bevor ein Monatswert berechnet wird.
- [ ] Baseline-Messung vor quantitativer SLO-Zielwahl durchführen; 99,9 % aus dem Video weder ungeprüft übernehmen noch als SLA darstellen.
- [ ] Grafana-Dashboard/Recordingrules, Error-Budget-Berechnung und Grenzfalltests; fehlende Daten und Neustarts dürfen das Ergebnis nicht künstlich verbessern. Optionaler SLO-Alarm nur mit freigegebenem Alarmweg.

**Abnahme:** alle SLI-Werte auf konkrete persistente oder unabhängige Restorebelege rückführbar. Kein SLA-Versprechen ohne explizite vertragliche Entscheidung.

## Task 6 – Kardinalität, Ressourcen, Sicherheit und Betriebsrückfall

**Querschnitt bei jedem vorherigen Task; finale Systemqualifikation vor Freigabe.**

- [ ] Per Familienliste Worst-Case-Serie berechnen, Histogrammbuckets berücksichtigen; alle neuen Messungen innerhalb der freigegebenen 20.000 eigenen Serien. Keine dynamischen Metriknamen, keine unbounded IDs als Labels.
- [ ] Loki-Indexlabels niedrig-kardinal; event_id/job_id/trace_id ausschließlich als bereinigte Detailfelder/strukturierte Metadaten, mit Retentions-/Index-/Querygrenzen.
- [ ] CPU, RSS, IO, Journal-/Queuevolumen und zusätzliche Wakeups im Leerlauf und unter Backup-/Restorelast messen; kein unbegrenzter OOM-/Retrypfad.
- [ ] Negativ: falsches/abgelaufenes/widerrufenes Scraperzertifikat, fremde Agentenidentität, kompromittierter Collector, ausgehender TLS-Fehler, veralteter Snapshot, Großlast und geplanter Schlaf.
- [ ] Alle externen Komponenten abschalten: Backup, Archiv, Restore und Wiederherstellung des Controllers bleiben möglich; keine fremde Cloud-/Dashboard-Pflicht.
- [ ] Rückfallprobe: Export/Tracing vollständig deaktivieren, bestehende Backup-/Metrik-/Auditpfade unverändert. Keine unfreigegebene Migration, keine Geheimnisse in diagnostischen Artefakten.

**Abnahme:** dokumentierte Positiv-, Negativ-, Unterbrechungs- und Wiederanlaufmatrix sowie unabhängige Sicherheitsprüfung; offene Punkte bleiben offene Gates.

## Task 7 – Nachweise, GitHub-Integration und Übergabe

- [ ] Jeder Codeabschnitt referenziert #62 oder gesondertes Folgeissue, relevante REQ-/SEC-IDs und die aktuelle Architekturentscheidung.
- [ ] Für Code: gofmt, go vet ./..., go test ./..., Race/Negativ-/Abbruchtests; externe Regeln: promtool check rules und promtool test rules. Nur tatsächlich ausgeführte Ergebnisse mit Version, Host und UTC-Zeit dokumentieren.
- [ ] Für End-to-End-Nachweise die korrekte Rocky-Maschine und den realen externen Scraper benennen. Dokumentierte SSH-Zugangslücke zu 192.168.1.173 nicht als bestanden übergehen.
- [ ] CI-Status getrennt erfassen; ein vor Ausführung abgewiesener GitHub-Workflow (Abrechnungs-/Limitproblem) ist **kein** bestandener CI-Gate. Keine Änderung an Billing oder Repoöffentlichkeit aus diesem Plan.
- [ ] Betriebsdokumentation: Zertifikatsrotation/Widerruf, minimaler Zugriff auf Dashboards/Logs, Datenaufbewahrung, Backpressure, Recovery ohne Monitoring und Abschaltung der optionalen Integrationen.
- [ ] Issue #62 und Roadmap #71 nach echten Teilnachweisen aktualisieren; #62 erst nach vollständiger **v1-Kernabnahme** schließen. Optionale Trace-/SLO-Arbeit bei Bedarf als eigenes Folgeissue offen führen.

## Prüfreihenfolge und Stopbedingungen

1. REQ-/SEC-Vertrag und Architekturentscheidung → Redaction-/Semantiktests.
2. Go-Unit-/Race-/Host-/PromQL-Test → isolierter echter Backup-/Archiv-/Restoreversuch.
3. Falsche Identität, Ausfall von Monitorserver/Collector, stale/absent, Queue/CPU/Schlafmodus.
4. Unabhängige Sicherheitsprüfung und reale Freigabe aller betroffenen Kombinationen.

**Stopbedingungen:** unklare Secret-/Scope-/RPO-/Commitsemantik, falsches Grün, Telemetrie beeinflusst Job-/Restorepfad, unbounded Ressourcen, unautorisierte neue Netz-/Hostrechte oder ungeklärte Recoveryfolgen. In diesen Fällen nicht die Sicherheit abschwächen; betroffenen Teil im Issue offen lassen.

## Quellen und Anschluss

- [REQ-MON-001–005](../../requirements/software-requirements.md), [Sicherheit](../../security/security-requirements.md), [Metrikvertrag](../../development/monitoring-contract.md), [aktuelle v1-Lücken](../../development/2026-10-29-release1-status.md)
- [AP17/#62](https://github.com/Skrockle/Ur-BackupOS/issues/62), [Roadmap/#71](https://github.com/Skrockle/Ur-BackupOS/issues/71)
- [Prometheus Naming/Labels](https://prometheus.io/docs/practices/naming/), [Alertmanager](https://prometheus.io/docs/alerting/latest/overview/)
- [OpenTelemetry Go](https://opentelemetry.io/docs/languages/go/), [Grafana Loki OTLP](https://grafana.com/docs/loki/latest/send-data/otel/), [Grafana Tempo](https://grafana.com/docs/tempo/latest/), [Jaeger](https://www.jaegertracing.io/docs/2.dev/)

**Tatsächlicher Stand nach Anlegen dieses Dokuments:** Planung und Dokumentenabgleich. Kein neuer Log-/OTel-Dienst, keine Prometheus-/Loki-/Grafana-Konfiguration, keine Änderung an Backupengine, Datenpool, UI oder Cloud, keine Tests auf dem Host, keine CI-/Produktfreigabe.
