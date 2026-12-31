# Sicherungsziele: Bucket-Angaben und Speicherlimit (#112)

Stand 2026-12-19. Aus dem Abgleich mit der RustFS-Konsole.

## Anzeige

Ein S3-Ziel kennt seine Buckets aus den S3-Bindungen der Serverkonfiguration (`local_jobs.s3.bindings[].repository_id` → `s3_bucket`). Zielliste und Zieldetail zeigen dann statt „Noch nicht eingerichtet“ das Backend (`RustFS · <bucket>`) und die Belegung, mit Limit als „2,5 TB von 5,0 TB“.

Die Zahlen kommen aus der Speicherbeobachtung (Version 3, Block `pool.bucket_details`, höchstens 64 Einträge):

```json
{"name": "ubos-alpha", "size_bytes": 2500000000000, "objects": 1234,
 "quota_bytes": 5000000000000, "lock_mode": "COMPLIANCE", "lock_days": 14, "versioning": "Enabled"}
```

Jedes Feld außer `name` ist optional. Fehlt es, zeigt die Seite „Unbekannt“. `quota_bytes: 0` heißt „kein Limit“. Die Datei darf jetzt bis 32 KiB groß sein.

`deploy/appliance/rustfs-usage.py` liefert die Einträge mit dem Nur-Lese-Konto. Dessen Policy braucht dafür zusätzlich `s3:GetBucketQuota`, `s3:GetBucketObjectLockConfiguration` und `s3:GetBucketVersioning` auf `arn:aws:s3:::*`. Fehlt ein Recht, bleibt nur dieses Feld leer. Der Beobachter übernimmt die Ausgabe `bucket_details` unverändert in `pool.bucket_details`.

## Speicherlimit setzen

Hat ein Ziel genau einen Bucket und ist `quota_spool_dir` konfiguriert, zeigt das Zieldetail für Administratoren das Feld „Speicherlimit“ (GB oder TB, 1 GB bis 1 PB, 0 entfernt das Limit). Die Konsole schreibt nur `request.json` in das private Spool-Verzeichnis. Der Root-Helfer `urbackupos-quota` (Units `urbackupos-quota.path`/`.service`) liest die Anfrage ohne Symlinks, prüft Bucketname und Grenzen erneut, setzt oder löscht das harte Limit über `/rustfs/admin/v3/quota/<bucket>` mit dem Wartungsschlüssel, liest das Limit zurück und schreibt `status.json`. Die Konsole zeigt „Übernommen“ oder „Fehlgeschlagen“ mit Zeit.

Ein erreichtes Limit lässt neue Sicherungen fehlschlagen. Vorhandene Daten bleiben, und der Object Lock gilt weiter.

## Einrichtung

- Spool: `/var/lib/urbackupos-quota`, Modus 0700, Eigentümer Server-Benutzer; Serverkonfiguration `"quota_spool_dir": "/var/lib/urbackupos-quota"`.
- Wartungsschlüssel: `/var/lib/ubos-keys/rustfs-maintenance.key`, root, 0600, zwei Zeilen (Zugangsschlüssel, Geheimnis). Pfade, Endpunkt und CA bei Bedarf per Drop-in ändern.
- `systemctl enable --now urbackupos-quota.path`

## Messung auf der Appliance (Nachtrag 31. Dezember)

- Anlass: Die Speicherbeobachtung mit `rustfs-usage.py` gab es nur im Labor. Auf der Appliance standen Limit und Belegung jedes Ziels deshalb dauerhaft auf „Unbekannt“ und „Nicht gemessen“.
- Entscheidung: `urbackupos-quota usage` liest Größe, Objektzahl, Limit, Object Lock und Versionierung der Buckets der Rechner und schreibt `/run/urbackupos-usage/status.json`. `urbackupos-usage.service` läuft zwei Minuten nach dem Start, jede halbe Stunde und direkt nach jedem erfolgreichen Lauf des Speicher- und des Limithelfers (`OnSuccess=`). Der Server liest die Datei nur (`bucket_usage_file`). Eine eingetragene Speicherbeobachtung geht vor.
- Anzeige: Ohne Messwert steht das Limit aus der Einrichtung als „Gewählt“, nicht als „Aktuell“. Ein gesetztes Limit gilt ab der Bestätigung des Helfers, auch wenn die Messung älter ist. Nach zwei Stunden ohne neue Messung gelten die Werte als unbekannt.
- Größe und Objektzahl stammen aus dem letzten Durchlauf von RustFS und können kurz nach einem Backup noch zu klein sein.

Sicherheitsbewertung:

1. Schutzgüter: Wartungsschlüssel, Sicherungspunkte. Der Schlüssel bleibt beim Root-Helfer; die Datei enthält nur Bucketnamen und Zahlen.
2. Vertrauensgrenzen: Kein neuer Zugang. Der Helfer nimmt keine Anfrage entgegen und spricht nur mit 127.0.0.1 über die gepinnte CA.
3. Fehler: Ein fehlgeschlagener Lauf ändert die letzte Messung nicht; sie veraltet. Ungültige Angaben verwirft der ganze Lauf.
4. Rechte: Die Unit hat keine Capabilities und schreibt nur ihr Laufzeitverzeichnis. Der Wartungsschlüssel selbst könnte mehr als lesen; ein eigenes Lesekonto ist verworfen, weil es ein weiteres dauerhaftes Geheimnis wäre.
5. Datenerhalt und Wiederherstellung: Es wird nur gelesen. Sicherungen hängen nicht von der Messung ab.
6. Alternativen: `rustfs-usage.py` ins Image, verworfen wegen der Sprachregel und der dort abgeschalteten TLS-Prüfung.

Nachweis: `TestSourceBucketsOfTheRealEngine` mit der gepinnten RustFS-Datei (`UBOS_RUSTFS_ENGINE`, nur auf Wunsch): neuer Bucket sofort mit Limit, Sperre und Versionierung lesbar. `TestLimitOfANewTarget`, `TestUsageIsWrittenAndAFailureKeepsTheLastRound`. Auf einem Gerät in qemu nach dem Update von 0.9.2 (Stand 396c8fc mit Testschlüssel, 31. Dezember):

- Nach einer Limitänderung stehen Limit und Belegung nach wenigen Sekunden auf der Zielseite.
- Nach dem Anbinden eines weiteren Rechners ist das Limit sofort gemessen. Größe und Objektzahl bleiben „Unbekannt“ bis zur nächsten Messung nach dem ersten Backup, höchstens eine halbe Stunde.
- Nach einem Neustart steht dort „Nicht gemessen“, bis die Messung läuft. Im Versuch waren es rund 80 Sekunden, danach stimmten die Werte beider Ziele.
