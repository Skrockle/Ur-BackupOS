# S3-Listenkonsistenz und Lock-Mapping: Qualifikation gegen RustFS 1.0.5 (VM-Instanz)

15. November 2026, #35 (AP04/AP14). Umgebung: VM ur-backupos-dev, RustFS 1.0.5 hinter SSH-Tunnel `127.0.0.1:19110 → VM:9110` (TLS), eigener isolierter Bucket/Prefix, ausschließlich synthetische Daten. Reproduktionsrezept: [scripts/qual-s3-list-consistency.py](../../scripts/qual-s3-list-consistency.py). Teilplan: [S3-Backendadapter](../superpowers/plans/2026-11-14-s3-backend-adapter.md); Vorläufer: [RustFS-Labornachweis](2026-11-14-rustfs-lab.md). Keine Produktfreigabe.

## Herkunft und Pins

- **restic 0.19.1:** gepinnte Engine `restic-ubos.1`, Digest `0196ad08…233800e` vor dem Lauf per SHA256 verifiziert (stimmt mit dem Pin überein).
- **RustFS 1.0.5:** VM-Instanz über den Tunnel; S3-Zugang ausschließlich über die 0600-Env-Datei des Labs; Repository-Passwort synthetisch, 0600, niemals ausgegeben.
- **Frisches Repository:** `s3:https://127.0.0.1:19110/qual-list-consistency-ap35/qual-lc`, `init --repository-version 2`, TLS mit `--cacert` (Verifikation aktiv, kein Fallback).

## Umgebungsabweichung (TLS-Anker)

Erste Messung: die im Adapterlauf-Umfeld benannte Datei `~/lab/rustfs-certs/rustfs_cert.pem` schien **keinen** der erreichbaren Endpoints zu verifizieren („unable to get local issuer certificate" aus dem eigenen Python-Kontext) — der funktionierende Trust-Anker beider Instanzen schien `~/lab/rustfs-lab/gen-certs/ca.pem` (CN `localhost`, Aussteller „Ur-BackupOS Lab CA (synthetic)"), den der Lauf für restic (`--cacert`) und SigV4 benutzt.

**Gegenprobe (Parent-Verifikation, widerspricht der ersten Messung):** beide Anker verifizieren den VM-Endpoint (Tunnel 19110 → 9110) mit strikter Prüfung — `curl --cacert ~/lab/rustfs-certs/rustfs_cert.pem` und `curl --cacert ~/lab/rustfs-lab/gen-certs/ca.pem` liefern je **200** ohne `-k`. Auch der Adapterlauf lief zweimal grün mit `--cacert rustfs_cert.pem`. Die erste Messung ist mit curl nicht reproduzierbar; wahrscheinliche Ursache ist der eigene SSL-Kontext des SigV4-Helfers (dessen `ssl_ctx` nicht den übergebenen Anker nutzt), nicht der Anker selbst. Für die Adapterkonfiguration folgt daraus kein Muss: beide Dateien sind als `URBACKUPOS_S3_ADAPTER_CA` wirksam; die langfristig saubere Form bleibt der Aussteller-Anker (`gen-certs/ca.pem`), falls das Blattzertifikat rotiert.

## Nachweise

| Nachweis | Ergebnis |
| --- | --- |
| `init` über S3+TLS, `cat config` | ✓ config 137 B, SHA256 `d0d2ea65b80cef40…b52d68a4fe` |
| `snapshots --json` (leeres Repo), zweimal sofort | ✓ byte-identisch, je 3 B (`[]`), SHA256 `37517e5f3dc66819…85b570` |
| Backup 1 (3 Dateien, ~48 MB zufällig) mit **parallelem `locks/`-Polling** per SigV4 (17 Abfragen, ~20 ms Intervall, Lauf 1,83 s) | ✓ in **allen 17 Beobachtungen** genau 1 Lock-Objekt `qual-lc/locks/7b596b4dd74342de…695f184a`; danach 0 Objekte |
| `snapshots --json` zweimal sofort nach Backup 1 | ✓ byte-identisch, je 740 B, SHA256 `db4072cf8c244b2e…563917d` |
| Backup 2 (+48 MB) mit **SIGSTOP-Fenster** (Stopp 1,0 s, Gesamtlauf 2,96 s) | ✓ genau 1 Lock-Objekt `qual-lc/locks/8172cbff833061c0…61d0a92e`; Repo-Layout am Stopp: `config`, `data/<2-Hex>/<62-Hex>` (8 Packs), `index/<64-Hex>`, `keys/<64-Hex>`, `locks/<64-Hex>`, `snapshots/<64-Hex>` |
| `--no-lock`-Differenzierung im SIGSTOP-Fenster | ✓ `snapshots --json --no-lock` erzeugt **kein** neues Lock-Objekt (Zahl bleibt 1); `snapshots --json` mit Lock netto 0 (Leselock erzeugt und entfernt) |
| `locks/` nach Backup-Abschluss | ✓ 0 Objekte (Nachlauf-Polling bis leer) |
| `snapshots --json` zweimal sofort nach Backup 2 | ✓ byte-identisch, je 1552 B, SHA256 `e362ac198cafa11e…e3eff733` |
| `--no-lock` vs. mit Lock am Endstand | ✓ byte-identisch (gleicher SHA256) |

