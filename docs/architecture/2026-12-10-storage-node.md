# Zusätzlicher Storage-Node auf einem Fujitsu CELVIN NAS Q905: Konzept

10. Dezember 2026, überarbeitet am selben Tag (Verschlüsselung nur auf dem Hauptserver, Mehrport-Versand). Status: **vorgeschlagen** (Konzept, keine Implementierung, keine Betriebsfreigabe). Auslöser: Nutzerwunsch vom 10.12.2026, einen vorhandenen Fujitsu CELVIN NAS Q905 als **Zusatzkapazität** (eigene Daten, kein Replikat) an die Appliance anzubinden; alles CPU-Lastige bleibt auf dem Hauptserver. Betroffen: REQ-STOR-001–004, REQ-DATA-001/002, REQ-JOB-001, REQ-RESTORE-001; SEC-004/007/008/009/011/012/013. Baut auf [RustFS-Primärspeicher](2026-11-14-rustfs-primary-storage.md), [Einrichtung und Ersatz der Datenplatten](2026-12-04-storage-provisioning.md), [REST-Gateway](2026-10-30-rest-repository-gateway.md) und [Zertifikate und Anmeldung](2026-12-06-certificates-and-login.md) auf.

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
- **RAM auf 8 GB aufrüsten** (2 × 4 GB DDR3L-1333 SO-DIMM, wenige Euro). 2 GB reichen für Betriebssystem + XFS, aber nicht mit Reserve für RustFS mit Erasure Coding über sechs Platten (RustFS nennt 1 GB als Testminimum).
- **Kein AES-NI:** Deshalb liegt **keine Plattenverschlüsselung (LUKS) auf dem Node** (§3.4); alle Verschlüsselung der Daten geschieht vor dem Versand. Übrig bleibt TLS für den Transport: TLS 1.3 mit ChaCha20-Poly1305 (läuft ohne AES-Befehle schnell) und Durchsatz messen (§6).
- **Vier Netzports** werden nicht gebündelt, sondern einzeln mit eigener IP betrieben (§3.3).

## 2. XFS und RustFS auf dem Node: ja, aber als eigener Speicherort

Die Frage war, ob der Node einfach dasselbe macht wie der Hauptserver: **XFS + RustFS**. Antwort: **Ja**, mit einer wichtigen Einschränkung.

### Optionen

| Option | Bewertung |
| --- | --- |
| **A. Eigene, unabhängige RustFS-Instanz auf dem Node** (Single-Node-Multi-Disk, je Platte XFS ohne LUKS, EC über die Node-Platten) | **Gewählt.** Gleiche Engine, gleicher S3-Backendadapter, gleiche Qualifikationen (Object Lock, per-Source-IAM, Append-only), der vorhandene Helfer `urbackupos-storage` ist fast unverändert wiederverwendbar. Ausfall des Nodes betrifft nur seine eigenen Repositories. |
| B. Node tritt dem RustFS-Pool des Hauptservers bei (verteilter Modus / zweiter Server-Pool) | **Verworfen.** Verteilte Locks und Quorum über zwei Rechner, Versionen müssen im Gleichschritt laufen, die AP36-Einzelset-Qualifikation gilt nicht mehr, und RustFS verteilt neue Objekte nach freiem Platz statt nach unserer Regel. Ein Node-Ausfall kann so den ganzen Pool beeinträchtigen. |
| C. mdraid-RAID6 + XFS + rest-server | Rückfalloption. Sehr leicht (rest-server ist Go, wenige MB RAM) und ausgereift, aber zweiter Speicherpfad neben S3, ohne Object Lock. Nur wählen, wenn A die Ressourcen- oder Stabilitätsgrenze in §6 reißt. |
| D. Eigener Go-Block-/Objektdaemon | **Verworfen.** Das Gesamtkonzept schließt eine eigene RAID-/Speicherengine aus (§1.2); Wartungsaufwand ohne Gewinn. |

### Festlegung für Option A

- **Platten:** je Schacht direkt XFS → fester Mountpfad (`/mnt/ubos-pool/sN`), Benennung nur über Seriennummer/WWN. **Kein LUKS** (Begründung §3.4); sonst gleiches Muster wie auf dem Hauptserver.
- **Redundanz:** EC:2 über alle Datenplatten des Nodes (6 Platten → 4+2, 2 beliebige Plattenausfälle wie A09). Mit 4 Platten wäre EC:2 = 2+2 (50 % Nutzmenge). Weniger als 4 Platten: nicht unterstützt.
- **RustFS-Build:** derselbe gepinnte Stand wie auf dem Hauptserver (zurzeit 1.0.7-ubos.2). Zu prüfen: Das Binary muss ohne v3-Befehle laufen (Rust-Standardziel `x86_64-unknown-linux-gnu` ist v1; ein eventuelles `target-cpu` im Upstream-Build wäre ein Blocker) und mit der glibc von EL9 (2.34) starten. Falls nicht: eigener Build-Pin `rustfs-…-ubos.N-v2` mit eigenem Digest.
- **Kein Zusammenführen mit dem Hauptpool:** Der Node ist ein zweiter, getrennter Speicherort mit eigener Kapazität und eigenem Status.

