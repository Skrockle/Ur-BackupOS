# Zusätzlicher Storage-Node auf einem Fujitsu CELVIN NAS Q905: Konzept

10. Dezember 2026. Status: **vorgeschlagen** (Konzept, keine Implementierung, keine Betriebsfreigabe). Auslöser: Nutzerwunsch vom 10.12.2026, einen vorhandenen Fujitsu CELVIN NAS Q905 als **Zusatzkapazität** (eigene Daten, kein Replikat) an die Appliance anzubinden; alles CPU-Lastige bleibt auf dem Hauptserver. Betroffen: REQ-STOR-001–004, REQ-DATA-001/002, REQ-JOB-001, REQ-RESTORE-001; SEC-004/007/008/009/011/012/013. Baut auf [RustFS-Primärspeicher](2026-11-14-rustfs-primary-storage.md), [Einrichtung und Ersatz der Datenplatten](2026-12-04-storage-provisioning.md), [REST-Gateway](2026-10-30-rest-repository-gateway.md) und [Zertifikate und Anmeldung](2026-12-06-certificates-and-login.md) auf.

## 1. Hardware: was der Q905 tatsächlich ist

| Merkmal | Wert | Quelle |
| --- | --- | --- |
| Baugleiches Modell | QNAP TS-653 Pro (Fujitsu-Übergang benennt Q905 → TS-653 Pro, QTS 4.4.1) | Fujitsu „CELVIN NAS Transition V3.0“ |
| CPU | Intel Celeron J1900, 4 Kerne, 2,0/2,42 GHz, 10 W, **x86-64 (64 bit), kein ARM** | Intel ARK, QNAP-Datenblatt |
| Befehlssatz | SSE4.2/POPCNT → **x86-64-v2**; kein AVX/AVX2 → **nicht v3**; **kein AES-NI** | Intel ARK |
| RAM | 2 GB DDR3L ab Werk, max. 8 GB (2 × SO-DIMM) | QNAP-Datenblatt |
| Systemflash | 512 MB DOM (enthält QTS bzw. Fujitsu-Firmware) | QNAP-Datenblatt |
| Laufwerke | 6 × SATA 3,5"/2,5" Hot-Swap | QNAP-Datenblatt |
| Netz | 4 × 1 GbE | QNAP-Datenblatt |
| USB | 3 × USB 3.2 Gen 1, 2 × USB 2.0 | QNAP-Datenblatt |

Folgen:

- **Kein ARM-Image nötig.** Der Q905 ist ein gewöhnlicher x86-64-Rechner mit BIOS; ein schlankes Linux wird wie auf einem PC installiert (HDMI + Tastatur, Boot von USB).
- **Rocky Linux 10 läuft dort nicht.** Rocky 10 setzt wie RHEL 10 x86-64-v3 voraus; der J1900 ist v2. Das Gesamtkonzept (§2) verlangt für die Appliance ausdrücklich v3-Hardware, der Node ist daher eine eigene Plattformklasse.
  - **Empfehlung: Rocky Linux 9 Minimal (x86_64, v2), Support bis Mai 2032.** Gleiche Paket-/Werkzeugwelt (dnf, SELinux, systemd, cryptsetup, xfsprogs) wie der Hauptserver, offizielle Builds.
  - Alternative: AlmaLinux 10 in der x86_64_v2-Variante (näher an EL10, aber anderer Distributor und Signaturschlüssel). Erst wählen, wenn EL9 an einer konkreten Stelle nicht reicht.
- **Der Fujitsu-Übergang auf QTS ist nicht nötig.** Er tauscht nur die Herstellerfirmware auf dem DOM; wir ersetzen das Betriebssystem ganz. Das DOM bleibt **unverändert** als Rückweg zu QTS/Fujitsu-Firmware (Bootreihenfolge im BIOS).
- **Systemplatte:** Ein kleiner USB-3-Stick oder besser eine USB-SSD am hinteren Port (A11: wenig Schreiblast; Journal im RAM/begrenzt). So bleiben alle sechs Schächte für Daten frei.
- **RAM auf 8 GB aufrüsten** (2 × 4 GB DDR3L-1333 SO-DIMM, wenige Euro). 2 GB reichen für Betriebssystem + LUKS + XFS, aber nicht mit Reserve für RustFS mit Erasure Coding über sechs Platten (RustFS nennt 1 GB als Testminimum).
- **Kein AES-NI:** LUKS mit `aes-xts` läuft in Software. Vor der Festlegung `cryptsetup benchmark` auf dem Gerät messen; Ziel ist ≥ 120 MB/s gesamt (1 GbE). Reicht AES-XTS nicht, ist `xchacha12,aes-adiantum-plain64` (Adiantum, für CPUs ohne AES-Befehle gebaut) die Alternative. TLS ebenso: TLS 1.3 mit ChaCha20-Poly1305 auf dem Node bevorzugen und den Durchsatz messen.

