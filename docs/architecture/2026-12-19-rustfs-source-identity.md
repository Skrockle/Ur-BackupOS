# RustFS-Identität je Quelle (S3-Backend)

Stand 2026-12-19. Bezug: SEC-007, [Qualifikation per-Source-IAM](../development/2026-11-15-s3-persource-iam-qualification.md), Abgleich mit der RustFS-Konsole.

## Problem

Eine S3-Bindung (`local_jobs.s3.bindings`) trägt Tresorreferenzen `s3_access_key`/`s3_secret_key`. Bisher mussten Benutzer, Policy und Schlüssel von Hand in RustFS und im Tresor angelegt werden. Die Trennung Wartungsidentität ↔ Benutzer je Quelle war nur im Qualifikationsskript belegt.

## Lösung

`urbackupos-server s3-source-provision --dir <state> --request <anfrage.json> --maintenance-key <schlüsseldatei>` (Server gestoppt, exklusiver Zustandszugriff):

1. prüft Quelle und S3-Ziel im Zustand, dass für die Quelle noch keine Schlüssel im Tresor liegen und die Policy `ubos-src-<quelle>` in RustFS noch nicht existiert,
2. legt mit der Wartungsidentität den Bucket mit Object Lock COMPLIANCE an oder prüft einen vorhandenen gegen den Vertrag (derselbe Pfad wie der Adapter, `restic.ProvisionS3Bucket`),
3. legt die Append-only-Policy an: List/Location/Lock-Konfiguration lesen auf dem Bucket, Get/Put auf `<bucket>/<präfix>/*`, Delete/Abort nur auf `<bucket>/<präfix>/locks/*`,
4. legt einen Benutzer mit zufälligem Zugangsschlüssel (`ubos` + 16 Hex) und Geheimnis (40 Hex) an, bindet die Policy und liest die Bindung zurück,
5. legt beide Werte als `s3-ak-<quelle>`/`s3-sk-<quelle>` (Zweck `s3-access-key`/`s3-secret-key`) im Tresor ab,
6. gibt das Bindungsfragment mit Tresorreferenzen aus, nie die Werte.

Schlägt ein Schritt nach dem Anlegen der Policy fehl, werden Benutzer und Policy wieder entfernt. Der Bucket bleibt (er kann gesperrte Daten tragen). Ein zweiter Lauf für dieselbe Quelle wird vor jedem Engine-Aufruf abgelehnt.

Anfrage (owner-only JSON):

```json
{
  "source_id": "buildhost",
  "repository_id": "pool",
  "s3_endpoint": "https://127.0.0.1:9120",
  "ca_cert_path": "/etc/urbackupos/rustfs-ca.pem",
  "s3_bucket": "ubos-buildhost",
  "s3_object_lock": {"mode": "COMPLIANCE", "days": 14}
}
```

Die Schlüsseldatei der Wartungsidentität hat dasselbe Format wie beim Speicherbeobachter: zwei Zeilen, Zugangsschlüssel und Geheimnis, wahlweise als `name=wert`.

## Grenzen

- Die Admin-Aufrufe gehen an `/rustfs/admin/v3` mit Klartext-JSON. Nur der MinIO-kompatible Pfad `/minio/admin` erwartet verschlüsselte Nutzlasten (RustFS 1.0.7, `read_compatible_admin_body`).
- ListBucket bleibt bucketweit (S3-Semantik). Mit einem Bucket je Quelle ist das ohne Wirkung.
- Prune auf S3 bleibt gesperrt (der Benutzer darf außerhalb von `locks/` nichts löschen).
- Rotation und Entfernen einer Identität sind noch nicht Teil. Eine Oberfläche dafür kommt mit dem Ausbau der Sicherungsziele.