## 3. Architektur

```mermaid
flowchart LR
  AG[Quellagenten] -- mTLS --> GW[Appliance: Gateway / Jobdienst]
  GW -- S3 über TLS --> L[(RustFS lokal, EC:2 über 8 Platten)]
  GW -- "S3 über TLS, 4 Ports parallel" --> N[(RustFS Node Q905, EC:2 über 6 Platten, XFS)]
  GW -- mTLS, typisierte Befehle --> NA[urbackupos-node auf dem Q905]
  NA --> N
```

### 3.1 Rollenverteilung: CPU bleibt beim Hauptserver bzw. bei den Quellen

| Aufgabe | Ort |
| --- | --- |
| Chunking, Deduplizierung, Kompression, Verschlüsselung (restic) | Quelle/Agent bzw. Hauptserver (wie heute) |
| Index, Snapshots, `check`, `prune`, `copy`, Retention, Jobsteuerung, Weboberfläche, Datenbank | Hauptserver |
| Aufteilen der Daten auf die Netzports | Hauptserver (Gateway, §3.3) |
| Ablage verschlüsselter Objekte, Erasure Coding, Bitrot-Prüfsummen, Heal | Node (RustFS) |
| Platten beobachten, einhängen, SMART, Dienst starten/stoppen | Node (`urbackupos-node`, schmaler Helfer) |

Der Node rechnet also nur Erasure-Coding-Parität, Prüfsummen und TLS, keine Verschlüsselung der Ablage. Der Nachweis, wie weit der J1900 damit kommt, gehört in §6.

### 3.1a Große fertige Blöcke

restic arbeitet bereits so, wie es hier gewünscht ist: Es zerlegt, dedupliziert, komprimiert und **verschlüsselt** die Daten vor dem Versand und packt die Ergebnisse in Pack-Dateien. Beim Node kommen also nur fertige, verschlüsselte und authentisierte Blöcke an; ein eigener Block-Daemon ist dafür nicht nötig.

- Für Repositories auf dem Node wird die Pack-Größe hochgesetzt (`--pack-size`, Vorschlag 64 MiB statt Standard 16 MiB; Maximum 128 MiB). Weniger, größere Objekte heißen weniger Anfragen, weniger Metadaten in RustFS und gleichmäßigeres Schreiben auf HDDs.
- Die Pack-Größe ist eine Laufzeitoption des restic-Aufrufs und wird über das Quellprofil gebunden; vorhandene Packs bleiben gültig.

### 3.2 Protokoll

- **Daten:** S3 über HTTPS (TLS 1.3) vom Hauptserver zur RustFS-Instanz des Nodes. Agenten sprechen **nie** direkt mit dem Node; sie bleiben beim bestehenden mTLS-Einstieg der Appliance, der Speicherort ist eine serverseitige Bindung des Repositorys. Die Firewall des Nodes lässt S3 und den Verwaltungsport nur von der Appliance-Adresse zu.
- **Verwaltung:** kleiner Go-Dienst `urbackupos-node` (root, kein Shellzugang, nur typisierte Operationen nach dem Muster von `urbackupos-storage`: `observe`, `plan`/`apply` für Slots, `mount`, `status`, `rustfs-start/stop`). Gleiches Go-Modul, gleiche strictjson-Eingaben, eigener Prozess. Kein SSH als Produktpfad.
- **Updates:** Node-Pakete kommen aus demselben signierten Updatekanal wie die Appliance; der Hauptserver stößt das Update an und prüft danach Version und Digest. A/B-Slots sind für den Node zunächst nicht vorgesehen (Rückweg: Neuinstallation auf USB-SSD; Daten bleiben auf den Datenplatten).

### 3.3 Mehrere Netzports statt LACP

Statt die vier 1-GbE-Ports zu bündeln, verteilt der Hauptserver die Arbeit selbst auf mehrere Verbindungen:

