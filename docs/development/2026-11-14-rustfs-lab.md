# RustFS-Primärspeicher: Labornachweis aus der Sandbox-VM

14. November 2026, #35 (AP04/AP14). Umgebung: hermescoding-vm (Sandbox-VM), isoliertes Labor unter `~/lab`, ausschließlich synthetische Daten. Entscheidungsvorlage: [2026-11-14-rustfs-primary-storage.md](../architecture/2026-11-14-rustfs-primary-storage.md). Keine Produktfreigabe; kein 8-Geräte-Set (das gehört zur #36-Kette).

## Herkunft und Pins

- **RustFS 1.0.5:** Zip `rustfs-linux-x86_64-gnu-v1.0.5.zip` SHA256 `5addae2f…95cbd0` und SHA512 `ad21c7e1…aeab6c2…` stimmen mit SHA256SUMS/SHA512SUMS und dem SLSA-Provenanz-Subject (git commit `34e6449e…`) überein. Das Release publiziert **keine signierten Summen** — die kryptographische Bindung fehlt (Restrisiko, dokumentiert im Pin `deploy/backends/rustfs-1.0.5-ubos.1.json`).
- **restic 0.19.1:** Tarball SHA256 `bb9b1a19…33df725` stimmt mit der GPG-signierten SHA256SUMS überein (Good signature, Primary-Fingerprint `CF8F18F2 8445 7597 3F79 D4E1 91A6 868B D3F7 A907` = der separat verifizierte Release-Schlüssel). Build nach `deploy/backends/README.md` mit `GOTOOLCHAIN=go1.27.3` reproduziert den aufgezeichneten Digest exakt: `0196ad08…233800e`, 62.096.896 B.

## Labornachweise

| Nachweis | Ergebnis |
| --- | --- |
| restic init/backup über S3+TLS (RustFS, Lab-CA) | ✓ Snapshot `1f08fd6f` (224.7 MiB, 307 Dateien), Inkremental `39f588e6` |
| Restore Snapshot 2 + Byte-Vergleich | ✓ diff-clean; 310 Dateien SHA256-verglichen, 0 Mismatches |
| Restore Snapshot 1 (historischer Stand) | ✓ zeigt exakt den Stand vor den 5 Änderungen/3 neuen Dateien |
| Native restic-Locks | ✓ Lock-Objekt während des Backups vorhanden (1 Eintrag in `locks/`), danach entfernt (0) |
| Exklusiver Lock | ✓ `restic prune` während gehaltenem Lock: exit 11, „repository is already locked by PID …" |
| Konkurrierende Backups, gleiches Repo | ✓ erlaubt (restic nicht-exklusive Locks; 500 MiB parallel hochgeladen) |
| Konkurrierende Backups, src1+src2 parallel | ✓ beide Snapshots gleichzeitig (`10b05ec0`, `7cc2934c`) |
| Multipart (CreateMultipartUpload, 3 Parts, Complete, GET) | ✓ 25.165.827 B exakt, 3 ETags |
| Serverseitige Löschablehnung (Bucket-Policy-Deny) | ✓ DELETE → 403 AccessDenied (auch für root); Policy entfernt → 204; GET Policy nach Entfernung → 404 |
| TLS-Negativ (fremde CA) | ✓ kein Erfolg; restic wiederholt mit Backoff, kein unsicherer Fallback (Abbruch → Cleanup) |
| TLS-Negativ (plain HTTP) | ✓ Server spricht kein Klartext-HTTP |
| TLS-Positiv (Lab-CA, `--cacert`) | ✓ init/backup/restore über https |

## Offen (sperrt die #35-Abnahme)

- **Getrennte Wartungsidentität:** RustFS 1.0.5 implementiert die MinIO-kompatible Admin-User-Verwaltung nicht (`add-user`/`set-user-policy` → 501 NotImplemented); per-Quelle-Identitäten sind nicht anlegbar. Quellenfremde Zugriffe und clientseitiger Append-only (Delete nur auf `locks/`) sind deshalb nicht per-User testbar. Die Admin-API ist nur mit denselben Root-Credentials erreichbar. **Korrektur (15.11., [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md)):** das Probe sprach den MinIO-Legacy-Pfad `/minio/admin/v3` an; der dokumentierte Pfad `/rustfs/admin/v3` implementiert User-Verwaltung und Policy-Bindung (`set-user-or-group-policy`, Param `userOrGroup`) — getrennte Wartungsidentität und per-User Append-only (Delete nur auf `locks/`) sind ausdrückbar und wirksam (DELETE auf Daten 403, auf `locks/` 204).
- **Schreiben über vorhandene Backupobjekte:** Die Löschablehnung über Bucket-Policy-Deny ist nachgewiesen; ein PutObject-Verbot vorhandener Objekte ist über S3-Policies nicht direkt ausdrückbar (Kandidaten: Object-Lock/Versionierung, zu qualifizieren). **Korrektur (15.11., [Object-Lock-Qualifikation](2026-11-15-s3-object-lock-qualification.md)):** qualifiziert — Append-only wird über Object Lock (COMPLIANCE) mit Versionierung auf Datenebene ausgedrückt: PUT auf vorhandene Keys erzeugt eine neue Version (kein Datenverlust, alter Stand bleibt als gesperrte Version erhalten), die permanente Löschung gesperrter Versionen wird mit 403 abgewiesen (auch für root); ein abweisender PUT-Request bleibt unausdrückbar. Lock-Buckets müssen mit Header `x-amz-bucket-object-lock-enabled: true` bei der Anlage angelegt werden (existierende Buckets → 409 InvalidBucketState); der restic-Fluss läuft unter COMPLIANCE per Delete-Marker-Mechanik sauber ([Lock-Retention-Qualifikation](2026-11-15-s3-lockretention-qualification.md)).
- **Build aus gepinnter Quelle** mit fixierter Rust-Toolchain als stärkere Herkunftsstufe (die Release-Summen sind unsigniert). **Korrektur (15.11., [Quell-Build](2026-11-15-rustfs-source-build.md)):** belegt — Build aus dem gepinnten Commit `34e6449e…` (rustc 1.100.0, zig-cc-Linker) mit eigenem Digest `a24ccae6…`; der Upstream-Digest (ZIP-Binary `316894c4…`) ist nicht reproduziert (andere Toolchain) und bleibt Referenz-Pin für das Release-Binary. Die Reproduktion des Upstream-Digests aus der Quelle bleibt offen.
- **Schwachstellenprüfung** des RustFS-Binärstands vor jeder Lieferung. **Ergänzung (15.11., [Quell-Build](2026-11-15-rustfs-source-build.md)):** eine erste Schwachstellenprüfung ist dokumentiert (cargo-audit 0.23.0 gegen `Cargo.lock` des gepinnten Commits; zwei rsa-Findings und eine unsound-Warning, für den Labor-/Qualifikationspfad kein Blocker); die Prüfung gegen den aktuellen Baum bleibt vor jeder Lieferung zu wiederholen.

## Grenzen

Sandbox-Labor mit synthetischen Daten; keine Produktionsdaten, keine echten Schlüssel, kein Hostgerät. Die Zugangsdaten sind synthetisch und liegen ausschließlich in 0600-Env-Dateien; keine Secrets in diesem Dokument. Der restic-Client lief gegen die Wartungs-Root-Identität des Labs; die per-Quelle-Identitätsbindung folgt mit der IAM-Qualifikation.
