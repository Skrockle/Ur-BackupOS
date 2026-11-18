# #36-Teilplan: Restore nach Stromausfall und zwei HDD-Ausfaellen (8er-RustFS-Set)

17. November 2026, #36 (AP14/AP21). Elternpakete #17 und #25; Roadmap #30. Anforderungen: REQ-STOR-001, REQ-STOR-002, REQ-STOR-003, REQ-STOR-004, REQ-RESTORE-001, REQ-RESTORE-002. Sicherheit: SEC-009, SEC-012, SEC-020, SEC-021. Grundlage: [Entscheidungsvorlage RustFS-Primarspeicher](../architecture/2026-11-14-rustfs-primary-storage.md) und [8er-Set-Nachweis](2026-11-14-rustfs-8disk-set.md). Status: Kriterien 1 und 3 belegt, Kriterium 2 teilweise (1 von 28 Paaren), Kriterium 4 als physisches Gate offen. Keine Produktfreigabe.

## Gepruefter Stand (17.11.2026, VM ur-backupos-dev, 192.168.1.173)

- **Kriterium 1 belegt (14.11., Kommentar 468):** 8x LUKS2/XFS (vdb-vdi), verifizierte Mountidentitaet, EC:2. **Wiederholte Verifikation (17.11.):** alle 8 Platten per blkid als die Lab-vdisks identifiziert (Label `ubos-lab-<d>`, 20 G, Systemplatte vda unberuehrt); je Platte LUKS-UUID <-> Label <-> Mapper <-> XFS-UUID <-> Mountpoint-Quelle konsistent; Set-Positionen 0-7 = vdb-vdi (je Platte `xl.this` konsistent mit `sets[0]` der Deployment); Admin-API: `onlineDisks: 8, offlineDisks: 0, standardSCParity: 2, rrSCParity: 1, totalSets: [1], totalDrivesPerSet: [8]` (EC:2 = K6/M2); restic-Repo `ubos-lab-restic` intakt (6 Snapshots inklusive der Nov-14-Baselines 73001275 und 7aa03167); TLS-Verankerung = Lab-CA (CN `Ur-BackupOS Lab CA (synthetic)`), auf der VM unter `/opt/ubos-lab/rustfs/certs/ca.pem`.
- **Kriterium 3 belegt (14.11., Kommentar 478):** Stromunterbrechung vor und nach Snapshot-Commit; Neustart-Abgleich belegt. Kein neuer Lauf ohne Codeaenderung.
- **Kriterium 2 teilweise (14.11., Kommentare 473/492):** Einzelausfall (vdb, Position 0) und Paar (vdd+vdg, Positionen 2+5) mit Kaltstart, Ersetzung, Heal und Restore gemessen; 27 der 28 Paare offen.
- **Kriterium 4:** physische Ausfalltests auf isoliertem Testhost - offenes Gate (Nutzerbeschluss); hier nur der Plan.

## Zwischenbefund 18.11.2026: Matrix nach erstem Paar angehalten

**Nicht bestanden:** Die geplante 28-Paar-Matrix wurde nach dem ersten Paar 0-1 angehalten; 27 Paare wurden nicht ausgefuehrt. Der Kaltstart mit zwei geschlossenen LUKS-Containern zeigte 6/8 Mounts und RustFS 1.0.5 brach mit `InconsistentDisk` ab. Nach Inhaltsloeschung der zwei wieder geoeffneten Lab-XFS-Platten und Set-Positions-Stempel in `format.json` meldete der Server 8/8 online und EC:2. Der automatische Heal rekonstruierte Objekt-Shards einschliesslich des paarspezifischen S3-Probeobjekts, **aber nicht alle Systemmetadaten**: auf beiden wiederhergestellten Slots fehlten zuletzt 36 Dateien gegenueber einer gesunden Referenzplatte (28 unter `.rustfs.sys/buckets`, sieben unter `.rustfs.sys/bucket-retirements`, eine unter `.rustfs.sys/config`). Der 900-s-Wartecheck brach mit 680/718 ab; spaetere Zaehlung 682/718. Die fehlenden Metadaten liegen teils in fremden `qual-*`- und `adapter-*`-Buckets. Keine Vollstaendigkeit des Heals behaupten.

