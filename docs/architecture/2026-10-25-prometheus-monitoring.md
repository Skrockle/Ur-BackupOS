# Prometheus-Monitoring und Exporter

Stand: 25. Oktober 2026. Status: Architektur festgelegt für die Umsetzung; Laufzeit-, Sicherheits- und Ressourcenabnahmen stehen aus. Auftrag: System mit Prometheus/Node Exporter überwachen. Verantwortlich für Umsetzung und Nachweise ist das Projekt; es wird keine bereits durchgeführte unabhängige Sicherheitsprüfung behauptet.

Bezug: A02/A07/A10/A12/A13/A17/A18, T03/T10/T11/T12/T14/T17, REQ-MON-001–REQ-MON-005, SEC-001/SEC-004/SEC-006/SEC-008/SEC-011/SEC-018/SEC-022. [Gesamtkonzept](../superpowers/specs/2026-10-25-ur-backupos-technical-concept.md), [Anforderungen](../requirements/software-requirements.md), [Sicherheit](../security/security-requirements.md).

## Entscheidung und Alternativen

1. **Gewählt:** unveränderter offizieller `node_exporter` als nativer, eigenständiger systemd-Dienst auf Rocky für Hostmetriken; eigener Go-Metrikvertrag und später ein separater read-only HTTPS-Monitoringlistener im Controller für Backupzustände. Node Exporter bleibt bei einem Controllerausfall unabhängig erreichbar.
2. Nur Node Exporter mit Textfile-Collector: für einzelne maschinenbezogene Zusatzwerte geeignet, aber persistente Dateiaktualisierung, veraltete Werte und vermischte Host-/Backupzustände müssten zusätzlich beherrscht werden. Kein primärer Produktmetrikpfad.
3. Eigener vollständiger Hostexporter oder lokaler Prometheus-/Grafana-Stack: zusätzliche Pflege bzw. Dauerlast; für die gestellte Exporteranforderung nicht erforderlich.