- **Jeder Port eine eigene IP.** Am einfachsten je Port ein eigenes kleines Netz (vier /30- oder /29-Netze bzw. VLANs). Der Hauptserver braucht entsprechend genug Bandbreite zum Switch (2,5 oder 10 GbE) oder eigene Ports.
- **RustFS lauscht auf allen vier Adressen.** Jede Adresse ist ein gleichwertiger Zugang zur selben Instanz; RustFS selbst merkt davon nichts.
- **Das Gateway der Appliance hält eine Liste von Endpunkten** (die vier IPs mit demselben Zertifikat, alle IPs als SAN) und einen Pool von Verbindungen je Endpunkt. Jede S3-Anfrage (ein Pack = ein PUT) geht über die nächste freie Verbindung, reihum über die Ports. Ein Pack wird nie aufgeteilt; Parallelität entsteht durch mehrere Packs gleichzeitig (restic `-o s3.connections`, Vorschlag 8).
- **Ausfall eines Ports:** Der Endpunkt wird nach Fehlern für eine Weile gesperrt, die Anfrage auf einem anderen Port wiederholt (S3-PUTs eines Packs sind wiederholbar, Erfolg erst nach bestätigtem Abschluss, SEC-012). Das ersetzt die Failover-Funktion von LACP ohne Switch-Konfiguration.
- **Rückweg (Restore, Lesen):** Liegen mehrere IPs im selben Netz, braucht der Node Policy-Routing je Quell-IP und `arp_ignore=1`/`arp_announce=2`, damit Antworten über denselben Port zurückgehen. Getrennte Netze je Port vermeiden das; deshalb sind sie die Empfehlung.
- Restore liest ebenfalls parallel über alle Ports; der Gewinn hängt dort vor allem an der Plattenleistung.

**Erwartung, ehrlich:** 4 × 1 GbE sind rund 450 MB/s. Ob der J1900 TLS, Erasure Coding (4+2 → 1,5-fache Schreibmenge) und Bitrot-Hashes in dieser Höhe schafft, ist ungewiss; realistisch ist ein Ziel von 200–300 MB/s. Der Messplan in §6 klärt, ob zwei oder vier Ports sinnvoll sind.

### 3.3a Anmeldung mit Zertifikaten (#105)

- Der Node wird wie ein Agent per **Einladung** registriert: Einmal-Token in der Weboberfläche, der Node erzeugt seinen Schlüssel lokal, die Zwischen-CA der Appliance stellt ein **Serverzertifikat** (Rolle `storage-node`, SAN = Node-Name/IP) aus.
- Der Hauptserver verbindet sich mit einem eigenen **Clientzertifikat** (Rolle `storage-controller`). Der Node akzeptiert ausschließlich dieses Clientzertifikat aus der Appliance-CA; die CA-Wurzel wird bei der Registrierung gepinnt.
- Erneuerung: Der Hauptserver erneuert das Node-Zertifikat aktiv, solange es gültig ist (der Hauptserver ist die verbindende Seite, nicht der Node). Laufzeit kürzer als die Wartungsfenster, Vorschlag 7 Tage, Erneuerung ab Halbzeit. Abgelaufen = erneute Einladung vor Ort. **Offen:** ob die 24-h-Leaf-Laufzeit der Agenten auch hier gelten soll; bei einem Node, der für Stromsparen tagelang aus sein darf, passt sie nicht.
- Die S3-Zugangsdaten des Nodes (Wartungsidentität und Quellidentitäten) liegen im Vault des Hauptservers; auf dem Node nur in der RustFS-Konfiguration. Sie gelten ausschließlich für diesen Node; ein Dieb kann damit nichts erreichen, was er mit den Platten nicht ohnehin hätte.

### 3.4 Verschlüsselung nur auf dem Hauptserver: der Node sieht nur Chiffretext

- **Inhalt:** restic verschlüsselt und authentisiert jeden Blob (AES-256 + Poly1305-MAC), bevor er die Quelle bzw. den Hauptserver verlässt. Repository-Schlüssel kommen nie auf den Node.
- **Transport:** TLS zwischen Hauptserver und Node (Pflicht nach SEC-004, auch wenn der Inhalt schon verschlüsselt ist: TLS schützt Zugangsdaten und Anfragen).
- **Ablage:** **kein LUKS auf dem Node.** Der J1900 hat kein AES-NI; die Plattenverschlüsselung würde dort nur CPU kosten, ohne den Inhalt besser zu schützen.

Was das bei Diebstahl oder Entsorgung des Nodes bedeutet:

