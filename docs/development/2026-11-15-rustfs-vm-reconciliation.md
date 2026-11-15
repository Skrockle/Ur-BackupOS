# RustFS-VM-Abgleich: Admin-API, IAM-Kette und S3-Grundfähigkeit mit Adapter-Credentials (VM-Instanz)

15. November 2026, #35. Umgebung: VM ur-backupos-dev, gepinnte RustFS-1.0.5-Instanz (8er-EC:2-Set) hinter SSH-Tunnel `127.0.0.1:19110 → VM:9110` (TLS, Lab-CA), Adapter-Credentials ausschließlich aus der 0600-Env-Datei des Labs (`URBACKUPOS_S3_ADAPTER_*`), ausschließlich eigene Test-Buckets mit Präfix `qual-vm-ap35-` und eigene User/Policyen, nur synthetische Daten. Reproduktionsrezept: [scripts/qual-vm-reconciliation.py](../../scripts/qual-vm-reconciliation.py). Gegenstand: der offene Punkt „VM-Instanz-Wiederholung" aus der [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md), der [S3-per-Source-IAM-Qualifikation](2026-11-15-s3-persource-iam-qualification.md) und der [Lock-Retention-Qualifikation](2026-11-15-s3-lockretention-qualification.md). Keine Produktfreigabe.

## Herkunft und Annahme

Die drei Qualifikationen sind auf der lokalen gepinnten Instanz (`127.0.0.1:9100`) belegt; die Wiederholung gegen die VM-Instanz galt als offen, weil die VM-Root-Credentials dem Lab nicht vorliegen (`InvalidAccessKeyId` bei lokalen Root-Credentials) und angenommen wurde, die Adapter-Credentials seien auf S3-Aktionen beschränkt — erwartbar deshalb `GET /rustfs/admin/v3/list-users` → **403** (`admin:*` nicht in Policy). Der Lauf belegt das Gegenteil: die Admin-API ist mit den Adapter-Credentials erreichbar, die IAM-Kette ist auf der VM wiederholbar und wurde wiederholt.

## Umgebung

- **Trust-Anker:** der Aussteller-Anker `~/lab/rustfs-lab/gen-certs/ca.pem` für SigV4 und restic (`--cacert`, Verifikation aktiv). Das Adapter-Blattzertifikat verifiziert im eigenen Python-Kontext nicht, mit curl aber beide Anker — Gegenprobe siehe [Listenkonsistenz-Qualifikation](2026-11-15-s3-list-consistency-qualification.md).
- **Endpoint:** die Adapter-Env trägt den Endpoint mit Schema; normalisiert stimmt er mit dem Tunnel-Host überein. Die Adapter-Env trägt `RUSTFS_STORAGE_CLASS_STANDARD=EC:2` — dieselbe Pinng wie der Server (siehe [8er-Set](2026-11-14-rustfs-8disk-set.md)).
- **SigV4:** die Kanonisierung ist im Reproduktionsscript lokal nachgebildet (k=-Form mit erhaltenem `=` für wertlose Subressourcen, kanonische Query in URL und Signatur); der Lab-Helper bleibt unverändert.
- **restic 0.19.1** gepinnt (`restic-ubos.1`); Repo-Passwort synthetisch, 0600, niemals ausgegeben.

## Ergebnisse

### A: S3-Grundfähigkeit mit Adapter-Credentials

| Prüfung | Ergebnis |
| --- | --- |
| `ListBuckets` (`GET /`) | ✓ 200; **5 Buckets sichtbar** (Adapter-Bucket `adapter-s3-backups`, zwei Buckets vorheriger Qualifikationsläufe, zwei vorbestehende `ubos-lab-*`-Buckets) |
| `MakeBucket` `qual-vm-ap35-<ts>` | ✓ **200** — erlaubt |
| `PUT`/`GET` Objekt (1 KB synthetisch) | ✓ 200/200, bytegleich |
| `ListObjectsV2` | ✓ 200; `StorageClass`-Element `STANDARD` |
| `DELETE` Objekt | ✓ **204** — die Adapter-Identität hat DeleteObject-Rechte (nicht append-only) |
| `DELETE` Bucket (Cleanup) | ✓ 204; Gegenprobe `404 NoSuchBucket` |