Es wird kein Exporter „für den Node Exporter“ benötigt. Prometheus fragt Node Exporter und unseren Metrikendpunkt als getrennte Targets ab. Der offizielle Node Exporter liefert Hardware-/Betriebssystemmetriken und ist in Go geschrieben. Eigene Fachmetriken verwenden die offizielle Go-Clientbibliothek, keine selbst geschriebene Textformatserialisierung. [Node Exporter](https://github.com/prometheus/node_exporter), [Go-Client](https://github.com/prometheus/client_golang).

Prometheus, Alertmanager und optional Grafana werden zunächst außerhalb der Appliance betrieben. Wir liefern Scrape-/Alertregeln und später ein versioniertes Dashboard; die gemeinsame Produkt-UI zeigt Einrichtung, Erreichbarkeit und grundlegende Zustände weiterhin selbst. Backups funktionieren ohne erreichbaren Monitoringserver. Auf Quellclients ist kein weiterer Hostexporter zwingend; Mac-/Windows-/Unraid-Agenten melden später ihre vorhandenen Fachzustände an den Controller. Ein Hostexporter pro Client benötigt eine separate Plattformqualifikation.

## Datenpfade, Dienste und Rechte

| Pfad | Festlegung |
| --- | --- |
| Hostmetriken | Nativer `node_exporter`, eigener unprivilegierter Systembenutzer, getrennt vom Controller und ohne Zugriff auf Vault, Schlüssel oder Repositoryinhalte. |
| Backupmetriken | Go-Paket liest einen begrenzten konsistenten Snapshot des bereits bekannten Zustands. Später veröffentlicht der Controller denselben fachlichen Stand wie die UI. |
| Abfrage | Prometheus → mTLS → konfigurierter Managementlistener → ausschließlich Metriken. Keine Backup-, Restore-, Lösch-, Shell- oder Probeoperation über einen Scrape. |
| Netzfreigabe | Node-Port 9100 und Produktmetrikport 9443 sind Planungswerte. Explizite Managementadresse und Firewallfreigabe nur für konfigurierte Scraper; initial ausschließlich Loopback. Keine ungeprüfte Bindung an alle Interfaces. |
| Identität | Separate Monitoring-CA bzw. separat erzwungene Scraperidentität; Agent-/Operatorzertifikate erhalten dadurch keinen Metrikzugang. Normale Websitzungen öffnen den Monitoringlistener nicht. |

Der Node Exporter verwendet seine native Webkonfiguration mit Clientzertifikatsprüfung; vorgesehen ist `RequireAndVerifyClientCert` gegen die Monitoring-CA. Das Upstream-Webkonfigurationsformat wird derzeit als experimentell bezeichnet: exakte Paket-/Toolkitversion und Verhalten sind vor Freigabe zu testen und im Release zu fixieren. Das ist keine vorweggenommene Produktionsfreigabe. Falls dieser Weg die Abnahme nicht besteht, bleibt die externe Freigabe aus, bis eine erneut sicherheitsbewertete Lösung vorliegt. [Exporter Toolkit](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md).

Der eigene Monitoringlistener erhält keine Adminrouten, keine Debug-/pprof-Endpunkte und keinen frei wählbaren Zielparameter. TLS-/Clientidentitätsprüfung gilt auch bei Loopbacktests; fehlende Zertifikate öffnen keinen HTTP-Ersatzport. Konfiguration und Zertifikatsrechte werden vom gemeinsamen Produktrelease verwaltet.

## Hostumfang und Ressourcen

Erste Collector-Allowlist: `cpu`, `meminfo`, `loadavg`, `diskstats`, `filesystem`, `netdev`, `netclass`, `bonding`, `mdadm`, `xfs`, `pressure`, `time`, `stat`, `uname`. Konkrete Verfügbarkeit, Namen und Minimalrechte werden gegen die gewählte Node-Exporter-/Rocky-Version qualifiziert. Kein pauschales Aktivieren aller optionalen Collector, DMI-/Umgebungs-/Prozessdetails oder des Textfile-Collectors. Dateisystem-/Gerätefilter schließen irrelevante dynamische Mounts und sensible Pfade aus.

Linux-md-Zustand und Bondmitglieder sind damit prüfbar. SMART, einzelne Laufwerksfehlerprognosen, LUKS-Schlüsselzustand und Thin-Pool-Reserven werden nicht aus beliebigen Node-Metriken erfunden. Dafür sind später begrenzte qualifizierte Inventar-/Hostadapterwerte nötig. Node Exporter erhält dafür nicht pauschal Rootrechte und führt keine eigenen Plattenscans oder Aufweckzyklen pro Scrape aus. [Collectorübersicht](https://github.com/prometheus/node_exporter#collectors).

Startwerte zur Qualifikation: Hostscrape alle 30 Sekunden, Produktmetriken alle 60 Sekunden, Timeout 5 Sekunden. Der eigene Handler verarbeitet höchstens zwei gleichzeitige Abfragen und höchstens 20.000 aktive eigene Zeitreihen; maximal 256 Policies, 256 Ziele und 1.024 konfigurierte Policy-Ziel-Zuordnungen. Überschreitung blockiert eine entsprechende Konfiguration, nicht still nur die Sichtbarkeit. Im lokalen Metrikvertrag wird ein zu großer Snapshot vollständig abgewiesen, nicht abgeschnitten. Node-Collectorumfang und Scrapegröße erhalten separate Messgrenzen in der Laufzeitabnahme.

Node Exporter zählt zum bestehenden 512-MiB-Leerlaufbudget der Kerndienste. Zusätzliches Qualifikationsziel: höchstens 64 MiB RSS für den Hostexporter, sofern der gemessene Collectorumfang dies bestätigt. Die CPU-Gesamtvorgabe unter 1 % eines Kerns über zehn Minuten wird mit den vorgesehenen Scrapes und ohne UI-Sitzung geprüft. Keine harte OOM-Grenze allein aus einem Leerlaufziel ableiten. Scrapes starten keine Repositoryprüfung, Cloudabfrage, Dateisystemvollsuche oder SQLite-Schreibtransaktion.

## Fachmetrikvertrag

Eigener Namensraum `urbackupos_`, Sekunden/Bytes als Basiseinheiten und Zeitstempel als Gaugewerte. Kein expliziter Prometheus-Sampletimestamp. Stabile und begrenzte Labels: `policy_id`, `target_id`, `kind` aus fester Enumeration. IDs sind interne nicht sprechende Objektkennungen. Keine Dateipfade, Hostnamen von Quellen, Bucketnamen, URLs, Benutzernamen, Snapshot-/Job-IDs, Fehlermeldungen oder Schlüssel in Labels. Die konfigurierten Objekte begrenzen die Kardinalität; pro Job entstehen keine neuen Serien.

| Familie | Semantik |
| --- | --- |
| `urbackupos_metrics_snapshot_timestamp_seconds` | Zeitpunkt der letzten erfolgreichen Aktualisierung des fachlichen Snapshots; Scrape allein erneuert ihn nicht. |
| `urbackupos_metrics_snapshot_valid` | 1 nur für erfolgreich geladenen konsistenten Zustand, sonst 0. Bei ungültigem Snapshot keine weiteren Fachmetriken exportieren. |
| `urbackupos_backup_last_success_timestamp_seconds{policy_id}` | Zeitpunkt des letzten dauerhaft bestätigten lokalen Backendabschlusses; niemals bloßer Jobstart. |
| `urbackupos_archive_last_success_timestamp_seconds{policy_id,target_id}` | Letzter bestätigter Abschluss einer externen Kopie; kein Beweis für aktuelle Vollständigkeit aller benötigten Kopien. |
| `urbackupos_recovery_point_timestamp_seconds{policy_id,target_id}` | Quell-Konsistenzzeitpunkt des neuesten dort vollständig verfügbaren Wiederherstellungspunkts. RPO wird hieraus berechnet, nicht aus der späteren Kopierzeit. |
| `urbackupos_rpo_target_seconds{policy_id,target_id}` | Konfiguriertes Alterlimit für den nutzbaren Punkt an diesem Ziel. |
| `urbackupos_archive_pending_points{policy_id,target_id}` | Anzahl benötigter noch nicht vollständig bestätigter Zielpunkte. |
| `urbackupos_archive_oldest_pending_timestamp_seconds{policy_id,target_id}` | Quellzeit des ältesten noch zu kopierenden Punktes, 0 bei keiner offenen Kopie. |
| `urbackupos_restore_test_last_success_timestamp_seconds{policy_id,target_id}` | Letzter tatsächlich bestandener isolierter Restoretest, nicht letzte Strukturprüfung. |
| `urbackupos_repository_check_last_success_timestamp_seconds{target_id,kind}` | Getrennte bestätigte Prüfungen für `structure` oder `content`. |
| `urbackupos_agent_last_seen_timestamp_seconds{policy_id}` | Letzte authentifizierte Statusmeldung des zugeordneten Quellagenten. |
| `urbackupos_jobs_running` / `urbackupos_jobs_failed` | Aktuelle fachlich bekannte Anzahl laufender bzw. seit letztem Erfolg ungelöster fehlgeschlagener Aufträge, als Gauges ohne Joblabel. |

Ein konfigurierter, gültig abgeglichener Bereich ohne bisherigen Erfolg exportiert 0 und löst die passende „noch nie erfolgreich“-Regel aus. Ein unbekannter oder ungültiger Zustand wird nicht durch einen Null-Erfolg oder einen alten grünen Punkt ersetzt. Nicht konfigurierte Policy-Ziel-Kombinationen erzeugen keine Serien. Entfernte Objekte verschwinden im nächsten gültigen Snapshot. Neu bestätigte Zielpunkte müssen ihre vollständigen Abhängigkeiten besitzen, bevor der Recoveryzeitpunkt voranschreitet.

Durchsatz-/Bytefamilien folgen mit den echten Adaptern; logische Bytes, tatsächliche Quellreads, Netzbytes und zusätzliche Repositorybelegung bleiben getrennt und werden nur bei messbarer Backendquelle angeboten. Keine synthetischen Einsparungswerte. Zeitstempel- und Labelregeln folgen den [Prometheus-Instrumentierungsempfehlungen](https://prometheus.io/docs/practices/instrumentation/).

## Alarmierung und fehlende Daten

Erstes versioniertes Regelpaket: Target nicht erreichbar (`up == 0`), fehlendes erwartetes Target, ungültiger/veralteter Produktsnapshot, noch nie erfolgreich, RPO überschritten, offenes Archiv zu alt, Restore-/Inhaltsprüfung überfällig, Agent offline, RAID degradiert, Dateisystemreserve gefährdet sowie Bondlink ausgefallen. Schwellwerte kommen aus freigegebenen Policies bzw. expliziter Hostkonfiguration; Offline-USB erhält eigene Anwesenheits-/Rotationsfristen und wird nicht bei jeder geplanten Offlinephase als Ausfall gewertet.

Die Regeln prüfen auch fehlende Serien und den Zustand ihrer Datenquelle. Ein eingefrorener alter Snapshot darf nicht dauerhaft grün bleiben. Beispielscrapes, Recording-/Alertregeln und PromQL-Tests werden mit `promtool` der gewählten Prometheus-Version geprüft. Benachrichtigungswege werden konfiguriert, aber in Entwicklung nicht ohne gesonderten Auftrag an reale Empfänger getestet.

## Sicherheitsbewertung

Schutzgüter sind Betriebsverfügbarkeit und vertrauliche Infrastruktur-/Backupmetadaten; Repositorydaten und Secrets gehören nicht in die Monitoringdomäne. Angreifer sind unberechtigte Scraper, kompromittierte Clients/Operatoren, manipulierte Collector-/Updatekonfiguration und Abfragen zur Ressourcenerschöpfung.

Gegenmaßnahmen: mTLS mit getrennter Monitoringidentität, explizite Listenadresse/Firewall, unprivilegierter Hostexporter, read-only begrenzte Sammlung, begrenzte Label-/Objektmengen, verifizierte Releaseartefakte und Negativtests. Ein kompromittierter Monitoringserver sieht weiter freigegebene Infrastrukturinformationen und kann Abfragen senden; Verbindungs-/Zeitlimits und enge Collectorauswahl begrenzen diesen Restschaden. Monitoringzugang verleiht keine Backup-/Lösch-/Schlüsselrechte.

Monitoringzustände können nach einer Kompromittierung der Appliance gefälscht werden; sie ersetzen keinen unabhängigen Restore. Metrikausfall darf Backup/Restore nicht blockieren. Es gibt keine Migration von Backupformaten oder Schlüsseln; Rückfall ist die sichere Deaktivierung des externen Monitoringzugangs bei weiterlaufendem Backupbetrieb mit sichtbarer Monitoringstörung. Zertifikatswechsel/-widerruf, Controllerausfall, Last und Paketrollback müssen vor Freigabe real getestet werden.

## Umsetzung und Freigabe

- M0mon-a: [lokaler Go-Metrikvertrag](../superpowers/plans/2026-10-25-m0mon-a-metrics-contract.md), vollständig mit synthetischen Snapshots prüfbar.
- M0b: nativer Node Exporter auf isoliertem Rocky-Testhost, mTLS-/Firewall-/Collector-/Lastnachweis gemeinsam mit Leerlauftests. Kein PBS-Dienst im v1-Umfang.
- M1: persistente echte Job-/Archiv-/Prüfzustände anbinden, getrennten mTLS-Monitoringlistener integrieren, Prometheus-Regeln Ende zu Ende prüfen. Keine Abnahme mit ausschließlich Testfixtures.
- M2: neue Quell-/Zieladapter erweitern denselben Vertrag; S3-, LACP- und Unraid-Metriken jeweils real qualifizieren. Optionales Grafana-Dashboard bleibt externer Betrachter, kein zweites Produktverwaltungs-UI.

T17 besteht erst nach echten Scrapes, korrekter Alarmierung bei fehlenden/veralteten Daten, verweigertem Fremdzugriff, eingehaltenen Lastgrenzen und weiter funktionierendem Backup/Restore bei Monitoringausfall. Inzwischen sind der begrenzte [M0b-Bootstrap](../superpowers/plans/2026-10-25-m0b-bootstrap-progress.md), lokale Host-mTLS-Prüfungen und synthetische Hostalarmtests nachgewiesen. Fachmetrikimplementierung, externer Prometheus-Scrape und vollständige T17-Abnahme sind weiterhin offen.