**Separat positiv (nur Paar 0-1):** `restic check` meldete 8/8 Snapshots und "no errors were found"; Snapshot `94c442ed` wurde isoliert restauriert, 12/12 synthetische Dateien (12 MiB) bytegleich per SHA256 verglichen; S3-Probeobjekt lesbar. Dieser erfolgreiche Restore beweist weder die Vollstaendigkeit aller Systemmetadaten noch die Integritaet fremder Laborressourcen. Die Lab-VM ist mit 8 gemounteten Platten und RustFS 8/8 online verblieben; `verify.py` pruefte die Mount-/Setidentitaet erneut.

**Sicherheitskorrektur:** Die fruehere Annahme, Inhaltsloeschung auf einem Slot fasse `qual-*`- und `adapter-*`-Ressourcen "nicht an", war falsch. Zwar wurden keine Buckets per S3 geloescht, die lokalen Shards und Systemmetadaten dieser Ressourcen wurden auf den zwei Slots entfernt; der automatische Heal stellte sie nicht vollstaendig wieder her. Diese Vorgehensweise wird **nicht** auf die restlichen Paare ausgedehnt. `src1` und `src2` wurden nicht adressiert. Fuer eine Fortsetzung braucht es ein nachweislich isoliertes, ausschliesslich #36 gehoerendes Set und einen Wiederherstellungs-/Metadatenqualifikationsplan; der bisherige Set-Zustand ist fuer eine weitere destruktive Matrix gesperrt. Keine Beta- oder Produktfreigabe.

**Ablaufgrenze:** Der erste automatische Neustart wurde nach vier Minuten SSH-Timeout abgebrochen; der Nutzer startete die Lab-VM erneut. Die Boot-Phase wurde manuell fortgesetzt. Der Ablauf war also kein unbeaufsichtigter abgeschlossener Matrix-Zyklus. Zwei lokale Treiberfehler (fehlende Probe-Datei vor PUT; nicht gesetzter RustFS-Logpfad im Resume) wurden behoben, aber der Gesamttreiber ist nicht qualifiziert. Rohlogs und Skripte liegen nur auf der Lab-VM unter `/opt/ubos-lab/matrix/`, ohne Secrets im Repo.

## Ergaenzung 18.11.2026: 28 nicht-destruktive Startverweigerungen auf vorhandenem Set

Die acht existierenden, gemounteten Lab-LUKS2/XFS-Geraete wurden **ohne Unmount, Inhaltsloeschung, neue Formatierung oder VM-Neustart** fuer eine begrenzte Negativmatrix verwendet: RustFS wurde je Paar gestoppt und mit nur den sechs verbliebenen Mountpfaden kalt gestartet. Fuer 27 Paare endete der Prozess mit `InconsistentDisk`. Beim Paar 6-7 endete er mit `pool topology mismatch: stored 8 drives ... configured 6 drives` (separater Wiederholungstest mit Exitcode 1); auch dieses Paar wurde also fail-closed verweigert, aber nicht mit demselben Fehlergrund. Alle 28 unterschiedlichen Kombinationen sind in [der Ergebnisliste](evidence/2026-11-18-restore-pair-startup-matrix.jsonl) erfasst. Danach wurde RustFS mit acht Pfaden gestartet und die Admin-API zeigte erneut 8/8 online, EC:2. Die erste Aufzeichnung des Paars 6-7 lautete `reason=other`, weil der Treiber nur nach `InconsistentDisk` suchte; der Eintrag wurde **nach** dem separaten kontrollierten Wiederholungstest und nicht stillschweigend korrigiert.

**Abgrenzung:** Das simuliert zwei fehlende Pfade beim Serverstart; die Platten blieben physisch und logisch gemountet. Weder 28 VM-Kaltstarts noch 28 Wiederherstellungen oder Heals wurden dadurch nachgewiesen. Die unvollstaendigen Metadaten von Paar 0-1 bleiben offen; weitere Inhaltsloeschung auf dem gemeinsamen Set bleibt verboten.

