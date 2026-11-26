# AP17: mTLS-Fachmetriken aus persistenten Jobzuständen

24. November 2026, Gitea #20, REQ-MON-001/002/003/005 und SEC-008/020/022. [Vertrag](../architecture/2026-11-24-monitoring-persisted-jobs.md). Keine Veröffentlichung eines vollständigen RPO-/Backup-, Archiv- oder Restore-Zeitmodells.

Der Controller mit provisioniertem State publiziert im Hintergrund genau die Zustände `queued`, `running`, `reconciling`, `succeeded` und `failed` aus der existierenden Jobdatenbank. Scrapes lesen den arbeitsspeicherbasierten Snapshot wie zuvor. Nur der vorhandene mTLS-Metrics-Principal darf lesen. Ausgegeben werden `urbackupos_job_state_count{state=…}`, `urbackupos_jobs_snapshot_valid` und `urbackupos_jobs_snapshot_timestamp_seconds`. Auf fehlenden, belegten oder nicht lesbaren Store reagiert die Teilbeobachtung mit ungültig, ohne Zustandswerte und ohne neuen Zeitstempel. Ohne provisionierten State oder im Recoveryadminmodus gibt es keine Jobbeobachtung. Die vollständige Familie `urbackupos_metrics_snapshot_valid` bleibt 0; ein gespeichertes `succeeded` ist keine erneute native Integritätsprüfung.

Die [optionalen Jobregeln](../../deploy/monitoring/controller/jobs-alerts.yml) gehören in einen **externen** Prometheus mit einem explizit konfigurierten mTLS-Scrapejob `urbackupos-jobs`. Ohne zugewiesene Zielserie belegt die Regelgruppe keine vollständige Targetinventur. „Unavailable“ betrifft `up=0`, „Missing“ den erreichbaren Endpoint ohne gültige Jobbeobachtung, „Stale“ deren Alter; der Abgleichalarm verlangt einen frischen gültigen Zustand. Keine Alarmregel ändert Aufträge oder löst einen Restore aus.

```bash
go test ./internal/state ./internal/monitoring ./internal/server -count=1
promtool check rules deploy/monitoring/controller/jobs-alerts.yml
promtool test rules deploy/monitoring/controller/jobs-alerts.test.yml
```

**Ausgeführt:** Der echte TLS-Loopbacktest war vor Anbindung rot und zeigt danach die nach Neustart erhaltenen Zustände ohne Job-/Quell-/Ziel-/Referenzidentität; Statusrolle erhält 403. Busy-, Erfassungszeit-, Ungültigkeits- und Kardinalitätsnegativen bestanden. Auf `ur-backupos-dev` lief der isolierte native Test zweimal: restic sichert über gemeinsamen Runner/Vault, der mTLS-Scrape sieht den gespeicherten Erfolg, und ein separat restauriertes Ziel stimmt in 264 Manifestobjekten überein. Der Produkt-Ready-Status bleibt gesperrt. Go-Gesamtsuite, Build/Vet/Format und Doc-Audit bestanden.

**Echter Alarm:** Separater lokaler Prometheus 3.15.0 aus dem im [Hostlabor](../superpowers/plans/2026-10-25-m0b-bootstrap-progress.md) festgehaltenen SHA-256-geprüften Archiv. Vier Regeln und sieben Regelauswertungen mit Ausfall-, fehlenden/ungültigen Daten-, Stale- und Rückkehrfällen geprüft. Ein echter mTLS-Scrape gegen das native Serverbinary erhielt `up=1` und genau einen abgeglichenen, noch unbestätigten Job. Der Abgleichalarm wechselte nach der konfigurierten Haltezeit tatsächlich zu `firing` und verschwand nach dem frisch gescrapten Wiedereinstellen des verifiziert ungestarteten **Fixture**-Jobs. Kein externer Prometheus/Alertmanager verändert. Die Abarbeitung aktiver oder ungeklärter Jobs erfolgt ausschließlich über den vorhandenen fachlichen Owner. Kein RPO/Archiv-/Restorealteralarm, kein Zertifikatswechsel-/Firewall-/Lastnachweis und keine Produktfreigabe.
