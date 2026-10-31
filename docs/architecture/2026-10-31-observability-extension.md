# Architekturvorschlag: strukturierte Logs, Traces und SLI/SLO für Ur-BackupOS

Stand: 31. Oktober 2026 · Status: **vorgeschlagen, nicht angenommen und nicht implementiert** · Bezug: [AP17/#27](https://github.com/Skrockle/Ur-BackupOS/issues/27)

## Kontext und bisherige Entscheidung

Ur-BackupOS nutzt ein gemeinsames Go-Modul, den vorhandenen internen Prometheus-Snapshotvertrag, einen unabhängigen offiziellen Node Exporter und externen Prometheus/Alertmanager sowie optional Grafana. Die bestehenden Entscheidungen in [Prometheus-Monitoring](2026-10-25-prometheus-monitoring.md), [Security](../security/security-requirements.md) und [Sprachpolitik](2026-10-25-language-policy.md) bleiben maßgeblich.

**Aktuelle Nutzerfestlegung:** Loki, Prometheus und Grafana laufen extern, nicht innerhalb der Appliance. Dies gilt auch bei lokaler Installation auf anderer Infrastruktur (z. B. Unraid). Der Reel-Inhalt „7 Levels of Observability“ dient als Ideengeber, nicht als Standard oder automatische Produktanforderung.

Ziel dieses Vorschlags ist, zu den vorhandenen Host-/Fachmetriken nachvollziehbare, sicher bereinigte Ereignisse und bei Bedarf Traces hinzuzufügen. Alarmierung und Recovery-SLIs verwenden bestätigte Fachzustände. Kardinalität ist von Anfang an eine Querschnittsgrenze. Keine neue, für Backup/Restore erforderliche Monitoringabhängigkeit schaffen.

Betroffene Anforderungen: **A02/A10/A12/A13/A16/A17/A18, T03/T10/T12/T14/T17, REQ-MON-001–005, REQ-ARCH-002, SEC-001/004/006/008/011/012/018/019/020/021/022/023**. Die endgültigen Bezüge werden vor Implementierung gegen den aktuellen Katalog abgeglichen.

## Abgewogene Optionen

| Variante | Bewertung |
| --- | --- |
| A. Ausschließlich bestehende Metriken und lokale Einzeldiagnose | Geringster Aufwand, aber bei einem verteilten Agent-/Runner-Fehler ohne konsistente Ereigniskette nur begrenzte Ursachenanalyse. |
| **B. Bestehenden Go-Kern inkrementell um strukturierte Logs und optionales OTel-Tracing ergänzen; Speicher/Visualisierung extern** | **Für Planung bevorzugt.** Nutzt bestehende Go-/mTLS-/Auditgrenzen, hält externe Backends austauschbar und erzeugt keine Pflichtlaufzeit auf der Appliance. |
| C. Loki, Prometheus, Grafana und Trace-Datenbank in der Appliance | Abgelehnt: widerspricht der Nutzerfestlegung, erhöht Schreiblast, Speicherbedarf und Stromverbrauch sowie die Ausfallkopplung. |
| D. Datadog/PagerDuty als verpflichtende SaaS-Dienste | Abgelehnt: Cloud-/Kosten-/Datenschutz- und Verfügbarkeitskopplung ohne Produktnotwendigkeit. Ein optionaler Alarmempfänger kann später gesondert qualifiziert werden. |

## Vorgesehene Komponenten und Datenflüsse

1. **Appliance:** Bestehender Go-Controller/Agenten/Launcher erzeugen strukturierte, begrenzte und vor Ausgabe bereinigte Diagnoseereignisse. Primärer lokaler Pfad bleibt journald, getrennt vom bestehenden sicherheitsrelevanten Audit/Witness-Vertrag.
2. **Bestehende Metriken:** Prometheus ruft weiterhin Node Exporter und den eigenen read-only Go-Endpunkt per Managementnetz und separater mTLS-Scraperidentität ab. Kein Scrape darf Jobs, Scans, Repositoryprüfungen oder SQLite-Schreiboperationen starten.
3. **Optionale externe Logs:** Eine **noch gesondert zu qualifizierende** ausgehende Weiterleitung über TLS/mTLS liefert erlaubte Ereignisse an einen externen Collector und von dort nach Loki. Die konkrete Transportwahl (Go-OTLP-Export oder native begrenzte Journalweiterleitung) bleibt offen, bis Rechte, Ressourcen und Fehlerrückfall nachgewiesen sind. Kein pauschal privilegierter Collector auf der Appliance.
4. **Optionale Traces:** OpenTelemetry-Go-Instrumentierung im gemeinsamen Go-Modul kann mit bounded queue, Sampling, Timeout und TLS/mTLS ausgehend an einen externen OTLP-Receiver senden. Jaeger oder Grafana Tempo sind **alternative** externe Tracespeicher; keine beiden Pflichtdienste. Der Controller/Agent erstellt eigene Spans um native restic-Aktionen, behauptet aber keine Instrumentierung innerhalb der Fremdengine.
5. **Korrelation:** Opake correlation_id/trace_id und Jobidentität werden in bereinigten Log-/Tracefeldern, nicht als Prometheuslabels oder Loki-Indexlabels verwendet. Metriken werden anhand erlaubter geringer Kardinalität und Zeitfenster zugeordnet. Übernahme fremder Trace-Header erteilt keine Identität oder Berechtigung; mTLS/Objektscope bleiben allein maßgeblich.
6. **Alarme und SLO:** Bestehender externer Prometheus/Alertmanager wertet RPO, Snapshotfrische, Archivfrist, Restore-/Inhaltsnachweise und Hostzustand aus. Grafana stellt dies bei Bedarf dar. SLI, SLO und SLA sind unterschiedliche Kategorien; das 99,9-Prozent-Webshopbeispiel im Reel wird nicht für die Backup-Appliance übernommen.

## Verpflichtende Sicherheitsbewertung

- **Schutzgüter:** Backup-/Archivdaten, Schlüssel/Secret-Vault, Job-/Policy-/Quellmetadaten, Auditbelege, verfügbare Recovery Points sowie die Wiederherstellbarkeit nach Applianceverlust.
- **Vertrauensgrenzen:** Quellagent (untrusted Eingabe) → authentifizierter Controller → native Engine/Helper, lokale Diagnose → optionaler externer Collector/Backend und externer Prometheus → read-only Endpunkte. Telemetrie ist kein neuer Job-/Secret-/Lösch-/Restorekanal.
- **Angreifer/Fehler:** manipulierte Logmeldungen und Fremdtool-Outputs, gefälschte Tracekontexte, kompromittierter Monitoringserver, Ausfall von DNS/Collector/TLS, überfüllte Queues, Speicherdruck, überhöhte Labels, verratene Metadaten, falsche Uhr und geplante Ruhezeiten.
- **Rechte/Secrets:** Nur erlaubte Ereignistypen/-felder nach Redaction. Keine Schlüssel, Tokens, Klartextpasswörter, Pfade, Host-/Bucketnamen, untrusted Fehltexte oder Backupinhalte als frei weitergegebene Felder. Getrennter Monitoringprincipal, eng begrenzter Netzweg, ausgehender Export ohne neu geöffneten universellen Eingangsport. Kein Rootzugang für Exportzwecke.
- **Integrität und Datenbestand:** Ein Log-, Metric- oder Trace-Ereignis bestätigt niemals einen Backendcommit oder Restore. Nur bestehende persistente, authentifizierte Fachbelege entscheiden. Scraper/Exporter bleiben ohne Änderungsrecht. Audit-Witness behält seine getrennten Zuständigkeiten und darf durch Loki nicht ersetzt werden.
- **Ressourcen:** Bestehende Grenzen 256 Policies / 256 Ziele / 1.024 Paare, höchstens 20.000 aktive eigene Metrikserien und bestehendes 512-MiB-Leerlaufbudget sind zu respektieren. Telemetrie darf nicht unbegrenzt puffern, CPU-/Wake-up-Zyklen erhöhen oder Backups blockieren; optionale Zusatzlast gesondert messen. Keine Job-/Trace-/Nutzer-/Pfad-/Fehler-ID als Metriklabel.
- **Wiederherstellung:** Externe Observability-Daten sind keine Voraussetzung, einen Ersatzhost mit Recoverybundle und eigenständigen Archiven wiederherzustellen. Ausfall oder Abschalten sämtlicher externer Monitoringdienste beeinflusst keine freigegebenen Backup-/Restorepfade.
- **Restgefahren:** Ein berechtigter externer Collector kann erlaubte Diagnosemetadaten sehen; ein kompromittierter Controller könnte Telemetrie verfälschen. Externe Beobachtung ist deshalb kein unabhängiger Restore- oder Auditbeweis. Offene Transport-/Speicher-/Redaction-/Leistungsfreigabe hält die optionale Exportfunktion gesperrt.

## Nachweis, Integration und Rückfall

Vor einem produktiven Telemetrieexport sind erforderlich: Synthetic-Secret-Marker, untrusted Header/Outputs, PII-/Pfad-Redaction, Queue-/Timeout-/Samplinggrenzen, Angriff auf Metriklabels, mTLS/Widerruf, fehlende/unvollständige/alte Serien, Journalrotation und Hostaufwachen; echte Backend- und unabhängige Restore-Negativfälle bleiben eigene Produktgates. Zertifikate und Exportkonfigurationen dürfen weder ins Repository noch in Supportexporte.

**Rückfall:** optionale Log-/Trace-Weiterleitung deaktivieren; lokale begrenzte Diagnose und fachliche Backup-/Restorezustände bleiben verfügbar. Keine Schema-/Repositorymigration und keine Änderung der Backupformate allein für Telemetrie. Bei Backend-Ausfall keinerlei unendliche Retries oder Rückstau in Jobpfaden.

Umsetzung in [AP17-Observability-Teilplan](../superpowers/plans/2026-10-31-ap17-observability.md); vorgeschlagene externe Technologien vor Implementierung anhand offizieller Dokumentation und fixer Versionen qualifizieren: [Prometheus](https://prometheus.io/docs/practices/naming/), [OTel Go](https://opentelemetry.io/docs/languages/go/), [Loki](https://grafana.com/docs/loki/latest/send-data/otel/), [Tempo](https://grafana.com/docs/tempo/latest/), [Jaeger](https://www.jaegertracing.io/docs/2.dev/).

**Entscheidungsstatus:** Dieser Text ist zur Review vorgeschlagen. Neue Datenflüsse, Pakete und Laufzeitkomponenten sind bis zur Freigabe der Architektur und der zugehörigen Nachweise nicht implementiert oder produktiv aktiviert.