| Auf den Platten | Lesbar für einen Dieb? |
| --- | --- |
| Dateiinhalte, Dateinamen, Verzeichnisbäume | Nein (restic-verschlüsselt, Schlüssel nur auf Hauptserver/im Vault) |
| Anzahl, Größe und Zeitstempel der Pack-Objekte | Ja: grob, wie viel wann gesichert wurde |
| Bucket-Namen | Ja → deshalb **nur undurchsichtige IDs** als Bucketnamen, keine Rechner- oder Quellnamen |
| RustFS-Konfiguration und Zugangsdaten | Ja, aber nur für diesen Node gültig |

Gegenüber der ersten Fassung (Netzwerk-Entsperrung von LUKS) fällt damit ein ganzer Ablauf weg: kein Schlüsseltransport beim Start, keine Plattenschlüssel im Rettungsbündel, der Node kommt nach einem Neustart ohne Hauptserver hoch. Der Schutz des Inhalts ist gleich, weil die Schlüssel ohnehin nie auf dem Node waren. Für die Rettung braucht man nur noch die Platten, den RustFS-Pin und den restic-Schlüssel.

### 3.5 Integrität und Scrubbing

- **Alles ohne Klartext:** Jede Prüfung arbeitet auf Chiffretext. Eine Veränderung eines Packs fällt spätestens an der restic-MAC auf; der Node muss dafür nichts entschlüsseln.
- **RustFS:** Bitrot-Prüfsummen je Shard (über den Chiffretext) und Hintergrund-Heal auf dem Node; der Hauptserver liest den Heal-/Laufwerksstatus über die Admin-API mit der Wartungsidentität und zeigt ihn im Speicher-Dashboard unter einem eigenen Speicherort.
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
| Node-Hardware defekt | Platten in einen Ersatzrechner (beliebiges x86-64-Linux mit gleichem RustFS-Pin) einbauen und RustFS dort starten; kein Schlüssel nötig. |
| 3+ Platten defekt | Daten des Nodes verloren; Wiederherstellung aus den Archiven. |
| Hauptserver aus | Node läuft weiter, wird aber nicht benutzt; er hat allein keine Funktion. |
| Ein Netzport oder Kabel defekt | Gateway sperrt den Endpunkt und nutzt die übrigen Ports; Durchsatz sinkt, Betrieb läuft weiter. |
| Netzunterbrechung während Upload | Wie heute: Erfolg erst nach bestätigtem Backendabschluss (SEC-012); Wiederholung über Journal/Reconciliation. |

**Wichtig:** Der Node ist Zusatzkapazität, kein Replikat. Seine Daten sind nur gegen Plattenausfälle geschützt, nicht gegen den Verlust des Geräts. Die unabhängigen USB-/S3-Archive (A08) bleiben für diese Quellen Pflicht; ohne Archiv zeigt die Oberfläche eine Warnung.

### 3.8 Strom

Der Node darf nach dem [Energievertrag](2026-10-28-energy-policy.md) schlafen. Der Hauptserver weckt ihn vor einem Job per Wake-on-LAN und gibt ihn danach wieder frei. Das kommt in einer späteren Stufe; zuerst läuft der Node dauerhaft.

## 4. Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** restic-verschlüsselte Nutzdaten, Repository-Schlüssel (nur Hauptserver/Vault), S3-Zugangsdaten, Node-Identität, Speicherort-Bindung der Repositories, Archive.
2. **Vertrauensgrenzen:** Agent → Appliance (mTLS, unverändert) → Node (S3/TLS und Verwaltungs-mTLS). Der Node ist für Inhalt nicht vertrauenswürdig (sieht nur Chiffretext, Manipulation wird durch restic-MACs erkannt), wohl aber für Verfügbarkeit.
3. **Angreifer/Fehler:** Kompromittierter Node kann Daten löschen oder zurückhalten, aber nicht lesen oder unbemerkt verändern; erkannt durch `restic check`, begrenzt durch Archive. Diebstahl: nur Chiffretext und Mengenmetadaten (§3.4), keine Schlüssel. Gefälschter Node: Serverzertifikat aus der Appliance-CA ist Pflicht. Kompromittierte Quelle: wie heute nur Append-only auf das eigene Repository; Agenten erreichen den Node nicht. Fehlender Node / voller Node: sichtbarer Fehler, kein Ausweichen.
4. **Rechte/Secrets:** Root nur im Helfer `urbackupos-node`; Repository-Schlüssel nie auf dem Node; S3-Credentials im Vault des Hauptservers, nie in argv/Logs; Widerruf über Zertifikatssperre und Rotation der S3-Identitäten.
5. **Datenerhalt:** Commitgrenze unverändert; Object Lock/Append-only wie auf dem Hauptpool zu qualifizieren; Umzug nur mit Prüfung vor Freigabe des alten Ortes.
6. **Wiederherstellung:** Ohne Appliance: Platten + RustFS-Pin + restic-Schlüssel. Ohne Node: Archive.
7. **Alternativen:** verteilter RustFS-Pool (B) wegen gemeinsamer Ausfalldomäne verworfen; rest-server-Variante (C) als Rückfall. LUKS auf dem Node verworfen (Kosten ohne Inhaltsgewinn, §3.4). LACP verworfen zugunsten Mehrport-Versand im Gateway (§3.3). Erasure Coding auf dem Hauptserver statt im Node verworfen: das wäre eine eigene Speicherengine (Gesamtkonzept §1.2).
8. **Restrisiken:** EL9 statt EL10 heißt zweite Plattformlinie (Pakete, SELinux-Regeln, Updatekanal). Ein einzelnes Netzteil und ein Mainboard ohne ECC-RAM. Mengenmetadaten (Objektgrößen/-zeiten) sind ohne LUKS für einen Dieb sichtbar. RustFS-Ressourcenbedarf auf dem J1900 ist ungemessen. Diese Punkte sperren die Betriebsfreigabe.