### B: Admin-API mit Adapter-Credentials

| Prüfung | Ergebnis |
| --- | --- |
| `GET /rustfs/admin/v3/list-users` | ✓ **200 `{}`** — Erwartung 403 widerlegt |
| `GET /minio/admin/v3/list-users` (Legacy-Gegenprobe) | 200 mit verschlüsseltem MinIO-Admin-Body (Legacy-Framing, wie lokal; ohne Entschlüsselung nicht interpretiert) |
| `GET /rustfs/admin/v3/info` | ✓ 200; `backend: {backendType: Erasure, onlineDisks: 8, offlineDisks: 0, standardSCParity: 2, rrSCParity: 1, totalSets: [1], totalDrivesPerSet: [8]}` — **EC:2**, exakt der Admin-API-Befund des [8er-Sets](2026-11-14-rustfs-8disk-set.md) |
| `GET /rustfs/admin/v3/user-info?accessKey=<Adapter-AK>` | **404** — `user-info` ist auf der VM-Instanz über diesen Pfad nicht erreichbar; der Policy-Name der Adapter-Identität ist damit nicht auslesbar |

### C: IAM-Kette auf der VM (Adapter-Credentials als Admin)

| Prüfung | Ergebnis |
| --- | --- |
| `add-canned-policy` ×2 (je Quelle prefix-gescoped) | ✓ je 200 |
| `add-user` + `set-user-or-group-policy` (Param `userOrGroup`) ×2 | ✓ je 200 |
| `idp/builtin/policy-entities` | ✓ 200; **2/2 Bindungen sichtbar** |
| **Abgrenzung: `list-users` mit dem frischen gescopepten User** | **403** — die Admin-API ist policy-gebunden; der 200-Befund in Tabelle B stammt aus den Admin-Rechten der Adapter-Identität, nicht aus einer offenen API |
| per-Source-User-Backup: `restic init --repository-version 2` + `restic backup` (8 MB synthetisch) mit User-Credentials | ✓ exit 0 / exit 0 (1,1 s; SEC-007: eigenes Repository je Quelle mit eigener Identität) |
| Append-only: `DELETE` auf `src-a/config` (restic-Datenobjekt) mit User-Credentials | ✓ **403** |
| `DELETE` unter `src-a/locks/` | ✓ **204** (PUT qualprobe 200, DELETE 204) |
| Quellenfremd: `GET`/`PUT`/`DELETE` auf `src-b/*` mit User-A-Credentials | ✓ je **403** |

### D: Storage-Class-Abweichung (lokal–VM)

- **VM:** EC:2 aktiv — über Admin-Info belegt (`standardSCParity: 2`, 8 Drives, Erasure) und über die Server-Pinng `RUSTFS_STORAGE_CLASS_STANDARD=EC:2` ([8er-Set](2026-11-14-rustfs-8disk-set.md)); die Adapter-Env trägt dieselbe Variable.
- **S3-Oberfläche:** Objekte erscheinen in `ListObjectsV2` mit `StorageClass STANDARD` — der Klassenname ändert sich nicht; die EC:2-Parität (K=6/M=2, 75 % Nutzkapazität) liegt hinter der Standardklasse. S3-sichtbar ist nur der Klassenname, nicht die Parität; die Parität ist über die Admin-Info nachweisbar (jetzt auch mit den Adapter-Credentials über den Tunnel).
- **Lokale Instanz:** die Paritätskonfiguration der lokalen Lab-Instanz ist nicht Gegenstand dieses Laufs.

## Verdict

**(a) S3-Grundfähigkeit mit Adapter-Credentials: belegt und breiter als angenommen.** ListBuckets, MakeBucket (eigenes Test-Bucket), PUT/GET/ListObjectsV2 und DeleteObject (204) sind erlaubt — die Adapter-Identität ist auf der VM weder append-only noch auf S3-Aktionen beschränkt.

