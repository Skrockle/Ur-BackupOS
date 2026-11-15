# S3-Lock-Retention und restic-Lock-Lebenszyklus: Qualifikation gegen RustFS 1.0.5 (lokale Instanz)

15. November 2026, #35. Umgebung: lokale gepinnte RustFS-1.0.5-Instanz `127.0.0.1:9100` (TLS, Lab-CA), gepinnte restic-Engine, ausschließlich eigene Lock-Buckets mit UTC-Zeitstempel im Namen (`qual-lockret-ap35-*`), nur synthetische Daten. Reproduktionsrezept: [scripts/qual-s3-lockretention.py](../../scripts/qual-s3-lockretention.py). Teilplan: [S3-Backendadapter](../superpowers/plans/2026-11-14-s3-backend-adapter.md); Vorläufer: [Object-Lock-Qualifikation](2026-11-15-s3-object-lock-qualification.md), [Listenkonsistenz](2026-11-15-s3-list-consistency-qualification.md), [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md). Keine Produktfreigabe. Dieses Dokument löst den offenen Punkt „restic-Lockdateien unter COMPLIANCE (ungeprüft)“ aus der Object-Lock-Qualifikation — das Anbindungskriterium, ob unter COMPLIANCE-DefaultRetention ein restic-Anschluss trägt.

## Herkunft und Pins

- **restic 0.19.1:** gepinnte Engine `restic-ubos.1`, SHA256 `0196ad08…233800e` vor dem Lauf per SHA256 verifiziert; Quellprüfung des gepinnten Builds: `Backend.Remove` ruft `minio.RemoveObjectOptions{}` ohne `versionId` auf — **jede restic-Entfernung ist ein plain DELETE**.
- **RustFS 1.0.5:** lokale gepinnte Instanz über TLS (Lab-CA, `--cacert` für restic, Verifikation aktiv); Root-Credentials ausschließlich aus der 0600-Env-Datei des Labs; restic-Passwort aus der 0600-Env-Datei des Labs; niemals ausgegeben.
- **Buckets:** `qual-lockret-ap35-compliance-<ts>` (Lock-Header + DefaultRetention COMPLIANCE 1 Tag), `qual-lockret-ap35-flow-<ts>` (Lock-Header, ohne DefaultRetention), `qual-lockret-ap35-lifecycle-<ts>` (Lifecycle-Musterprobe); restic-Repo `s3:https://127.0.0.1:9100/<bucket>/qual-lr`, `init --repository-version 2`; `RESTIC_CACHE_DIR` frisch je Lauf.

## Schlüsselfund: restic-Entfernung ist ein plain DELETE (Delete-Marker-Mechanik)

restic 0.19.1 entfernt Objekte ohne `versionId`. Unter Versionierung erzeugt RustFS dafür einen **Delete-Marker (204)** — keine 403-Ablehnung: Der Current-View (ListObjectsV2) verliert das Objekt sofort, die Version bleibt als nicht-aktueller Rest in `?versions` erhalten. Der Entfernungsfehler, den die [Object-Lock-Qualifikation](2026-11-15-s3-object-lock-qualification.md) für DELETE einzelner Versionen belegte (403 für root), trifft die restic-Entfernung damit **nicht**: restic sieht seine Locks weg, der Rest liegt versteckt in `?versions`. Kein restic-Aufruf versuchte ein DELETE mit `versionId` — keys/, index/ und snapshots/ bleiben vom Löschen unberührt (Indexzahl wächst 1 → 2, alte Indexdateien bleiben).

## Nachweise