## 2. XFS und RustFS auf dem Node: ja, aber als eigener Speicherort

Die Frage war, ob der Node einfach dasselbe macht wie der Hauptserver: **XFS + RustFS**. Antwort: **Ja**, mit einer wichtigen Einschränkung.

### Optionen

| Option | Bewertung |
| --- | --- |
| **A. Eigene, unabhängige RustFS-Instanz auf dem Node** (Single-Node-Multi-Disk, je Platte LUKS2 + XFS, EC über die Node-Platten) | **Gewählt.** Gleiche Engine, gleicher S3-Backendadapter, gleiche Qualifikationen (Object Lock, per-Source-IAM, Append-only), der vorhandene Helfer `urbackupos-storage` ist fast unverändert wiederverwendbar. Ausfall des Nodes betrifft nur seine eigenen Repositories. |
| B. Node tritt dem RustFS-Pool des Hauptservers bei (verteilter Modus / zweiter Server-Pool) | **Verworfen.** Verteilte Locks und Quorum über zwei Rechner, Versionen müssen im Gleichschritt laufen, die AP36-Einzelset-Qualifikation gilt nicht mehr, und RustFS verteilt neue Objekte nach freiem Platz statt nach unserer Regel. Ein Node-Ausfall kann so den ganzen Pool beeinträchtigen. |
| C. mdraid-RAID6 + LUKS + XFS + rest-server | Rückfalloption. Sehr leicht (rest-server ist Go, wenige MB RAM) und ausgereift, aber zweiter Speicherpfad neben S3, ohne Object Lock. Nur wählen, wenn A die Ressourcen- oder Stabilitätsgrenze in §6 reißt. |
| D. Eigener Go-Block-/Objektdaemon | **Verworfen.** Das Gesamtkonzept schließt eine eigene RAID-/Speicherengine aus (§1.2); Wartungsaufwand ohne Gewinn. |

### Festlegung für Option A

- **Platten:** je Schacht LUKS2 → XFS → fester Mountpfad, genau wie auf dem Hauptserver (`/mnt/ubos-pool/sN`, Mapper `ubos-sN`), Benennung nur über Seriennummer/WWN.
- **Redundanz:** EC:2 über alle Datenplatten des Nodes (6 Platten → 4+2, 2 beliebige Plattenausfälle wie A09). Mit 4 Platten wäre EC:2 = 2+2 (50 % Nutzmenge). Weniger als 4 Platten: nicht unterstützt.
- **RustFS-Build:** derselbe gepinnte Stand wie auf dem Hauptserver (zurzeit 1.0.7-ubos.2). Zu prüfen: Das Binary muss ohne v3-Befehle laufen (Rust-Standardziel `x86_64-unknown-linux-gnu` ist v1; ein eventuelles `target-cpu` im Upstream-Build wäre ein Blocker) und mit der glibc von EL9 (2.34) starten. Falls nicht: eigener Build-Pin `rustfs-…-ubos.N-v2` mit eigenem Digest.
- **Kein Zusammenführen mit dem Hauptpool:** Der Node ist ein zweiter, getrennter Speicherort mit eigener Kapazität, eigenem Status und eigenem Rettungsbündel.

## 3. Architektur

```mermaid
flowchart LR
  AG[Quellagenten] -- mTLS --> GW[Appliance: Gateway / Jobdienst]
  GW -- S3 über TLS --> L[(RustFS lokal, EC:2 über 8 Platten)]
  GW -- S3 über TLS --> N[(RustFS Node Q905, EC:2 über 6 Platten)]
  GW -- mTLS, typisierte Befehle --> NA[urbackupos-node auf dem Q905]
  NA --> N
```

### 3.1 Rollenverteilung: CPU bleibt beim Hauptserver bzw. bei den Quellen