## Isoliertes #36-Set auf denselben acht Platten: Paar 0-1 (18.11.2026)

Auf jedem der acht verifizierten LUKS2/XFS-Mounts liegt ein **eigenes** Verzeichnis `ap36-only`. RustFS 1.0.5 startete dort auf Port 9112 getrennt vom bisherigen 9110-Set mit EC:2, acht Online-Drives und zwei nur fuer #36 angelegten Buckets (`ap36-restic`, `ap36-probe`). Keine zusaetzlichen Platten, keine Aenderung an den anderen Bucket-Verzeichnissen. Restic-Snapshot `82539e7c` enthaelt 12 synthetische Dateien (12 MiB).

Beim simulierten Ersatz von Position 0-1 wurden **nur** die beiden `ap36-only`-Verzeichnisse geleert und mit positionsrichtigem `format.json` neu angelegt (kein XFS-/LUKS-Neuformatieren). Ein Start mit sechs Pfaden verweigerte mit `InconsistentDisk`, mit allen acht Pfaden war RustFS wieder 8/8 EC:2. Das paarspezifische Probeobjekt ist bytegleich lesbar. `restic check --read-data` las 2/2 Packs ohne Fehler, und alle 12 Dateien wurden byteidentisch aus Snapshot `82539e7c` restauriert.

**Heal fehlgeschlagen:** Nach >900 Sekunden sowie explizitem Root-, Bucket- und Erasure-Set-Deep-Heal fehlten auf **beiden** Ersatzpositionen weiterhin die Shards von `.rustfs.sys/buckets/{ap36-probe,ap36-restic}/.metadata.bin` und `.rustfs.sys/config/iam/format.json`. Die Admin-Aufgaben meldeten `finished` und heilten Nutzobjekte, aber die Systemmetadaten-Luecke blieb; [strukturierte Zustandsevidenz](evidence/2026-11-18-restore-isolated-pair-0-1.json). Ein sauberer restic-Restore ist daher **keine** bestandene Inhalts-**und**-Metadaten-Heilung. Keine weiteren destruktiven Paare als bestanden werten.

**Quellcode-Hypothese, noch nicht durch Rust-Regressionstest bestaetigt:** Bei RustFS Tag `1.0.5` traversiert der Cluster-Root-Heal in `crates/heal/src/heal/task/heal_bucket.rs` Benutzer-Buckets und `.rustfs.sys/pool.bin`, aber nicht die oben fehlenden Systemobjekte. `crates/ecstore/src/set_disk/ops/bucket.rs` filtert `.rustfs.sys` aus der normalen Bucket-Liste; `crates/heal/src/heal/erasure_healer.rs` bindet interne Metadatenreparatur an explizite Ersatz-Targets, die der Admin-Request in `rustfs/src/admin/handlers/heal.rs` nicht setzt. Diese Hypothese erklaert den Root-Deep-Heal-Befund, wurde aber durch den nachfolgenden Ersatzpfad-Test als **nicht hinreichende Diagnose fuer Plattenersatz** eingeordnet: Ein unveraenderter Mount fuehrte den automatischen Replacement-Pfad nicht aus. Kein Backend-/Pin-Wechsel erfolgte. Physischer Host (Kriterium 4) und #33/#34-E2E bleiben getrennt offen.

## Korrigierter Upstream-Ersatzpfad: 28 virtuelle Paare (18.11.2026)