| Nachweis | Ergebnis |
| --- | --- |
| COMPLIANCE-Bucket (Lock-Header `x-amz-bucket-object-lock-enabled` + DefaultRetention COMPLIANCE 1 Tag) | ✓ 200; `GET ?object-lock` Enabled + COMPLIANCE/1 Tag; Versioning Enabled |
| `init --repository-version 2` | ✓ exit 0, `locks/` (Current-View) leer |
| Backup 1 (48 MB, 30 Lock-Polls ~20 ms) | ✓ exit 0 in 1,34 s **ohne Warnungen**; in allen 30 Beobachtungen genau 1 Lock-Objekt unter `qual-lr/locks/`; danach Current-View 0 |
| Residuum in `?versions` nach Backup 1 | ✓ 1 Lock-**Version** (`IsLatest=false`) + 1 **Delete-Marker** (`IsLatest=true`) unter `locks/` |
| `DELETE ?versionId` auf der Lock-Version | ✓ **403 AccessDenied** „Object is under COMPLIANCE retention and cannot be deleted until 2026-11-16 8:23:11 …“ — Rest bis zum Retentionsablauf undeletable |
| **Backup 2 auf demselben Repo** (mit dem Residuum) | ✓ exit 0 in 1,07 s ohne Warnungen; Current-View weiterhin ohne Locks; kein Block, kein Stale-Lock-Fehler — Reproduzierbarkeit belegt |
| Residuum-Wachstum | nach Backup 2: 2 Versionen + 2 Marker; nach `snapshots` ×2 (je Aufruf ein Readlock): 4+4; nach `check`: 5+5 — **je Entfernung bleiben Version+Marker zurück** |
| `snapshots --json` ×2 (COMPLIANCE) | ✓ byte-identisch (SHA256 `6cdbd4dc…5fcd0`, je 1539 B) |
| `restic check` (exklusiver Lock, COMPLIANCE) | ✓ exit 0 — im Current-View keine Locks, keine blockierten Operationen |
| Flow-Bucket (Lock-Header, **ohne** DefaultRetention) | init, Backup 1 (1,35 s), Backup 2 (0,67 s) — gleiche Delete-Marker-Mechanik (Residuum 1+1 → 2+2), aber `DELETE ?versionId` auf der Lock-Version → **204 (löschbar)** |
| index/ (Flow) nach Backup 1 / 2 | ✓ 1 → 2 Dateien — kein DELETE-Versuch auf alte Indexdateien |
| Cleanup Flow-/Lifecycle-Bucket | ✓ alle Versionen inkl. Marker (204), Bucket → 204, Gegenprobe 404 NoSuchBucket |

## S3-Lifecycle je Prefix (alternativer Mechanismus)

| Prüfung | Ergebnis |
| --- | --- |
| `PUT ?lifecycle` (Days=1, Filter prefix `locks/`) auf Lock-Bucket | ✓ **200** akzeptiert; `GET ?lifecycle` → Rule lesbar (Days 1, Prefix `locks/`) |
| `PUT ?lifecycle` (Date nächstes Mitternacht UTC) | ✓ 200 — „bis zum nächsten Mitternacht“-Fenster ist ausdrückbar |
| `PUT ?lifecycle` (Date **vergangenes** Mitternacht UTC) + Marker-Objekt unter `locks/` (Bucket ohne DefaultRetention) | ✓ 200; Marker wurde im 120-s-Pollfenster **entfernt** — die RustFS-Lifecycle-Verarbeitung wirkt unmittelbar auf nicht-retentierte Objekte |
| derselbe Date-Regel auf COMPLIANCE-Bucket + Marker-Objekt (RetainUntil `2026-11-16T08:23:32Z`) | ✓ 200 angenommen, aber Marker im Pollfenster **nicht** entfernt — **COMPLIANCE-Retention blockt die Lifecycle-Löschung**; kein Umgehungspfad auf kürzere Fristen |
| `DELETE ?lifecycle` | ✓ 204 je Bucket |

## Verdict

**(a) restic-Flow unter COMPLIANCE: Läuft sauber durch — mit verdecktem Residuum.** Der erwartete Entfernungsfehler tritt nicht auf: restic entfernt Locks per plain DELETE, RustFS antwortet mit Delete-Marker (204), der Current-View ist danach sauber. Beide Backups (einzelner Lauf und Zweitlauf auf demselben Repo mit dem Residuum) endeten exit 0 ohne Warnungen, `snapshots` und exklusiver `check` laufen unbeeinträchtigt (SEC-012: die Ruhezeichen-Abwesenheit bleibt brauchbar, ersetzt aber weiterhin keinen bestätigten Backendabschluss). Append-only hält auf Versionsebene: `DELETE ?versionId` → 403 auch für root, PUT auf vorhandene Keys erzeugt neue Versionen (Object-Lock-Qualifikation).

**(b) Das Residuum ist real und wächst:** je Entfernung bleiben Lock-Version + Delete-Marker zurück (1+1 je Backup, +2 je Readlock-Aufruf, +2 je `check`). Bis zum Retentionsablauf sind sie undeletable (403); danach löschbar. Für den Anschluß bedeutet das: unter COMPLIANCE sammelt `locks/` Reste (und ein `prune` würde Pack-Versionen bis zum Ablauf nicht freigeben — nicht gelaufen, Mechanik belegt); Platzfreigabe erst nach dem Retentionsfenster.

**(c) Lifecycle je Prefix wird akzeptiert, umgeht COMPLIANCE aber nicht:** Days=1 und Date-Regeln werden angenommen (200); auf Buckets ohne DefaultRetention wirkt die Lifecycle-Verarbeitung unmittelbar (Marker im Pollfenster entfernt — das kürzeste beobachtete Fenster ist damit deutlich unter einem Tag). Unter COMPLIANCE wird die Löschung von der Retention geblockt — Lifecycle ist kein Sub-Day-Umgehungspfad, aber als **Selbstreinigung nach dem Retentionsablauf** brauchbar (Days=1 je Prefix `locks/` räumt die Reste ab, sobald die Retention sie freigibt).