| Aufgabe | Ort |
| --- | --- |
| Chunking, Deduplizierung, Kompression, Verschlüsselung (restic) | Quelle/Agent bzw. Hauptserver (wie heute) |
| Index, Snapshots, `check`, `prune`, `copy`, Retention, Jobsteuerung, Weboberfläche, Datenbank | Hauptserver |
| Ablage verschlüsselter Objekte, Erasure Coding, Bitrot-Prüfsummen, Heal | Node (RustFS) |
| Platten beobachten, LUKS öffnen, einhängen, SMART, Dienst starten/stoppen | Node (`urbackupos-node`, schmaler Helfer) |

Der Node rechnet also nur Erasure-Coding-Parität, Prüfsummen und LUKS/TLS. Das ist auf einem J1900 bei 1 GbE machbar; der Nachweis gehört in §6.

### 3.2 Protokoll

- **Daten:** S3 über HTTPS (TLS 1.3) vom Hauptserver zur RustFS-Instanz des Nodes. Agenten sprechen **nie** direkt mit dem Node; sie bleiben beim bestehenden mTLS-Einstieg der Appliance, der Speicherort ist eine serverseitige Bindung des Repositorys. Die Firewall des Nodes lässt S3 und den Verwaltungsport nur von der Appliance-Adresse zu.
- **Verwaltung:** kleiner Go-Dienst `urbackupos-node` (root, kein Shellzugang, nur typisierte Operationen nach dem Muster von `urbackupos-storage`: `observe`, `plan`/`apply` für Slots, `unlock`, `mount`, `status`, `rustfs-start/stop`, `bundle`). Gleiches Go-Modul, gleiche strictjson-Eingaben, eigener Prozess. Kein SSH als Produktpfad.
- **Updates:** Node-Pakete kommen aus demselben signierten Updatekanal wie die Appliance; der Hauptserver stößt das Update an und prüft danach Version und Digest. A/B-Slots sind für den Node zunächst nicht vorgesehen (Rückweg: Neuinstallation auf USB-SSD; Daten bleiben auf den Datenplatten).

### 3.3 Anmeldung mit Zertifikaten (#105)

- Der Node wird wie ein Agent per **Einladung** registriert: Einmal-Token in der Weboberfläche, der Node erzeugt seinen Schlüssel lokal, die Zwischen-CA der Appliance stellt ein **Serverzertifikat** (Rolle `storage-node`, SAN = Node-Name/IP) aus.
- Der Hauptserver verbindet sich mit einem eigenen **Clientzertifikat** (Rolle `storage-controller`). Der Node akzeptiert ausschließlich dieses Clientzertifikat aus der Appliance-CA; die CA-Wurzel wird bei der Registrierung gepinnt.
- Erneuerung: Der Hauptserver erneuert das Node-Zertifikat aktiv, solange es gültig ist (der Hauptserver ist die verbindende Seite, nicht der Node). Laufzeit kürzer als die Wartungsfenster, Vorschlag 7 Tage, Erneuerung ab Halbzeit. Abgelaufen = erneute Einladung vor Ort. **Offen:** ob die 24-h-Leaf-Laufzeit der Agenten auch hier gelten soll; bei einem Node, der für Stromsparen tagelang aus sein darf, passt sie nicht.
- Die S3-Zugangsdaten des Nodes (Wartungsidentität und Quellidentitäten) liegen ausschließlich im Vault des Hauptservers; auf dem Node nur in der LUKS-geschützten RustFS-Konfiguration.

### 3.4 Verschlüsselung: der Node sieht nur Chiffretext