## 5. Offene Entscheidungen

1. Betriebssystem: Rocky 9 (empfohlen) oder AlmaLinux 10 v2.
2. Laufzeit des Node-Zertifikats (Vorschlag 7 Tage, aktive Erneuerung durch den Hauptserver).
3. Netzaufbau für die vier Ports: getrennte Netze je Port (empfohlen) oder ein Netz mit Policy-Routing; und ob der Hauptserver dafür genug Bandbreite zum Switch hat.
4. Ob der Node von Anfang an schlafen darf oder zuerst dauerhaft läuft (empfohlen: zuerst dauerhaft).

## 6. Nachweisplan (vor jeder Implementierung)

1. **Hardware-Probe:** RAM auf 8 GB, Rocky 9 Minimal von USB-SSD booten, BIOS-Bootreihenfolge und DOM-Rückweg prüfen, `lscpu` (Flags).
2. **CPU-Grenzen einzeln:** `openssl speed -evp chacha20-poly1305` und `aes-256-gcm` (TLS je Kern), Plattendurchsatz je HDD mit `fio` (sequentiell, 64-MiB-Blöcke), RustFS-EC-Kodierung über die Admin-Metriken.
3. **Netz einzeln und parallel:** `iperf3` je Port, dann alle vier Ports gleichzeitig (vier Server-Instanzen auf dem Node). Erwartung ~110 MB/s je Port.
4. **RustFS-Probe:** gepinntes Binary startet auf EL9/J1900 (keine illegal instruction, glibc passt), EC:2 über die Node-Platten, Leerlauf-RSS < 1 GiB.
5. **Ende-zu-Ende-Durchsatz** mit restic (`--pack-size 64`) über TLS: 1, 2 und 4 Ports, jeweils 4/8/16 Verbindungen. Ziel: ≥ 200 MB/s schreibend mit 4 Ports; notiert werden MB/s, CPU-Last des Nodes je Kern und welcher Teil (TLS, EC, Platten) zuerst sättigt.
6. **Funktion:** restic-Backup und Restore über den Hauptserver auf den Node; Object Lock / per-Source-IAM wie auf dem Hauptpool.
7. **Ausfälle:** Kabel eines Ports ziehen während eines Backups (Weiterlauf ohne Fehler), Node aus während Backup und Restore, Plattenersatz mit Heal, Neustart von Node und Hauptserver.
8. Ergebnis: Werte in ein Laborprotokoll unter `docs/development/`; reißt Schritt 4 oder 5 die Grenzen, Wechsel auf Option C prüfen.

## Quellen

- [Fujitsu: CELVIN NAS Transition V3.0](https://sp.ts.fujitsu.com/dmsp/Publications/public/CELVIN%20NAS%20Transition_V3.0_de.pdf) (Q905 → TS-653 Pro)
- [QNAP TS-653 Pro: Spezifikationen](https://www.qnap.com/en/product/ts-653%20pro/specs)
- [Intel Celeron J1900: Spezifikationen](https://www.intel.com/content/www/us/en/products/sku/78867/intel-celeron-processor-j1900-2m-cache-up-to-2-42-ghz/specifications.html)
- [Rocky-Forum: Prozessoranforderung Rocky 10 (v3)](https://forums.rockylinux.org/t/rhel-10-rocky-linux-10-processor-support/18542)
- [RustFS: Hardwareauswahl](https://docs.rustfs.com/installation/checklists/hardware-selection.html)
- [restic: Pack-Größe (`--pack-size`)](https://restic.readthedocs.io/en/stable/047_tuning_backup_parameters.html)