**Musterbewertung (Anbindungskriterium):**

1. **COMPLIANCE-Lock-Bucket + Lifecycle je Prefix (`locks/`, Days=1): trägt beides.** Append-only über Retention (Versionen undeletable bis zum Ablauf, auch gegen root) und restic-Lock-Lebenszyklus über die Delete-Marker-Mechanik (Flow sauber, keine blockierten Operationen); die Lifecycle-Regel räumt das Residuum nach dem Retentionsablauf selbst. Vorbehalt: kein Platzfreigabe-Fenster — Pack-Versionen bleiben bis zum Ablauf erhalten (SEC-013: Retentionsfenster muss die Schutzfristen abdecken, Reste sind bekannt und selbstreinigend).
2. **Lock-Bucket ohne DefaultRetention + Policy-Ansatz:** trägt beides mit schwächerer Append-only-Stufe — Append-only liegt auf Request-Ebene (per-User-Policy: `DeleteObject` nur auf `locks/*`, wirksam laut [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md); SEC-007), nicht auf Retentions-Ebene. Reste sind sofort löschbar (204), die Lifecycle-Verarbeitung räumt sie unmittelbar; Prune über die Wartungsidentität bleibt unbeeinträchtigt. Wer die Wartungs-/Adminidentität hält, kann Versionen löschen.
3. **COMPLIANCE nur für Daten mit separatem `locks/`-Handling: per Bucket-Config nicht ausdrückbar.** DefaultRetention gilt bucket-weit (kein Prefix-Bezug), `PUT ?retention` → 405 (weder verkürz- noch verlängerbar) — eine Ausnahme für `locks/` ist in der Bucket-Konfiguration nicht formulierbar. Ausdrückbar nur Adapter-seitig: der Adapter setzt beim PUT je Objekt Retention-Header (Daten COMPLIANCE, `locks/` ohne) — das ist ein Adaptermechanismus, keine Bucket-Eigenschaft.

Konsequenz für den Teilplan: Ein COMPLIANCE-Anschluss ist auf RustFS 1.0.5 ohne weitere Mechanik betriebsfähig (kein restic-Eingriff nötig); die Bucket-Anlage gehört in den Adapter (Lock-Header + DefaultRetention), die Residuum-Selbstreinigung über eine Lifecycle-Regel je Prefix `locks/`. Der restic-Flow selbst verlangt keine Sonderbehandlung.

## Offen

- **Prune unter COMPLIANCE** ist nicht gelaufen (destruktiv, eigener Lauf); die Mechanik ist über den Lock-Nachweis belegt: plain DELETE → Delete-Marker, `DELETE ?versionId` → 403 — Pack-Versionen bleiben bis zum Retentionsablauf erhalten, Platzfreigabe erst danach. Ein eigener Prune-Lauf bleibt das nächste Nachweisstück.
- **Lifecycle-Auswertungsintervall:** die unmittelbare Wirkung nach Regelwechsel ist belegt; das reguläre Intervall (ohne Regelwechsel, im Bestand) ist nicht gemessen.
- **VM-Instanz (Tunnel 19110):** dieser Lauf ist auf der lokalen gepinnten Instanz (dieselbe 1.0.5-ZIP); eine Wiederholung gegen die VM-Instanz bleibt offen.
- **Legal Hold** bleibt 500 (Object-Lock-Qualifikation); COMPLIANCE-Retention ist der einzige wirksame Mechanismus.

## Grenzen

Lokales Labor mit synthetischen Daten gegen die lokale gepinnte Instanz; das Latenzprofil eines entfernten S3 (verzögerte Lifecycle-Auswertung, langsame Entfernungen) ist nicht abgedeckt. Keine Produktionsdaten, keine echten Schlüssel, kein Hostgerät; Credentials ausschließlich in 0600-Env-Dateien, keine Secrets in diesem Dokument oder den Lab-Artefakten.

## Laborreste

Die COMPLIANCE-Buckets `qual-lockret-ap35-compliance-20261115-082307` (24 Versionen, `DELETE bucket` → 409) und `qual-lockret-ap35-compliance-20261115-081938` (abgebrochener Erstanlauf vor der Scriptkorrektur) bleiben bewusst bis zum Retentionsablauf (~2026-11-16T08:23Z bzw. ~08:19Z) und sind danach löschbar. Flow- und Lifecycle-Buckets wurden je Lauf vollständig entfernt (Versionen inkl. Delete-Marker, danach Bucket → 204, Gegenprobe 404 NoSuchBucket). Keine Berührung von `src1`, `src2`, `qual-object-lock-6655ec35`, `qual-list-consistency-ap35`, `qual-multipart-ap35-*`, `qual-persource-ap35-*`.
