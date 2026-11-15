# RustFS-1.0.5-IAM-User-Verwaltung und per-User Append-only: Qualifikation

15. November 2026, #35 (AP04/AP14). Umgebung: lokale gepinnte RustFS-1.0.5-Instanz (127.0.0.1:9100; ZIP-SHA256 `5addae2f…95cbd0`, Pin `rustfs-1.0.5-ubos.1.json`), TLS, Root-Credentials ausschließlich aus der 0600-Env-Datei des Labs, ausschließlich synthetische Daten. Reproduktionsrezept: [scripts/qual-rustfs-iam.py](../../scripts/qual-rustfs-iam.py). Keine Produktfreigabe.

## Kontext: Korrektur des 14.11.-Befunds

Der [RustFS-Labornachweis vom 14.11.](2026-11-14-rustfs-lab.md) meldete, RustFS 1.0.5 implementiere die Admin-User-Verwaltung nicht (`add-user`/`set-user-policy` → 501 NotImplemented); die getrennte Wartungsidentität sei deshalb nicht umsetzbar und per-User-Zugriffe nicht testbar. Die Gegenprobe vom 15.11. zeigt: das 14.11.-Probe sprach den **MinIO-Legacy-Pfad** `/minio/admin/v3` an. Der **dokumentierte Pfad** `/rustfs/admin/v3` implementiert die User-Verwaltung vollständig; nur `set-user-policy` in der Legacy-Namensform bleibt 501 — die dokumentierte Form ist `PUT set-user-or-group-policy?policyName=<policy>&userOrGroup=<name>&isGroup=<true|false>`.

## Ergebnisse (User-Verwaltung, dokumentierter Pfad)

| Prüfung | Ergebnis |
| --- | --- |
| `GET /rustfs/admin/v3/list-users` | ✓ 200, `{}` |
| `GET /minio/admin/v3/list-users` (Legacy-Gegenprobe) | 200 mit verschlüsseltem MinIO-Admin-Body (Legacy-Framing; ohne Entschlüsselung nicht interpretiert) |
| `PUT add-user` → `list-users`/`user-info` | ✓ 200; User erscheint mit `status`/`updatedAt` |
| `PUT set-user-status` (disabled) / `DELETE remove-user` | ✓ 200; `list-users` danach wieder `{}` |
| `PUT set-user-policy` (Legacy-Namensform) | **501 NotImplemented** |
| `PUT set-user-or-group-policy` (dokumentierte Form, `userOrGroup`) | ✓ 200 |
| `GET idp/builtin/policy-entities` | ✓ 200; Bindung `{policy, users:[…]}` sichtbar |
| `add-user` mit `policy`-Körperfeld | 200 angenommen, **ohne Wirkung** (User ohne Bindung: GET/PUT/DELETE alle 403; `user-info` ohne Policy-Feld) |

## Per-User Append-only (Wirksamkeit)

Canned Policy: Allow `GetObject`/`PutObject`/`ListBucket` auf Bucket und `/*`; `DeleteObject`/`AbortMultipartUpload` **nur** auf `locks/*`. User mit dieser Bindung gegen einen Bucket mit root-angelegtem Objekt und Lockobjekt:

| Request mit User-Credentials | Ergebnis |
| --- | --- |
| `GET /bucket/data1.bin` | ✓ 200 |
| `PUT /bucket/data2.bin` | ✓ 200 |
| ListBucket (`GET /bucket`) | ✓ 200 (`ListBucketResult`) |
| `DELETE /bucket/data1.bin` | ✓ **403 AccessDenied** |
| `DELETE /bucket/locks/lockobj1` | ✓ **204** |

## Verdict

**(a) Getrennte Wartungsidentität: auf 1.0.5 ausdrückbar.** Root-Credentials bleiben Wartungs-/Adminidentität; ein zusätzlicher User mit gescopepter Policy ist über den dokumentierten Pfad anlegbar und bindbar. **(b) Per-User Append-only: ausdrückbar und wirksam.** `DeleteObject` lässt sich auf `locks/*` beschränken und wird außerhalb verweigert (403), während restic-Lockobjekte entfernt werden können (204). Der materiale Befund des 14.11.-Labornachweises ist damit für den dokumentierten Pfad widerlegt; der Nachweis ist dort korrigiert.

## Offen

- **VM-Instanz (Tunnel 19110):** die IAM-Kette ist auf der lokalen gepinnten Instanz belegt (dieselbe 1.0.5-ZIP); die VM-Root-Credentials lagen dem Lab nicht vor (`InvalidAccessKeyId`), die dortigen Adapter-Credentials sind auf S3-Aktionen beschränkt. Eine Wiederholung der IAM-Kette gegen die VM-Instanz bleibt offen.
- **Anbindung (Kriterium 3):** Bucket-Anlage (Lock-Bucket, siehe [Object-Lock-Qualifikation](2026-11-15-s3-object-lock-qualification.md)), User- und Policyanlage durch die Wartungsidentität sowie der tatsächliche Adapterlauf mit per-Source-User bleiben die Betriebskriterien. Die User- und Policyanlage durch die Wartungsidentität und der restic-Betriebsfluss mit per-Source-User (init/Backup/Prune-Claim) sind zwischenzeitlich durch die [per-Source-IAM-Qualifikation](2026-11-15-s3-persource-iam-qualification.md) belegt; der tatsächliche Adapterlauf an der gemeinsamen Job-/Vault-/Commitlogik bleibt Betriebskriterium.
- **ListBucket mit Query-Param** (`list-type=2`): `SignatureDoesNotMatch` aus dem Lab-Signer — Kanonisierungsfrage des Python-Helfers, nicht der Engine; der restic-eigene S3-Client ist in allen Laboraufen unauffällig.

## Grenzen

Lokale Laborinstanz, synthetische Daten; keine Produktionsdaten, keine echten Schlüssel, Credentials ausschließlich in 0600-Dateien und niemals in diesem Dokument. Alle Lab-Reste (Buckets, User, Policies) wurden je Lauf entfernt; der Endstand von `list-users` ist `{}`. Keine Produktfreigabe.
