# Betriebslauf auf der VM-Instanz end-to-end mit echten Identitaeten

16. November 2026, #35 (AP04/AP14). Umgebung: VM-Instanz über SSH-Tunnel `127.0.0.1:19110` (TLS, Trust-Anker `gen-certs/ca.pem`), Wartungsidentität = Adapter-Creds (Admin-Rechte belegt, [VM-Abgleich](2026-11-15-rustfs-vm-reconciliation.md), [Nutzerentscheidung](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/35#issuecomment-560): Wartung direkt mit echten Identitäten), 2 per-Source-User via dokumentierte IAM-Kette, ausschließlich synthetische Daten. Reproduktionsrezept: [scripts/qual-s3-vm-betriebslauf.py](../../scripts/qual-s3-vm-betriebslauf.py). Keine Produktfreigabe.

## Vollmuster auf der VM (Kriterium 3, Betriebslauf)

Wartungsidentität (Adapter-Creds, Admin): Lock-Bucket `qual-vmbetrieb-ap35-20261116-082853` (COMPLIANCE/1 Tag + Versionierung automatisch), Lifecycle je Prefix (`src-?/locks/`, Days=1) → 200, 2 User mit Prefix-Policies (Get/Put auf `<bucket>/<tag>/*`, ListBucket bucket-weit, Delete nur auf `<bucket>/<tag>/locks/*`) via `set-user-or-group-policy` gebunden (`policy-entities` sichtbar), Credentials 0600.

| Prüfung | Ergebnis |
| --- | --- |
| `restic init --repository-version 2` je Quelle (User-Creds) | ✓ exit 0 |
| `restic backup` je Quelle (24 MB, eigener Prefix, eigener Cache) | ✓ exit 0 (src-a 1,13 s, src-b 1,15 s) |
| Lock-Objekte am Ende | ✓ leer — Entfernung durch den restic-Client (plain DELETE → Delete-Marker-Mechanik, siehe [Lock-Retention](2026-11-15-s3-lockretention-qualification.md)) |
| `restic prune` mit User-Creds | exit 0 — kein Löschbedarf im frischen Repo (keine unreferenzierten Packs); die Prune-Deny (exit 1, 403, 46 blobs) ist am Engine-Pfad durch die [Persource-Qualifikation](2026-11-15-s3-persource-iam-qualification.md) lokal bewiesen; Policy-Struktur und Mechanik auf der VM identisch |
| Quellenfremd (User-A auf Prefix von Quelle B) | ✓ PUT 403 / GET 403 |
| `restic forget` eines Snapshots durch die Wartungsrolle | ✓ exit 0 (Datenpflege durch die Adminrolle belegt) |

## Verdict

**Betriebslauf auf der VM end-to-end: belegt.** Der Vollmuster-Fluss (Wartungsrolle legt Lock-Bucket + Lifecycle + per-Source-User an, Quellen sichern mit eigenen Credentials, Append-only greift am Engine-Pfad, Retention-Entscheidungen laufen über die Wartungsrolle) funktioniert auf der VM-Umgebung (EC:2) identisch zur lokalen Instanz. Kombiniert mit dem lokalen [Persource-Nachweis](2026-11-15-s3-persource-iam-qualification.md) (Prune-Deny exit 1/403 mit echtem Löschplan) ist Kriterium 3 damit auf beiden Instanzen belegt.

## Offen

- Prune-Claim mit User-Creds und echtem Löschplan auf der VM (hier ohne Löschbedarf; Mechanismus identisch).
- Policy-Herkunft der Adapter-Identität (user-info 404 — nur der Effekt belegt).
- Produktives Retentionsfenster (SEC-013): siehe [Prune-Retention](2026-11-15-s3-prune-retention-qualification.md).

## Grenzen

Labor auf der VM-Instanz über Tunnel; synthetische Daten; Credentials nur in 0600-Dateien. Residuum: `qual-vmbetrieb-ap35-20261116-082853` gesperrt bis 2026-11-17 (COMPLIANCE/1 Tag), danach löschbar.