**(b) Admin-API mit Adapter-Credentials: erreichbar — Erwartung 403 widerlegt.** `list-users` → 200 `{}`. Die Abgrenzungsprobe belegt die Ursache: ein frischer, nur S3-gescopeter User erhält 403 — die Admin-API ist policy-gebunden, und die Adapter-Identität trägt Admin-Rechte. Der Policy-Name ist über `user-info` nicht auslesbar (404); ob die Rechte aus einer expliziten Policy oder der Serverkonfiguration stammen, ist nicht belegt (nur der Effekt).

**(c) IAM-Kette auf der VM: wiederholt und belegt — kein fehlender Nutzerinput.** `add-user`, `set-user-or-group-policy` (`userOrGroup`), Bindungsprüfung, per-Source-User-Backup (restic init + backup mit User-Credentials), Append-only (DELETE auf Daten 403, unter `locks/` 204) und Prefix-Scoping (quellenfremd 403) verhalten sich identisch zur lokalen Instanz. Die VM-Root-Credentials werden für die Kette **nicht benötigt**, weil die Adapter-Identität die Admin-Aktionen trägt; der offene Punkt „VM-Instanz-Wiederholung" ist damit aus den drei Qualifikationsdokumenten entfallen.

**(d) Storage-Class: EC:2 auf der VM sichtbar (Admin-Ebene), S3-Klassenname unverändert.** Die Abweichung lokal–VM ist über die Admin-Info nachweisbar; auf der S3-Oberfläche ist sie nicht sichtbar (Objekte tragen `STANDARD`).

## Nutzerinput (nicht blockierend)

Die Adapter-Identität auf der VM trägt Admin-Rechte — für die geplante getrennte Wartungsidentität stellt sich die Rollenfrage: (1) bleibt sie so (dann kann sie die Wartungs-/Adminrolle auf der VM dargestellen, wie in diesem Lauf geschehen), oder (2) wird sie auf das geplante Minimalprofil reduziert (dann braucht die Kette auf der VM eine dedizierte Wartungsidentität — anlegbar über die Admin-API der Adapter-Identität vor der Reduktion oder über die VM-Root-Credentials). Die Entscheidung gehört in die Anbindung (Kriterium 3); für Laborläufe ist sie nicht blockierend.

## Offen

- **Policy-Herkunft der Adapter-Identität:** `user-info` → 404; der Name der bindenden Policy ist nicht auslesbar. Nur der Effekt (Admin-API 200, DeleteObject 204) ist belegt.
- **Prune-Claim mit User-Credentials auf der VM:** nicht gelaufen (lokal belegt, [S3-per-Source-IAM](2026-11-15-s3-persource-iam-qualification.md)); der Append-only-Nachweis dieses Laufs liegt am restic-Datenobjekt.
- **Legacy-Admin-Body:** unentschlüsselt (wie lokal, [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md)).
- **Lock-Bucket-Kette auf der VM:** Lock-Header, DefaultRetention und restic-Lock-Lebenszyklus unter COMPLIANCE sind auf der lokalen Instanz belegt ([Lock-Retention](2026-11-15-s3-lockretention-qualification.md)) und auf der VM nicht wiederholt (kein Bestandteil dieses Laufs).

## Grenzen

VM-Laborinstanz über den Tunnel, synthetische Daten; Credentials ausschließlich in der 0600-Env-Datei, keine Secrets in diesem Dokument oder den Lab-Artefakten. Fremde Buckets (`adapter-s3-backups`, zwei vorbestehende `ubos-lab-*`-Buckets, zwei Buckets vorheriger Qualifikationsläufe) wurden nicht berührt; nur das eigene Test-Bucket `qual-vm-ap35-<ts>` und eigene User/Policyen wurden angelegt und vollständig entfernt (Endstand: 0 eigene User, 0 eigene Policyen, Bucket 204, Gegenprobe 404). Das Latenzprofil über den Tunnel ist nicht systematisch gemessen (Backup 8 MB in ~1 s). Keine Produktfreigabe.
