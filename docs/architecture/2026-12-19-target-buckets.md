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