Die rohe `snapshots --json`-Form (restic 0.19.1): Array aus Snapshotobjekten mit `time` (lokale Zeit, Nanosekunden, hier `+01:00`), `tree`, `paths`, `hostname`, `username`, `uid`/`gid`, `program_version`, `summary` (`backup_start`/`backup_end`, `files_new`, `data_added`, …), `id`, `short_id` und optional `parent`. Diese Felder sind pro Snapshot fest gespeichert und werden nicht pro Aufruf regeneriert; das leere Repo liefert `[]`.

## Nebenlauf (Ergänzung, lokale gepinnte Instanz)

Zwei gleichzeitige `restic backup`-Läufe (src3/src4, je ~40 MB zufällig) gegen ein frisches Repo auf der lokalen gepinnten 1.0.5-Instanz (`127.0.0.1:9100`, dieselbe 1.0.5-ZIP, TLS), Lock-Polling per SigV4 alle ~50 ms (22 Abfragen, Lauf 1,2 s):

| Nachweis | Ergebnis |
| --- | --- |
| Zwei gleichzeitige Backups | ✓ beide erfolgreich (nicht-exklusive Locks erlaubt) |
| Lock-Objekte unter `locks/` | ✓ **2 verschiedene Objekte** beobachtet, **maximal 2 gleichzeitig** sichtbar |
| `locks/` nach beiden Backups | ✓ leer (Nachlauf-Polling) |
| `snapshots --json` zweimal sofort | ✓ byte-identisch (2 Snapshots) |

Reproduktionsrezept: [scripts/qual-s3-concurrent-locks.py](../../scripts/qual-s3-concurrent-locks.py). Damit ist der Ein-Backup-Fall des Hauptlaufs um den Nebenlauf ergänzt: mehrere gleichzeitige Backups bilden sich in der Mehrzahl der Lock-Objekte ab.

## Verdict

**(a) Listenkonsistenz: Ja.** Drei Repo-Stände (0/1/2 Snapshots), je zwei sofort aufeinanderfolgende `restic snapshots --json`-Aufrufe liefern byte-identische Ausgabe (SHA256 je Paar gleich, Bytevergleich sauber); auch `--no-lock` vs. mit Lock und Aufrufe Sekunden auseinander liefern identische Bytes. Die Digest-Bindung des S3-Backendadapters (SHA256 der rohen JSON-Einträge aus der gepinnten Engine) hält damit zwischen Commit und Abgleich gegen diese Engine- und RustFS-Version.

**(b) Lock-Mapping:** Locks liegen unter `<prefix>/locks/<64-Hex-ID>` (restic-Zufalls-ID, 32 Byte); keine Temp-Objekte unter `locks/`. Das Backup-Objekt existiert vom Backupstart bis zum Abschluss (17/17 Polls, SIGSTOP-Fenster zeigt genau 1) und wird danach entfernt (0). `--no-lock` erzeugt gar kein Objekt; lesende `snapshots`-Aufrufe erzeugen ihr nicht-exklusives Leselock transient (netto 0). Ein fehlendes Lock-Objekt ist damit ein brauchbares — aber nicht exklusives — Ruhezeichen; es ersetzt keinen dauerhaft bestätigten Backendabschluss (SEC-012).

**Restrisiken:** Die Byte-Identität gilt pro Engineversion — die JSON-Form ist an restic 0.19.1 gebunden; ein Engine-Wechsel ändert die Bytes und damit den Digest, der Enginepin ist Teil der Bindung. Die Lock-Anwesenheit ist eine Momentaufnahme: bei Netzwerkanbindung kann das Entfernen beobachtbar verzögert sein. Der Nebenlauf (siehe oben) belegt die Mehrzahl: zwei gleichzeitige Backups zeigten maximal 2 gleichzeitig sichtbare Lock-Objekte (restic-Locks sind nicht-exklusiv). Eine echte inhaltliche Änderung (neuer Snapshot durch einen parallelen Backup) ändert den Digest legitim; das ist kein Konsistenzfehler.

## Offen

- **Lock-Objekt-Inhalt:** Name, Prefix und Lebenszyklus sind belegt; der verschlüsselte Lock-Inhalt (restic-JSON mit PID/Hostname) wurde nicht entschlüsselt ausgelesen — für das Mapping nicht nötig.
- **TLS-Anker der Adapterkonfiguration:** die erste Einzelmessung aus dem eigenen Python-Kontext war nicht reproduzierbar; die Gegenprobe und die Adapterläufe belegen, dass beide Anker (`rustfs_cert.pem`, `gen-certs/ca.pem`) den VM-Endpoint mit strikter TLS-Prüfung verifizieren. Als `URBACKUPOS_S3_ADAPTER_CA` sind beide Dateien wirksam; die langfristig saubere Form bleibt der Aussteller-Anker (`gen-certs/ca.pem`), falls das Blattzertifikat rotiert.
- **Getrennte Wartungsidentität / clientseitiger Append-only:** durch die [IAM-Qualifikation](2026-11-15-rustfs-iam-qualification.md) widerlegt — der dokumentierte Admin-Pfad `/rustfs/admin/v3` implementiert User-Verwaltung und Policy-Bindung; der per-User Append-only (Delete nur auf `locks/`) ist ausdrückbar und wirksam (DELETE auf Daten 403, auf `locks/` 204).

## Grenzen

Lokales Labor mit synthetischen Daten gegen die VM-Instanz über den SSH-Tunnel; das Latenzprofil eines entfernten S3 (verzögerte Sichtbarkeit, langsameres Entfernen der Lock-Objekte) ist nicht abgedeckt. Keine Produktionsdaten, keine echten Schlüssel, kein Hostgerät; Credentials ausschließlich in 0600-Env-Dateien, keine Secrets in diesem Dokument oder den Lab-Artefakten.