Die Upstream-Implementierung von RustFS 1.0.5 besitzt einen **automatischen Replacement-Pfad bei geaenderter Mountidentitaet**; der erste Versuch mit Inhaltsloeschung auf demselben Mount hatte ihn nicht ausgeloest. Nach Abgleich mit dem GitHub-Quelltext (u.a. PRs rustfs/rustfs#8042 und #8533, `crates/ecstore/src/disk/local.rs` mit Device-/Inode-/Mount-ID) wurde auf denselben acht verifizierten XFS-Mounts eine leere, ausschliesslich #36 gehoerende Schwester-Directory per Bind-Mount ueber die jeweilige `ap36-only`-Endpoint-Directory gelegt. **Keine** fremden Inhalte wurden geloescht; der vorherige #36-Inhalt bleibt unter dem Bind-Mount erhalten. Das unveraenderte gepinnte RustFS-1.0.5-Binary erkannte zwei neue Mountidentitaeten und schloss die zugehoerige automatische Recovery-Generation ab. Die Hauptinstanz auf Port 9110 blieb getrennt; getestet wurde Port 9112.

Die [28-Paar-Ergebnisliste](evidence/2026-11-18-restore-automatic-28-pairs.jsonl) wurde programmatisch auf 28 eindeutige ungeordnete Positionspaare 0..7 geprueft. **28/28** meldeten eine abgeschlossene automatische Recovery-Generation; nach jeder Ersetzung waren die `.metadata.bin`-Shards der beiden #36-Buckets auf beiden Ersatzpositionen vorhanden, `restic check --read-data` bestand, und je Paar wurden vier synthetische 1-MiB-Dateien aus dem unmittelbar vor der Ersetzung committeten Snapshot byteidentisch restauriert (**112/112 Dateien**). Die Instanz blieb danach 8/8 online, EC:2; Recovery-Status lokal `definitive=true`, keine blockierten Records. Der jeweils eigene Snapshot und die Recovery-Task-ID sind je Paar dokumentiert. Die vorherige nicht-destruktive 28er-Startverweigerungsmatrix bleibt ein eigener Teilbefund.

**Restabweichung nicht verstecken:** Auf beiden Ersatzpositionen fehlte nach allen 28 Zyklen weiterhin ein lokaler `config/iam/format.json/xl.meta`-Shard (`iam_format_on_both=false` in 28/28 Zeilen). Die IAM-Funktion war ueber das Set erreichbar, aber die physische Vollstaendigkeit dieses Systemobjekts auf den Ersatzpositionen ist **nicht** belegt. Andere Scanner-/Usage-/interne Shards sind nicht pauschal als vollständig geheilt qualifiziert. Die automatische Recovery meldet `completed` fuer den unterstuetzten Ersatzvertrag, nicht "jede Datei aller System-Namensraeume auf jedem Laufwerk vorhanden". Diese Restabweichung ist gesondert zu bewerten; kein uneingeschraenktes Metadaten-Heal-Praedikat.

**Evidenzgrenze:** Bind-Mounts auf denselben acht bereits eingerichteten LUKS2-/XFS-Platten simulieren eine neue Endpoint-Mountidentitaet. Die 28 Zyklen waren RustFS-Neustarts, **keine 28 VM-Kaltstarts, keine 28 neuen LUKS-/XFS-Formatierungen und keine physischen Laufwerksausfaelle**. Der einmalige VM-Kaltstart mit 0-1 und die Stromunterbrechungstests sind separat zu bewerten. Kriterium 4 (physischer isolierter Host) bleibt offen; #33/#34-E2E ebenfalls. AP36 bleibt deshalb offen.

## Restarbeit Kriterium 2: 28-Paar-Ausfallmatrix

Ziel: alle C(8,2) = 28 Paare von Set-Positionen abdecken. **Dieser urspruengliche Ablauf ist seit dem Zwischenbefund oben gesperrt und darf auf dem gemeinsam genutzten Set nicht fortgesetzt werden.** Nur nach Isolierung eines #36-eigenen Sets und neuer Freigabe des Metadaten-Nachweises je Paar (i, j):

1. **Vorzustand:** Set 8/8 online, restic-Repo pruefbar; frischer restic-Snapshot mit paarspezifischen synthetischen Daten und ein SigV4-Testobjekt (Commit vor der Stoerung).
2. **Kaltstart mit fehlenden Platten:** RustFS gestoppt; beide LUKS2-Container geschlossen und ausgehaengt; VM-Neustart; Serverstart mit ausschliesslich den 6 gemounteten Pfaden -> erwarteter fail-closed-Abbruch (`InconsistentDisk`), je Paar belegt.
3. **Ersetzung beider Slots:** frischer LUKS2-Container mit gleichem Label und Keyfile, XFS, Mount; `format.json` aus derselben Deployment mit `xl.this` = Set-Positions-UUID des jeweiligen Slots (aus `sets[0]` einer gesunden Platte abgeleitet, programmatisch, nicht handkopiert).
4. **Heal:** Serverstart mit 8 Pfaden -> 8/8 online; Rekonstruktion auf den frischen Slots aus den 6 verbliebenen Drives (K=6/M=2-Grenzfall) gemessen.
5. **Restore:** `restic check` (Metadaten), Restore des Paar-Snapshots byteidentisch (SHA256 je Datei), SigV4-Testobjekt bytegleich.

**Geplante Ausfuehrung, derzeit nicht qualifiziert/gesperrt:** automatisierter Treiber auf der VM (root SSH), Zustandsdatei je Paar; der Treiber soll nach jedem Neustart resuemieren. **Mechanik-Anmerkung (getrennt dokumentiert):** der Hypervisor-Entzug der vdisks (Zyklen 1-2 vom 14.11., von Hand ausgefuehrt) wird durch das Schliessen der LUKS2-Container ersetzt - serverperspektivisch identischer Zustand (6/8 gemountete Pfade, leere Mountpoint-Verzeichnisse auf der Systemplatte vda). Der fail-closed-Befund bei echtem Entzug ist positionsunabhaengig in beiden Zyklen belegt und wird je Paar mit der LUKS-Schliessung reproduziert. Renumbering-Effekte betreffen nur Devicenamen; die on-disk LUKS-Labels sind die stabile Identitaet. Kriterien-2-Resultate sind virtuelle Nachweise auf der Lab-VM; physische Resultate (Kriterium 4) bleiben getrennt.

**Sicherheitsvoraussetzungen (verifiziert):** verifizierte Zielidentitaet aller 8 virtuellen Platten (oben) vor jedem Formatier-/LUKS-Schritt; keine Tower-/Host-Platten und keine fremden Daten im Umbau; ausschliesslich synthetische Daten; fremde Labor-Ressourcen (adapter-/qual-Buckets aus #35, src1/src2) duerfen nicht angetastet werden; der obige Zwischenbefund zeigt, dass diese Annahme fuer lokale Shards auf dem gemeinsam genutzten Set verletzt wurde; Zugangsdaten und LUKS-Keyfile 0600 auf der VM, keine Secrets in Logs oder Artefakten.

## Kriterium 4: physischer isolierter Testhost (offenes Gate)

Nicht ausgefuehrt; Nutzerbeschluss noetig. Plan fuer die Spaetere Ausfuehrung:

- Isolierter Testhost mit 8 physischen Platten, RustFS-1.0.5-Pin (`deploy/backends/rustfs-1.0.5-ubos.1.json`), EC:2-Storage-Class.
- Kaltstart mit fehlenden physischen Platten, Ersetzung, Heal und Restore je getestetem Paar; Stichprobe oder vollstaendige Matrix nach Beschluss.
- Trennung der Nachweise: die virtuelle Matrix (dieses Dokument, Lab-VM) und die physischen Resultate werden getrennt dokumentiert; kein gegenseitiger Ersatz.

## E2E-Abhaengigkeiten (nicht still als erledigt behandeln)

- #33 (Rocky-Appliance-Image) in Arbeit: 1 von 4 Abnahmekriterien geprueft; Bündeln und Bootpfade offen.
- #34 (A/B-Update und Rollback) offen: alle Kriterien offen.
- #35 Beta-Gate geschlossen (produktiver Provisionierungslauf am Adapterpfad, CI 166); die physische Ausfallmatrix bleibt separates Hardware-Gate.
- Die Ende-zu-Ende-Abnahme von #36 baut auf deren Stand auf und bleibt offen, bis diese Pakete ihre Nachweise erbracht haben.

## Nachweise und Freigabe

- Nach Fertigstellung der Matrix: Erweiterung des 8er-Set-Nachweisdokuments mit der Paartabelle (28 Zeilen), Evidenzdatei unter `docs/development/evidence/`, Issue-Kommentar mit verifizierten Punkten.
- Issue #36 bleibt offen: Kriterium 4 (physisches Gate) und die E2E-Abhaengigkeiten bleiben offen; keine Produktfreigabe.