- **Inhalt:** restic verschlüsselt und authentisiert jeden Blob, bevor er die Quelle bzw. den Hauptserver verlässt. Repository-Schlüssel kommen nie auf den Node.
- **Transport:** TLS zwischen Hauptserver und Node.
- **Ablage:** LUKS2 je Platte. Die Plattenschlüssel werden **nicht** auf dem Node gespeichert: Nach dem Start fragt der Hauptserver über mTLS den Zustand ab und übergibt jeden Schlüssel per Dateideskriptor an `cryptsetup open` (Netzwerk-Entsperrung). Ein gestohlener oder entsorgter Node enthält damit nur verschlossene Platten. Schlüssel und Header-Backups gehen ins Rettungsbündel der Appliance (#65), mit dem Node-Namen und den Seriennummern im Manifest.
- LUKS ist hier zweite Schicht: Es schützt Metadaten, die restic nicht verbirgt (Bucket-/Quellnamen, Objektgrößen und -zeiten, RustFS-IAM-Konfiguration).

### 3.5 Integrität und Scrubbing

- **RustFS:** Bitrot-Prüfsummen je Shard und Hintergrund-Heal auf dem Node; der Hauptserver liest den Heal-/Laufwerksstatus über die Admin-API mit der Wartungsidentität und zeigt ihn im Speicher-Dashboard unter einem eigenen Speicherort.
- **restic:** `restic check --read-data-subset` regelmäßig vom Hauptserver gegen jedes Repository auf dem Node (rollierende Teilmengen, z. B. 1/12 pro Woche, damit jedes Objekt in einem Vierteljahr einmal gelesen wird). CPU beim Hauptserver, Lesen über das Netz.
- **SMART:** `urbackupos-node status` liefert SMART-Werte; Warnungen erscheinen auf der Übersicht wie lokale Platten.
- Ein grüner RustFS-Status allein ist kein Integritätsnachweis (gleiche Regel wie AP14): maßgeblich ist `restic check` plus Probe-Restore.

### 3.6 Platzierung neuer Daten

- **Einheit ist das restic-Repository (eine Quelle).** Ein Repository liegt immer vollständig auf genau einem Speicherort; es wird nie über Hauptpool und Node verteilt (restic kann kein Repository über zwei Backends spannen, und ein Teilausfall würde jedes Snapshot unlesbar machen).
- Beim Anlegen einer Quelle wählt der Bediener den Speicherort; die Oberfläche schlägt einen vor (freie geschützte Kapazität, Quote). Sinnvolle Faustregel: große, selten zurückgeholte Quellen (Medien, Archive) auf den Node, kleine oder häufig zurückgeholte auf den Hauptpool.
- **Umzug** eines Repositorys zwischen Speicherorten: `restic copy` mit gleichen Chunker-Parametern (läuft auf dem Hauptserver), danach `check --read-data` am Ziel, Umschalten der Bindung, Löschen am alten Ort erst nach Ablauf der Schutzfristen. Kein automatisches Umschichten.
- Quoten je Speicherort; voller Node → Jobs dieser Quellen schlagen mit klarer Meldung fehl, **kein stiller Ausweichpfad** auf den Hauptpool (gleiche Regel wie im REST-Gateway).

### 3.7 Ausfallverhalten

| Fall | Verhalten |
| --- | --- |
| Node aus / nicht erreichbar | Speicherort „offline“. Backups seiner Quellen werden zurückgestellt bzw. schlagen sichtbar fehl; Quellen auf dem Hauptpool laufen weiter. Restore dieser Quellen sagt „Speicherort offline“ und bietet, falls vorhanden, die Archivkopie (USB/S3) an. |
| 1–2 Platten im Node ausgefallen | Weiterbetrieb über EC:2; Ersatz wie AP14 (`plan`/`apply`, Heal, danach `restic check` + Probe-Restore). |
| 3+ Platten oder Node-Hardware defekt | Daten des Nodes sind über den Node nicht mehr lesbar. Platten in einen Ersatzrechner (beliebiges x86-64-Linux mit gleichem RustFS-Pin) einbauen, mit Rettungsbündel öffnen; sonst Wiederherstellung aus den Archiven. |
| Hauptserver aus | Node bleibt verschlossen bzw. unbenutzt; er hat allein keine Funktion. |
| Netzunterbrechung während Upload | Wie heute: Erfolg erst nach bestätigtem Backendabschluss (SEC-012); Wiederholung über Journal/Reconciliation. |

**Wichtig:** Der Node ist Zusatzkapazität, kein Replikat. Seine Daten sind nur gegen Plattenausfälle geschützt, nicht gegen den Verlust des Geräts. Die unabhängigen USB-/S3-Archive (A08) bleiben für diese Quellen Pflicht; ohne Archiv zeigt die Oberfläche eine Warnung.

### 3.8 Strom

Der Node darf nach dem [Energievertrag](2026-10-28-energy-policy.md) schlafen. Der Hauptserver weckt ihn vor einem Job per Wake-on-LAN, entsperrt die Platten und gibt ihn danach wieder frei. Das kommt in einer späteren Stufe; zuerst läuft der Node dauerhaft.

## 4. Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** restic-verschlüsselte Nutzdaten, LUKS-Schlüssel der Node-Platten, S3-Zugangsdaten, Node-Identität, Speicherort-Bindung der Repositories, Archive.
2. **Vertrauensgrenzen:** Agent → Appliance (mTLS, unverändert) → Node (S3/TLS und Verwaltungs-mTLS). Der Node ist für Inhalt nicht vertrauenswürdig (sieht nur Chiffretext, Manipulation wird durch restic-MACs erkannt), wohl aber für Verfügbarkeit.
3. **Angreifer/Fehler:** Kompromittierter Node kann Daten löschen oder zurückhalten, aber nicht lesen oder unbemerkt verändern; erkannt durch `restic check`, begrenzt durch Archive. Diebstahl: Platten ohne Schlüssel (Netzwerk-Entsperrung). Gefälschter Node: Serverzertifikat aus der Appliance-CA ist Pflicht. Kompromittierte Quelle: wie heute nur Append-only auf das eigene Repository; Agenten erreichen den Node nicht. Fehlender Node / voller Node: sichtbarer Fehler, kein Ausweichen.
4. **Rechte/Secrets:** Root nur im Helfer `urbackupos-node`; LUKS-Schlüssel und S3-Credentials nur im Vault des Hauptservers und im Rettungsbündel, nie in argv/Logs; Widerruf über Zertifikatssperre und Rotation der S3-Identitäten.
5. **Datenerhalt:** Commitgrenze unverändert; Object Lock/Append-only wie auf dem Hauptpool zu qualifizieren; Umzug nur mit Prüfung vor Freigabe des alten Ortes.
6. **Wiederherstellung:** Ohne Appliance: Platten + Rettungsbündel + RustFS-Pin + restic-Schlüssel. Ohne Node: Archive.
7. **Alternativen:** verteilter RustFS-Pool (B) wegen gemeinsamer Ausfalldomäne verworfen; rest-server-Variante (C) als Rückfall.
8. **Restrisiken:** EL9 statt EL10 heißt zweite Plattformlinie (Pakete, SELinux-Regeln, Updatekanal). Ein einzelnes Netzteil und ein Mainboard ohne ECC-RAM. RustFS-Ressourcenbedarf auf dem J1900 ist ungemessen. Diese Punkte sperren die Betriebsfreigabe.

## 5. Offene Entscheidungen

1. Betriebssystem: Rocky 9 (empfohlen) oder AlmaLinux 10 v2.
2. Laufzeit des Node-Zertifikats (Vorschlag 7 Tage, aktive Erneuerung durch den Hauptserver).
3. LUKS-Cipher nach Messung: AES-XTS oder Adiantum.
4. Ob der Node von Anfang an schlafen darf oder zuerst dauerhaft läuft (empfohlen: zuerst dauerhaft).

## 6. Nachweisplan (vor jeder Implementierung)

1. **Hardware-Probe:** RAM auf 8 GB, Rocky 9 Minimal von USB-SSD booten, BIOS-Bootreihenfolge und DOM-Rückweg prüfen, `lscpu` (Flags), `cryptsetup benchmark`, Durchsatz `iperf3` zum Hauptserver.
2. **RustFS-Probe:** gepinntes Binary startet auf EL9/J1900 (keine illegal instruction, glibc passt), EC:2 über die Node-Platten, Leerlauf-RSS < 1 GiB, Durchsatz ≥ 100 MB/s schreibend über 1 GbE mit LUKS und TLS, CPU-Last messen.
3. **Funktion:** restic-Backup und Restore über den Hauptserver auf den Node; Object Lock / per-Source-IAM wie auf dem Hauptpool.
4. **Ausfälle:** Node aus während Backup und Restore, Plattenersatz mit Heal, Neustart mit Netzwerk-Entsperrung, Hauptserver-Neustart.
5. Ergebnis: Werte in ein Laborprotokoll unter `docs/development/`; reißt Schritt 2 die Grenzen, Wechsel auf Option C prüfen.

## Quellen

- [Fujitsu: CELVIN NAS Transition V3.0](https://sp.ts.fujitsu.com/dmsp/Publications/public/CELVIN%20NAS%20Transition_V3.0_de.pdf) (Q905 → TS-653 Pro)
- [QNAP TS-653 Pro: Spezifikationen](https://www.qnap.com/en/product/ts-653%20pro/specs)
- [Intel Celeron J1900: Spezifikationen](https://www.intel.com/content/www/us/en/products/sku/78867/intel-celeron-processor-j1900-2m-cache-up-to-2-42-ghz/specifications.html)
- [Rocky-Forum: Prozessoranforderung Rocky 10 (v3)](https://forums.rockylinux.org/t/rhel-10-rocky-linux-10-processor-support/18542)
- [RustFS: Hardwareauswahl](https://docs.rustfs.com/installation/checklists/hardware-selection.html)
