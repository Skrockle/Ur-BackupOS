# AP36: lesende Speicheransicht

19. November 2026 · #36 · REQ-STOR-002, REQ-UI-001/002/003 · SEC-005/008. [Vertrag und Rückfall](../architecture/2026-11-19-browser-storage-observation.md).

`/admin/storage` nutzt dieselbe mTLS-Sitzung und die vorhandene Administratorberechtigung für Speicher. Die Seite zeigt nutzbare Gesamt-/Freikapazität, beobachtete Gerätepositionen, fehlende Geräte und Ersatzpositionen getrennt vom unabhängig geprüften Heal. Ein fehlender oder veralteter Nachweis wird nicht aus Erreichbarkeit, Engine-Status oder Restore abgeleitet. Keine Schreibaktion und kein privilegierter Backendzugriff durch den Webdienst. Optionale lokale Eingabe mit 15 Minuten Gültigkeit; bei ungültiger Eingabe Fehler statt alter Zahlen.

Build, `go test ./...`, `go vet ./...`, `make fmt-check` und `git diff --check` bestanden. Echter Chromium 151 mit explizit vertrauter synthetischer CA: [43 Prüfungen](evidence/2026-11-19-storage-browser.json), darunter Tastatur, beide Sprachen, hell/dunkel, 390 px, direkte Operator-403, HTTP 503 ohne alte Werte und erneutes Lesen nach Wiederherstellung der Eingabe. Zwei Speicheransichten ohne axe-A/AA-Befund; kein umfassender Accessibility-Audit. Die Go-mTLS-Prüfung deckt außerdem Auditor-/Sitzungsgrenzen, POST/PUT, stale Heal und ungültige/zu große/verlinkte Beobachtungen ab. Keine Produktfreigabe.

Die geprüfte Browservorrichtung benutzt keine Labor- oder Betriebszertifikate. Der [VM-Nachweis und sichere Einstieg](2026-11-19-ap36-jobcut-admin-handoff.md) wird separat geführt. Für fortlaufende echte Werte ist ein freigegebener lokaler Beobachtungspublisher erforderlich; der Webserver füllt unbekannte Werte nicht selbst auf.

## Lesende VM-Vorprüfung am 20. November 2026

21:57:31 UTC, `ur-backupos-dev`: Unter dem vorhandenen AP36-Operationslock Pin und acht unterschiedliche gemountete Geräte geprüft; der Admin-GET des Loopback-RustFS meldete für dasselbe EC:2-Set 8/8 online. Die Ersatzpositionen 7 und 8 (Anzeige ab 1) passten zum früheren Task und den verifizierten LUKS-/XFS-Identitäten. Auf beiden Positionen wurden IAM-Format sowie beide geprüften Bucket-Metadaten-Shards unabhängig auf den Mounts gefunden. Das ist nur ein Nachweis der Anwesenheit dieser Systemshards, kein vollständiger Objekt-Shard- oder Heal-Nachweis. Nutzbare Gesamt-/Freikapazität nicht qualifiziert. Keine Publikation an den Admin-Dienst, keine Änderung an VM, Diensten, Zertifikaten oder Geräten.

## Beobachtung im Labor erneuern

Auf dem bestehenden isolierten Set wurde der [Labor-Helfer](../../scripts/qual-ap36-storage-observation.py) trocken und mit atomarer Publikation ausgeführt. Anschließend renderten der authentifizierte VM-GET die beobachteten Gesamt-/Freiwerte, 8/8 und die Ersatzpositionen; kein Heal-Wert wurde veröffentlicht. Offline-Negativkontrollen: veraltete Kapazität unterdrückt, Offline-Gerät als fehlend, doppelte Position abgewiesen. Kein Timer, kein Neustart für einen Refresh. Ohne erneute Messung läuft die Ansicht absichtlich nach 15 Minuten ab.

```sh
ssh root@ur-backupos-dev 'timeout 50 flock -n /opt/ubos-lab/ap36-clean-v1/ap36-operation.lock python3 /root/ap03-infra/ap36-night-deploy/qual-ap36-storage-observation.py --publish'
```

Ohne `--publish` nur den bereinigten Entwurf ausgeben. Der Helfer verwendet den vorhandenen VM-lokalen SigV4/TLS-Laborclient für zwei GETs. Kein neuer Zugang, keine Backendmutationen und keine Produktkonfiguration.
