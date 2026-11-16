# Prune-/Retention-Muster durch die Wartungsidentitaet (SEC-013-Vorarbeit)

16. November 2026, #35 (AP04/AP14). Umgebung: lokale gepinnte RustFS-1.0.5-Instanz (`127.0.0.1:9100`, TLS), Wartungsidentität = Root-Credentials, ausschließlich synthetische Daten, destruktive Schritte nur auf eigenen Test-Buckets. Reproduktionsrezept: [scripts/qual-s3-prune-retention.py](../../scripts/qual-s3-prune-retention.py). Löst den offenen Punkt "Prune unter COMPLIANCE nicht gelaufen" der [Lock-Retention-Qualifikation](2026-11-15-s3-lockretention-qualification.md). Keine Produktfreigabe.

## Ergebnisse

### (a) COMPLIANCE-Lock-Bucket (`qual-prune-ap35-a-20261116-082904`)

DefaultRetention COMPLIANCE/1 Tag + Versionierung. `init` + 2 Backups (exit 0), `restic forget` eines Snapshots (exit 0), `restic prune` durch die Wartungsidentität: **exit 0** — "3/3 packs processed, to repack: 0 blobs / 0 B". Repo danach benutzbar (Backup exit 0).

**Aber:** ListVersions zählt **15 Versionen / 7 Delete-Marker** — der prune "löscht" nur per plain DELETE (Delete-Marker); die Pack-Versionen bleiben als verdeckte Reste bis zum Retentionsablauf erhalten. Kein Platzfreigabe-Effekt.

### (b) Policy-Bucket (per-Source-User append-only, keine Default-Retention)

Backups mit User-Credentials (exit 0), `forget` + `prune` ALS WARTUNGSIDENTITÄT (Root): **exit 0**, Repo benutzbar. ListVersions: **13 Versionen / 6 Delete-Marker** — gleiche Mechanik.

**NoncurrentVersionExpiration-Lifecycle (NoncurrentDays=1):** → **400 MalformedXML** — RustFS 1.0.5 unterstützt die Noncurrent-Version-Ablauf-Regel nicht.

## Verdict

**restic prune auf S3+Versioning gibt keinen Platz frei** — beide Muster enden mit verdeckten Resten (15/13 Versionen), weil restic 0.19.1 per plain DELETE löscht (Delete-Marker statt Versionsentfernung). Die Platzfreigabe erfordert eine versionen-bewusste Bereinigung durch die Wartungsidentität: explizite `DELETE ?versionId`-Läufe (nach Retentionsablauf bei COMPLIANCE, jederzeit bei Policy-Buckets) — ein Noncurrent-Version-Lifecycle ist auf 1.0.5 nicht ausdrückbar (400).

**Für die Anbindung (Kriterium 3):** die Trennung ist operativ belastbar — per-Source-User sichern (Append-only greift), die Wartungsidentität entscheidet Retention und führt die versionen-bewusste Bereinigung aus. Welches Retentionsfenster (SEC-013) und welcher Bereinigungsrhythmus produktiv gilt, ist die nächste Anbindungsentscheidung.

## Offen

- Bereinigungsmechanik für verdeckte Reste im Adapter (versionId-Läufe durch die Wartungsidentität) — Betriebslauf-Nachweis.
- VM-Instanz-Wiederholung (IAM-Kette dort belegt, siehe [VM-Abgleich](2026-11-15-rustfs-vm-reconciliation.md); Prune-/Retention-Muster offen).
- Multipart-Konkurrenz unter Lock (siehe [Multipart-Qualifikation](2026-11-15-s3-multipart-lock-qualification.md)).

## Grenzen

Labor, synthetische Daten, kleine Repos (3 Packs); Skalierungsverhalten des Reste-Wachstums nicht gemessen. Residuen: beide Buckets `qual-prune-ap35-?-20261116-082904` — (a) COMPLIANCE gesperrt bis 2026-11-17, (b) Reste dokumentiert, danach löschbar.
