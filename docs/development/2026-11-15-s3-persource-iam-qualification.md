# S3-per-Source-IAM und restic-Fluss: Qualifikation (Wartungsidentität, per-User Append-only)

15. November 2026, #35. Umgebung: lokale gepinnte RustFS-1.0.5-Instanz (127.0.0.1:9100; TLS), gepinnte restic-Engine `restic-ubos.1` (0.19.1; Digest `0196ad08…233800e` vor dem Lauf per SHA256 verifiziert), ausschließlich synthetische Daten. Reproduktionsrezept: [scripts/qual-s3-persource-iam.py](../../scripts/qual-s3-persource-iam.py). Vorläufer: [RustFS-IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md) (Mechanismus), [Object-Lock-Qualifikation](2026-11-15-s3-object-lock-qualification.md) (COMPLIANCE-Semantik), [Listenkonsistenz-Qualifikation](2026-11-15-s3-list-consistency-qualification.md) (restic-Lock-Lebenszyklus). Keine Produktfreigabe.

## Kontext

Die [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md) belegt den Mechanismus (User-Verwaltung am dokumentierten Admin-Pfad `/rustfs/admin/v3`, per-User Append-only), nicht den restic-Fluss; ihr offener Anbindungspunkt ist hier Gegenstand: Die getrennte Wartungsidentität legt Lock-Bucket und User an, je-Quelle-User führt `restic init`/`backup`/`prune` tatsächlich aus. Bezug: SEC-007 („Pro Quellhost eigenes restic-Repository mit eigener Identität und Schlüssel. Clients erhalten Append-only-Rechte, keine allgemeinen Prune-/Löschrechte"), Schutzfristen nach SEC-013.

## Ergebnisse

### A: Wartungsidentität (Root)

| Prüfung | Ergebnis |
| --- | --- |
| CreateBucket mit Header `x-amz-bucket-object-lock-enabled: true` (Bucket mit Zeitstempel `qual-persource-ap35-20261115-092704`) | ✓ 200 |
| GET ?versioning | ✓ `<Status>Enabled</Status>` — Versionierung durch den Lock-Header automatisch aktiv |
| PUT ?object-lock (DefaultRetention COMPLIANCE, 1 Tag) → GET | ✓ 200; ✓ Enabled + COMPLIANCE/1 Tag |

### B: per-Source-User (src-a, src-b) und Kontrast-User

| Prüfung | Ergebnis |
| --- | --- |
| `add-canned-policy` ×3 (je Quelle prefix-gescoped, Kontrast bucket-weit) | ✓ je 200 |
| `add-user` + `set-user-or-group-policy` (Param `userOrGroup`) ×3 | ✓ je 200 |
| `idp/builtin/policy-entities` | ✓ 200; 3/3 Bindungen sichtbar |
| Credentials in 0600-Env-Dateien unter `~/lab/qual-persource-ap35/` (`secrets.token_hex`) | ✓ 0600 verifiziert |

Policy-Muster je Quelle (hier src-a): Allow `GetObject`/`PutObject`/`ListBucket`/`GetBucketLocation` auf `arn:aws:s3:::{bucket}` und `arn:aws:s3:::{bucket}/src-a/*`; `DeleteObject`/`AbortMultipartUpload` **nur** auf `arn:aws:s3:::{bucket}/src-a/locks/*`. `GetBucketLocation` ist gegenüber dem IAM-Qualifikationsmuster ergänzt (restic/minio-go liest die Region); in allen Läufen unauffällig.

### C: restic-Fluss je Quelle mit User-Credentials

| Prüfung | src-a | src-b |
| --- | --- | --- |
| `restic init --repository-version 2` gegen `s3:https://127.0.0.1:9100/{bucket}/src-?` | ✓ exit 0 | ✓ exit 0 |
| `restic backup` (3 Dateien, ~48 MB zufällig; frischer Restic-Cache je Lauf) | ✓ exit 0 (2,2 s) | ✓ exit 0 (1,3 s) |
| Lock-Lebenszyklus per SigV4-Polling mit User-Credentials (22/12 Polls) | ✓ je genau 1 Lock-Objekt `src-?/locks/<64-Hex>` | ✓ |
| `locks/` nach Backup | ✓ leer — restic entfernt sein Lock selbst (DELETE unter `locks/` 204 erlaubt) | ✓ |
| expliziter User-DELETE unter `src-?/locks/` | ✓ 204 | ✓ |
| `restic snapshots --json` | ✓ | ✓ |

### D: Prune-Claim mit User-Credentials (Append-only am Engine-Pfad)

**Befund zum Rezept:** restic prune sammelt Packs aus dem Index; Packs ohne Indexeintrag (z. B. von einem mid-flight abgebrochenen Backup) werden **nicht** entfernt — der erste Lauf brach deshalb mit „prune erfolgreich" ab („9 / 9 packs processed", „to delete: 0" trotz vorhandener Orphan-Packs). Der zu entfernende Bestand wird deshalb deterministisch über `restic forget` eines Snapshots durch die Wartungsidentität erzeugt — genau die vorgesehene Trennung: die Wartungsidentität entscheidet über Retention, der per-Source-User kann weder Punkte noch Packs entfernen.

| Prüfung | Ergebnis |
| --- | --- |
| zweites `restic backup` (src-a, zusätzliche 60-MB-Datei) → 2 Snapshots | ✓ exit 0 |
| Wartungsidentität: `restic forget <Snapshot-2>` | ✓ exit 0, „1 / 1 files deleted" |
| `restic prune` mit User-Credentials | **exit 1**; Plan „to delete: 46 blobs / 60.008 MiB"; Abbruch mit 403/AccessDenied beim Entfernen der Packs und alten Indexe |
| Datenobjekte unter `src-a/data/` vor/nach prune | ✓ 13 → 13 (nicht gelöscht) |
| GET eines Datenobjekts (Wartungsidentität) nach prune | ✓ 200 |
| `restic snapshots --json` nach prune | ✓ exit 0, 1 Snapshot — Repo weiterhin benutzbar |

### E: Quellenfremder Zugriff (Prefix-Scoping) und Kontrast

| Request | Ergebnis |
| --- | --- |
| User-A GET `{bucket}/src-b/config` (existiert) | ✓ **403** |
| User-A PUT `{bucket}/src-b/probe-fremd.bin` | ✓ **403** |
| User-A DELETE `{bucket}/src-b/config` | ✓ **403** |
| User-A ListBucket (GET `{bucket}`) | ✓ 200; **8 src-b-Keys in der Liste sichtbar** (Scoping-Grenze) |
| Kontrast User-C (bucket-weite Policy): GET/PUT auf `src-b/*` | ✓ 200/200 |
| Kontrast User-C: DELETE unter `src-a/locks/` | ✓ 204 |

### F: Cleanup und COMPLIANCE-Restand

| Prüfung | Ergebnis |
| --- | --- |
| Objekte unter `src-a/`, `src-b/` (28) per Wartungsidentität entfernen | ✓ je 204 (Delete-Marker); Versionen bleiben durch COMPLIANCE gesperrt (RetainUntilDate je Version `2026-11-16T08:27:08.421Z`/`2026-11-16T08:27:10.062Z`) |
| Bucket-DELETE | ✓ **409 BucketNotEmpty** — bewusster Restand |
| `remove-user` ×3 / `remove-canned-policy` ×3 | ✓; `list-users`/`list-canned-policies` ohne eigene Einträge (0 verblieben) |

## Verdict

**(a) Per-Source-User end-to-end: Ja.** Der restic-Fluss läuft vollständig mit per-Source-User-Credentials: init, Backup und Snapshotlesung erfolgreich (SEC-007: eigenes Repository je Quelle mit eigener Identität); restic entfernt seine Lock-Objekte unter `src-?/locks/` selbst (DELETE 204 erlaubt), und der Prune-Claim scheitert am echten Engine-Pfad (exit 1, 403/AccessDenied beim Pack-/Index-DELETE) — die Daten bleiben vorhanden (13 → 13, GET 200). Clientseitiger Append-only und die Trennung Wartungsidentität (Bucket-/User-/Policyverwaltung, Retention-Entscheidung) vs. per-Source-User (nur Sicherung) sind damit am restic-Fluss belegt; der Mechanismus-Nachweis der [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md) ist um den Betriebsfluss ergänzt.

**(b) Prefix-Scoping: für Objekt-Operationen ausdrückbar.** Get/Put/Delete auf `arn:aws:s3:::{bucket}/{prefix}/*` werden je Quelle gescoped — User-A erhält auf dem Prefix von Quelle B je 403, auch auf existierenden Objekten. **Grenze: ListBucket ist bucket-weit** (S3-Semantik: Listen sind Bucket-Operationen; die Policy-Resource trägt keinen Prefix) — User-A sieht fremde Keys in Buckets-Listen, ohne Leserechte auf deren Inhalte. Der bucket-weite Kontrast-User (Get/Put 200 auf fremdem Prefix) belegt, dass die Isolation aus dem Resource-Scoping der Policy stammt, nicht aus der Engine.

## Offen

- **ListBucket-Scoping via Condition** (`s3:prefix`): nicht geprüft; die Listensicht per-Source-User bleibt bucket-weit (Metadaten-Sichtbarkeit, keine Datenleserechte).
- **VM-Instanz (Tunnel 19110):** die Kette ist auf der lokalen gepinnten Instanz belegt (dieselbe 1.0.5-ZIP); eine Wiederholung gegen die VM-Instanz bleibt offen (wie in der [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md)).
- **Retentionsfenster-Entscheidung:** dieser Lauf setzt COMPLIANCE/1 Tag als Lab-Default; welches Fenster für Backupdaten und restic-Lockobjekte produktiv gilt, entscheidet die Anbindung (SEC-013; siehe [Object-Lock-Qualifikation](2026-11-15-s3-object-lock-qualification.md)).
- **restic prune entfernt Orphan-Packs nicht** (Packs ohne Indexeintrag bleiben unbeachtet): abgebrochene Backups hinterlassen Objekte, die nur über `rebuild-index` durch die Wartungsidentität oder den Retentionsablauf entfernt werden — nicht Teil dieses Laufs.

## Grenzen

Lokale Laborinstanz, synthetische Daten; keine Produktionsdaten, keine echten Schlüssel; Credentials ausschließlich in 0600-Env-Dateien, keine Secrets in diesem Dokument oder den Lab-Artefakten. Der Prune-Claim wurde über `restic forget` der Wartungsidentität erzeugt (deterministisch); ein Prune-Versuch ohne vorheriges forget entfernt nichts (Rezeptbefund oben). Fremde Buckets (`src1`, `src2`, `qual-object-lock-6655ec35`, `qual-list-consistency-ap35`) wurden nicht berührt. Restand: der Bucket `qual-persource-ap35-20261115-092704` verbleibt mit Delete-Markern auf COMPLIANCE-gesperrten Versionen bis zum Retentionsablauf (`2026-11-16T08:27 UTC`) und ist danach löschbar; zusätzlich verbleibt der Bucket des ersten, abgebrochenen Laufs `qual-persource-ap35-20261115-092409` mit gesperrten Versionen bis zum selben Ablauf. Keine Produktfreigabe.
