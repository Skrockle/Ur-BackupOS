# Ur-BackupOS: technisches Gesamtkonzept 1.0

Stand: 25. Oktober 2026. Status: ausgearbeitetes technisches Sollkonzept zur fachlichen Freigabe. Keine Implementierung und kein behaupteter Machbarkeits-, Leistungs- oder Produktionsnachweis.

**Vorrangige Nutzerkorrektur vom 25. Oktober:** Eine zusammenhängende eigene Go-Codebasis und native Appliance-Systemdienste sind verbindlich. Der unten noch beschriebene PBS-/Podman-/OCI-Pfad ist überholt und für weitere Implementierung gesperrt; es wird keine zusätzliche Debian-VM als Ersatz eingeführt. PBS nativ auf Rocky ist noch nicht qualifiziert, ein Go-Nachbau der Backupengine ist nicht beauftragt. Eigener Go-Kern und versionierte Fremdengines bleiben getrennte Verantwortlichkeiten. Der [aktuelle Anforderungskatalog](../../requirements/software-requirements.md) hat Vorrang, bis die betroffenen Backend-, Paket- und Recoveryabschnitte gemeinsam überarbeitet sind. Auf neuen Nutzerauftrag hat der native GitHub-Entwicklungsupdater jetzt Vorrang.

Dieses Dokument ist die maßgebliche Architekturgrundlage. Es ersetzt die offenen Architekturvarianten des [Gesamtentwurfs vom 24. Oktober](2026-10-24-ur-backupos-design.md). Nutzeranforderungen, gewählte technische Entscheidungen und noch auszuführende Freigabetests werden ausdrücklich unterschieden. Technische Entscheidungen sind begründete Festlegungen dieses Konzepts, keine nachträglich behaupteten Nutzerzusagen.

Der [Anforderungskatalog](../../requirements/software-requirements.md) konkretisiert die Abnahme. [Sicherheitsanforderungen](../../security/security-requirements.md) und [Agentenleitfaden](../../development/agent-guide.md) gelten für jede weitere Änderung. Jede neue oder geänderte Architekturentscheidung benötigt vor Umsetzung eine Sicherheitsbewertung nach der [Entscheidungsvorlage](../../architecture/decision-template.md); bestehende Entscheidungen werden bei Berührung nachgeprüft.

## 1. Genügt das Lastenheft?

Ja, für eine Zielarchitektur und eine anschließende Implementierungsplanung. Feststehen Zweck, Rocky-Host, Quelltypen, inkrementeller Regelbetrieb, zwei tolerierbare Datenplattenausfälle, Verschlüsselung, USB-/S3-Archive, ein gemeinsames UI und geringer Leerlaufverbrauch. Eine große Debian-VM soll nicht betrieben werden. Windows-Komplettrestore auf Ersatzhardware folgt später optional.

Es fehlen keine grundlegenden Produktentscheidungen, die das Schreiben dieses Konzepts blockieren. Für eine verbindliche Dimensionierung und konkrete Installation werden noch Inventar und Betriebsziele benötigt: Host-/Datenbankversionen, Datenvolumen und Änderungsrate, Hardware, zulässige Unterbrechungen, RPO/RTO und S3-Anbieter. Diese Werte werden vor Installation aufgenommen; unten stehen transparente Planungswerte, keine erfundenen Kundenvorgaben.

Ein Konzept kann die Architektur festlegen und trotzdem technische Freigaben verlangen. Ein bestandener Test darf später die Unterstützung einer konkreten Kombination bestätigen; ein fehlgeschlagener Test darf nicht durch stillen Wechsel zu einer anderen Architektur oder geringeren Schutzwirkung umgangen werden.

### 1.1 Verbindliche Anforderungen aus dem Gespräch

| ID | Anforderung |
| --- | --- |
| A01 | Rocky Linux als Appliance-Host; kein TrueNAS-Fork. |
| A02 | Ein uniformes UI für Speicher, Netzwerk, System, Backup, Aufbewahrung und Restore. |
| A03 | Vorhandene Komponenten dürfen vollständig ersetzt werden, wenn ihre Oberfläche nicht konsistent integrierbar ist. |
| A04 | Dateisicherung, Proxmox, Unraid-VMs, Docker-Anwendungen und PostgreSQL/MariaDB/MySQL. |
| A05 | Inkrementeller Regelbetrieb; Quelllesen, Übertragung und zusätzliche Speicherung getrennt messen. |
| A06 | Verbindliche Deduplizierung und Kompression für kleine und große Datenbestände; Ausführung und Deduplizierungsbereich müssen sichtbar sein. |
| A07 | Überwiegend 2,5-/10-Gbit-LAN; LACP und eine Failover-Option. |
| A08 | Unabhängige Archive auf rotierenden USB-Platten und S3. |
| A09 | Zwei beliebige physische Datenplattenausfälle tolerieren; gemischte Größen nachvollziehbar planen. |
| A10 | Verbindliche Verschlüsselung bei Transport und Ablage einschließlich USB/S3, nachvollziehbare Aufbewahrung, Prüfungen und getestete Schlüssel-/Datenrettung. |
| A11 | USB- oder internes Bootmedium mit geringem Schreibaufkommen. |
| A12 | Keine große Debian-VM und geringer Ressourcenverbrauch im Leerlauf. |
| A13 | Installations-, Wartungs- und Updatekonzept für alle Komponenten, besonders Unraid. |
| A14 | Physische Windows-Komplettimages später optional. |
| A15 | Weitere Quellclients sind fest einzuplanen; macOS auf Apple Silicon und Intel ist eine verbindliche spätere Zielplattform. |
| A16 | Eine gemeinsame Programmiersprache und ein einheitliches Wartungsmodell für selbst entwickelte Komponenten; Go ist verbindlich, Plattform- und Browserausnahmen sind eng begrenzt. |
| A17 | Sicherheit muss bei jeder Architekturentscheidung und Implementierung bewertet werden; Datenerhalt, Vertraulichkeit und geprüfte Wiederherstellbarkeit sind verbindliche Kriterien. |
| A18 | Prometheus-Monitoring mit offiziellem Node Exporter für das System und ergänzenden Backup-/Archiv-/Restoremetriken von Anfang an einplanen. |
| A19 | Ergänzung vom 26. Oktober 2026: QNAP-NAS müssen als Sicherungsquellen unterstützt werden; QTS und QuTS hero erhalten eigene qualifizierte Backup-/Restoreprofile. |

### 1.2 Umfang und Grenzen

Die Appliance speichert und verwaltet Sicherungen anderer Systeme. Sie betreibt keine Benutzer-VMs, Datenbanken oder beliebigen Benutzercontainer. Ein interner PBS-Dienstcontainer ist ein Sicherungsdienst. Optionale SMB3-Dateifreigaben liegen in getrennten Volumes; sie werden nicht als aktiver VM-/Datenbankspeicher angeboten. NFS und weitere NAS-Protokolle sind Erweiterungen.

Nicht Bestandteil der ersten Version: eigene RAID-/Dateisystem-/Krypto-/Deduplizierungsengine, eigene PBS-Protokollimplementierung, beliebige Laufwerksentfernung oder Poolverkleinerung, Hardwareunabhängigkeit ohne Testmatrix, echtes Hochverfügbarkeitscluster und universeller Bare-Metal-Restore. Betriebssicherheit hat Vorrang vor einem möglichst großen Funktionsmenü.

## 2. Festgelegte Zielarchitektur

| Bereich | Festlegung | Begründung |
| --- | --- | --- |
| Host | Rocky Linux 10.x, erste Qualifikation gegen 10.1; x86-64-v3-kompatible Hardware. | Bekannter Enterprise-Host; konkrete Treiber-/CPU-Prüfung bei Installation. |
| Produktoberfläche | Go-Handler und serverseitige HTML-Templates, gemeinsame HTML-/CSS-Komponenten, eingebettete Assets; kleines Browser-JavaScript für Interaktion. | Einheitliche Gestaltung und gemeinsamer Anwendungsbuild mit der Steuerung. |
| Eigene Dienste/Clients | Go für Controller, Agenten, Helper, Adapter, CLI sowie Update-/Recoverylogik; versionierte APIs und persistente Aufträge. | Gemeinsame Codebasis und Wartung einschließlich späterer macOS-Clients. |
| Verwaltungsdatenbank | SQLite auf lokalem persistentem Speicher, WAL und `synchronous=FULL`. | Eine Appliance, ein koordinierter Schreibdienst, kein zusätzlicher DB-Server. |
| Dateidaten/Artefakte | restic mit Repositoryformat 2; rest-server als Empfangsdienst. | Vorhandene Deduplizierung, Kompression, Verschlüsselung und native Archivkopien. |
| Proxmox | PBS 4.2.x in einem von uns gepflegten OCI-Dienstcontainer. | Native Proxmox-Sicherung ohne VM, eigenen Kernel oder Rocky-Portierung der PBS-Pakete. |
| Containerbetrieb | Podman/Quadlet auf der Appliance; systemd verwaltet Start, Ende und Ressourcen. | Kein zusätzlicher Docker-Daemon auf der Appliance nötig. |
| Unraid | Kleines eigenes Plugin installiert und startet den nativen Host-Agenten samt eng begrenztem Helper. | Hostintegration für libvirt, Docker und Wiederanlauf. |
| Datenbankwerkzeuge | Passende native Tools in signierten, kurzlebigen OCI-Hilfscontainern. | Versionen an Quellserver binden und Konflikte zwischen Toolversionen vermeiden. |
| Archive | Native restic-Kopien bzw. native PBS-Syncs in separate Ziele. | Eigenständige Aufbewahrung und Rettung ohne verschachtelte Backupformate. |
| Monitoring | Offizieller Node Exporter als Hostdienst; eigene Go-Fachmetriken, geschütztes Scraping durch externen Prometheus. | Hostzustand und tatsächliche Backup-/Archiv-/Restorefrische getrennt überwachen, ohne lokalen Monitoringstack als Pflichtdienst. |

Cockpit wird nicht Teil der ausgelieferten Produktoberfläche. Kopia und UrBackup sind keine Pflichtdienste. UrBackup kann später als separater Imageadapter ergänzt werden. Diese Entscheidungen lösen die Varianten des alten Entwurfs ab; es läuft nicht vorsorglich jede diskutierte Engine parallel.

Die genaue Patchversion jedes Pakets und jedes Image-Digests steht im getesteten Release-Manifest. Ein Konzept braucht dafür keine dauerhaft gültige Liste heutiger Patchnummern. Versionswechsel erfolgen nach Abschnitt 14 und nicht durch ungeprüftes Folgen von `latest`.

### 2.1 Verbindliche Sprach- und Wartungsregel

Die [Sprachentscheidung vom 25. Oktober](../../architecture/2026-10-25-language-policy.md) gilt für alle eigenen Komponenten. Sie ersetzt die vorherige React-/TypeScript-Festlegung. Go ist die gemeinsame Anwendungssprache; zunächst bleiben alle eigenen Programme in einem Go-Modul. Unterschiedliche Rechte und Plattformen erhalten getrennte Prozesse bzw. Plattformadapter, keine unabhängig nachgebauten Anwendungskerne.

Das gemeinsame UI nutzt Go-Templates und eingebettete HTML-/CSS-/Browserdateien. Browser-JavaScript enthält nur Interaktion, keine maßgebliche Backup-, Berechtigungs-, Aufbewahrungs- oder Updateentscheidung. Eine Node-/npm-Anwendungstoolchain entfällt. Unraid-Plugin und Betriebssystempakete enthalten nur notwendige Installations-/Startintegration; die eigentliche Logik bleibt im Go-Agenten. Neue produktive Sprachen und technisch nötige native SDK-Brücken müssen vor ihrer Einführung als Architekturänderung mit Pflege- und Testumfang begründet werden.

Unveränderte Fremdkomponenten wie PBS, SQLite und native DB-Werkzeuge behalten ihre Upstreamimplementierung. Sprachvereinheitlichung ist kein Anlass, bewährte Backup- oder Kryptoverfahren neu zu implementieren. Gemeinsame Go-Prüfungen und Releasewerkzeuge gelten für den eigenen Code; native Client- und Restoretests bleiben zusätzlich erforderlich.

```mermaid
flowchart LR
  UI[Gemeinsames Web-UI] --> CTRL[Controller / Jobdienst]
  CTRL --> DB[(SQLite und Konfiguration)]
  CTRL --> EX[Privilegierter Host-Executor]
  CTRL --> AG[Quellagenten]
  AG --> REST[rest-server / restic-Repositories]
  PVE[Proxmox VE] --> PBS[PBS-Dienstcontainer]
  CTRL --> PBS
  REST --> RC[Native restic-Kopie]
  PBS --> PS[Native PBS-Synchronisierung]
  RC --> USB[USB-Archive]
  RC --> S3[S3-Archive]
  PS --> USB
  PS --> S3
```

Nutzdaten passieren weder Browser noch Verwaltungsdatenbank. Der Controller sendet Aufträge und sammelt Ergebnisse. Native Backends führen die Datensicherung aus. Fortschritt und Jobidentitäten werden in unsere Begriffe übersetzt; für keinen Standardablauf wird eine fremde Weboberfläche benötigt.

## 3. Dienste, Datenhaltung und Leerlaufbudget

### 3.1 Dauerhafte und bedarfsgesteuerte Komponenten

Dauerhaft laufen nur HTTPS-Einstieg, Controller/Jobdienst, kleiner Host-Executor, rest-server, Node Exporter und bei aktivierter Proxmox-Funktion die notwendigen PBS-Dienste. Der Produktmetriklistener ist Teil des Controllers; Prometheus/Alertmanager und optional Grafana laufen zunächst extern. SQLite läuft innerhalb des Controllers. PBS wird auf Appliances ohne Proxmox-Aufträge nicht gestartet. Sicherung, Verifikation, GC, Restoretests und Datenbank-Hilfscontainer werden gezielt ausgeführt; im Leerlauf gibt es keine dauerhaft gestarteten Testdatenbanken oder Test-VMs.

Der Unraid-Agent hält eine ausgehende authentifizierte Verbindung bzw. einen Long-Poll zur Appliance. Ein abgelehnter oder unerreichbarer Server führt zu begrenztem exponentiellem Wiederverbinden. Inventar wird ereignisorientiert oder höchstens minütlich aktualisiert. Fortschrittsmeldungen werden gebündelt; es gibt keinen Datenbankeintrag pro Chunk und keine Vollscans im Leerlauf.

### 3.2 Entwicklungsbudgets, die gemessen werden müssen

| Komponente | Ziel im Leerlauf, ohne Dateisystemcache | Verhalten unter Last |
| --- | --- | --- |
| Oberfläche, Controller, Empfangsdienst, Executor und Node Exporter zusammen | höchstens 512 MiB residenter Prozessspeicher | Begrenzte Worker und Warteschlangen; vorgesehene Monitoringabfragen mitmessen. |
| PBS-Dienstcontainer | höchstens 1 GiB nicht ohne Weiteres zurückgewinnbarer Speicher | Startbudget bis 4 GiB, anhand Datastore-/GC-Größe qualifizieren. |
| Unraid-Agent einschließlich Helper | höchstens 64 MiB | restic und Hilfswerkzeuge werden separat budgetiert. |
| Zusatzdienste der Appliance insgesamt | unter 1 % eines CPU-Kerns im Mittel über 10 Minuten ohne offene UI-Sitzung | Wartungsjobs zählen ausdrücklich als Lastbetrieb. |

Das sind Abnahmekriterien, keine bereits gemessenen Werte. Prozess-RSS, cgroup-Speicher, zurückgewinnbarer Cache und CPU-Zeit werden getrennt ausgewiesen. Container reservieren hier keine festen VM-RAM-Blöcke. Ein Container ist trotzdem kein Beweis niedrigen Verbrauchs. Die elektrische Leistungsaufnahme wird am Gesamtsystem gemessen; Laufwerke, NICs und Hostkernel bleiben relevante Verbraucher.

Referenzhardware für die Entwicklung: mindestens 16 GiB RAM, vorzugsweise 32 GiB, vier oder mehr moderne CPU-Kerne, acht Daten-HDDs sowie gespiegelte SSDs für Dienstedaten. Eine kleinere Konfiguration ist erst nach eigener Qualifikation unterstützt. Leerlaufbudgets dürfen bei Lastmessungen nicht als harte, zu OOM führende Limits missverstanden werden; Admission Control reserviert Speicher vor Jobstart.

### 3.3 Prometheus und Node Exporter

Die [Monitoringentscheidung](../../architecture/2026-10-25-prometheus-monitoring.md) legt einen unabhängigen nativen Node Exporter für Hostmetriken und einen eigenen Go-Fachmetrikendpunkt für Backups, Archive, Prüfungen und Restoretests fest. Externer Prometheus fragt beide über einen auf das Managementnetz begrenzten mTLS-Zugang ab. Der Monitoringzugang hat keine Backup-, Lösch- oder Schlüsselrechte; Labels enthalten keine Secrets, Nutzdatenpfade oder unbeschränkten Jobkennungen.

Fachmetriken unterscheiden Backendabschluss, verfügbaren Quell-Wiederherstellungszeitpunkt, externe Kopie, Inhaltsprüfung und praktischen Restoretest. Datenfrische, fehlende/ungültige Werte und nie erfolgreiche Aufträge werden explizit überwacht. Scrapes lösen keine Scans, Backupjobs oder Repositorywartung aus. Node Exporter zählt zum Kerndienstbudget; Messungen erfolgen mit vorgesehenen Scrapes. Monitoringausfall darf Sicherung und Restore nicht blockieren. Prometheus/Alertmanager und optionale Grafana-Dashboards sind externe Integrationen; die Produktverwaltung bleibt in der gemeinsamen UI.

## 4. Speicheraufbau und Fehlerdomänen

### 4.1 Datenpool

Der Datenpfad lautet: physische Platten → verwaltete GPT-Bereiche → Linux-md-RAID6-Gruppen → LUKS2 pro Gruppe → LVM-VG → begrenzter Thin-Pool → getrennte LVs mit XFS. Ein LV gehört entweder dem restic-, PBS- oder SMB-Bereich. Repositories werden niemals als frei beschreibbare NAS-Freigabe exportiert.

Gemischte Plattengrößen werden in Kapazitätsstufen geplant. Eine RAID6-Gruppe enthält mindestens vier Bereiche von vier verschiedenen physischen Platten. Eine Platte zählt pro Gruppe höchstens einmal. Fallen zwei physische Platten aus, verliert deshalb jede betroffene Gruppe höchstens zwei Mitglieder. Über mehrere Gruppen verteilte Partitionen derselben Platte sind keine unabhängigen Fehlerdomänen.

Beispiel: Bei 4, 4, 8, 8, 8, 8 TB entstehen eine Gruppe aus sechs 4-TB-Bereichen und eine weitere aus vier verbleibenden 4-TB-Bereichen: nominell 16 + 8 = 24 TB vor Formatierung und Reserven. Nicht mit mindestens vier Fehlerdomänen redundant nutzbare Reste bleiben reserviert. Die Oberfläche zeigt die physische Zuordnung und die Folgen jedes Plattenausfalls.

Eine VG kann Gruppen verbinden; das ist kein garantierter Durchsatzstripe. Ein Ausfall über die Redundanzgrenze einer notwendigen Gruppe kann den gesamten darauf verteilten Pool unbrauchbar machen. RAID ersetzt keine externe Kopie und erkennt nicht jede stille Nutzdatenbeschädigung.

### 4.2 Erweiterung und Snapshots

Version 1 erweitert den Pool durch zusätzliche vollständige RAID6-Gruppen aus freien Bereichen. Bestehende Gruppen werden im Produktivpfad nicht automatisch reshaped. Eine einzelne neue Platte ist zulässig, bringt aber erst nutzbare Kapazität, wenn daraus zusammen mit anderen freien Bereichen eine geschützte Gruppe entstehen kann. Freie Bereiche werden vorab angezeigt. Online-Reshape ist eine spätere, separat zu qualifizierende Erweiterung. Geräteersatz bleibt unabhängig davon unterstützt; Verkleinern und allgemeines Entfernen bleiben ausgeschlossen.

Thin-Snapshots sind begrenzte Wartungspunkte, keine Backupaufbewahrung. Standard: keine automatischen Repository-LVM-Snapshots; höchstens zwei explizite Wartungspunkte mit 24 Stunden Ablaufzeit. Für einen gemeinsamen Wartungspunkt werden Backendschreiber angehalten, Daten synchronisiert und ein konsistenter Zustands-/Konfigurationssatz erzeugt. Ein PBS-Snapshot ist fachlich etwas anderes als ein LVM-Snapshot.

Vorgeschlagene Belegungsgrenzen: Warnung bei 70 %, keine neuen normalen Schreibjobs ab 80 %, kontrollierter Abbruch betroffener Schreiber vor 90 %. Daten, Thin-Metadaten und Ziel-Dateisysteme werden einzeln überwacht. Die verbleibende Reserve muss zusätzlich den maximalen zugelassenen Schreibzuwachs zwischen Messung und Abbruch decken. Ohne nachgewiesene Obergrenze bzw. ausreichend Reserve wird ein Auftrag nicht angenommen. Es gibt keine unbeschränkte Überprovisionierung. Schutzfristen werden bei Platzmangel nicht aufgehoben.

### 4.3 Boot, Dienste und Entsperrung

Bootmedium: schreibarmes Rocky-Appliance-Image mit zwei Systemslots, auf USB oder internem Laufwerk. Veränderliche Daten liegen auf einem separaten Dienstebereich, vorzugsweise SSD-RAID1 mit LUKS2/XFS. Die Verwaltung unterstützt einen einzelnen Dienstedatenträger mit sichtbarer geringerer Verfügbarkeit. Die Zwei-Platten-Toleranz bezieht sich auf den Datenpool; Verlust des Dienstebereichs wird über den Rettungsweg beherrscht.

Der Dienstebereich enthält SQLite, Secret-Vault, Identitäten, Konfiguration, Containerimages und Logs. Er ist kein ungekennzeichneter Schreibcache. Erforderlicher Arbeitsbereich und PBS-S3-Cache werden separat reserviert. Booten aus RAM bzw. schreibgeschütztem Root ist Ziel des Imagebaus; Logs und Container-Overlay liegen nicht auf dem USB-Bootstick.

Im Bootstrapbereich stehen nur die zum Erreichen der Entsperroberfläche notwendigen, nicht geheimen Netzparameter. DHCP ist der Rettungsstandard. Bei gesperrtem Dienstebereich startet dieselbe UI in begrenztem Entsperrmodus mit lokal an der Konsole bestätigtem Zugriff; der normale Jobdienst bleibt aus. Keine Abhängigkeit der einzigen Entsperrinformation von der noch gesperrten SQLite-Datenbank.

Unterstützte Schlüsselquellen: manuell, TPM, USB-Schlüsseldatei und Netzwerkfreigabe. Netzwerkzugangsdaten müssen bereits durch TPM/externen Schlüssel verfügbar sein oder manuell entsperrt werden; das System erfindet keine automatische Auflösung einer Verschlüsselungsabhängigkeit. Fehlende Quellen führen zum gesperrten Zustand und begrenzten Wiederholungen. Separater Wiederherstellungsschlüssel und LUKS-Header gehören zum geschützten Rettungspaket. Ein Schlüssel auf demselben Bootmedium schützt nicht vor dessen gemeinsamem Diebstahl mit den Datenplatten.

## 5. Verwaltungsdatenbank und Selbstsicherung

SQLite speichert Hosts, Richtlinien, Rollen, Jobs, Ressourcenleases, Wiederherstellungspunkte und deren Abhängigkeiten. Datei-/Chunkkataloge bleiben in den Backupengines. Ein Controller ist der koordinierte Schreiber; Hintergrundworker melden Ereignisse an ihn. Schreibtransaktionen bleiben kurz. WAL-Checkpoint, WAL-Wachstum und Datenbankgröße werden überwacht. Die Datenbank liegt auf lokalem XFS, nicht auf SMB/NFS.

Sicherung der Verwaltung alle 15 Minuten, nach relevanten Konfigurationsänderungen und vor Updates: SQLite Online Backup API → eigenständige Datenbankkopie → Integritätsprüfung → verschlüsseltes Selbstsicherungsbundle. Eine laufende `.db` ohne ihr Transaktionsumfeld wird nicht einfach kopiert. Das Bundle enthält Schema-/Releaseversion, Konfiguration und Referenzen auf die separat exportierten Geheimnisse. WAL/FULL und Online Backup sind dokumentierte SQLite-Mechanismen; ihre Einbindung und Stromausfallsicherheit sind von uns zu testen. [SQLite-WAL](https://www.sqlite.org/wal.html), [Dauerhaftigkeit](https://www.sqlite.org/pragma.html#pragma_synchronous), [Online Backup](https://www.sqlite.org/backup.html).

Eine Kopie des Bundles liegt auf dem Datenpool; externe Archivaufträge nehmen die benötigten Verwaltungs-/Backendinformationen zusätzlich mit. Der Einrichtungsassistent verlangt einen unabhängig aufzubewahrenden verschlüsselten Recoveryexport einschließlich Schlüsselmaterial oder Schlüsselbezugsweg. Ein lesbarer Notfallhinweis benennt benötigte Werkzeuge und Paketversionen, enthält aber keine ungeschützten Secrets.

Jeder Backupgegenstand erhält einen kleinen versionierten Objektdeskriptor innerhalb seiner nativen Sicherung: Objekt-ID, Job-ID, Konsistenzniveau, Quellversionen, Rollen der Artefakte, Elternpunkte, Loggrenzen und Restoreverfahren. Nach Verlust von SQLite lassen sich native Punkte und Deskriptoren erneut einlesen. Backendindizes und Manifeste werden als Teil des Repositories erhalten; ein neu erzeugter Suchindex ist davon zu unterscheiden.

Ein wiederhergestellter Controller erhöht seine Betriebsepoche und gleicht Backendjobs und Quellzustände ab. Alte Leases oder ein altes Datenbankbackup berechtigen nicht zum erneuten Löschen, Freigeben eines Checkpoints oder Überschreiben eines inzwischen vorhandenen Sicherungspunktes.

## 6. Sicherheit und Auftragsmodell

### 6.1 Identitäten und Rechte

UI-Rollen: Administrator, Backupoperator und Prüfer. Anmeldung, Sitzung, serverseitige Rollenprüfung und Audit gelten durchgehend. Der Operator darf Sicherungen und Restore in neue Ziele starten; Überschreiben und Speicheränderungen benötigen Administrationsrechte und eine konkrete Vorschau. Diagnoseprotokolle werden von Secrets bereinigt.

Agenten werden mit einmaligem, kurz gültigem Registrierungstoken aufgenommen und erhalten eigene widerrufbare mTLS-Zertifikate. Sie öffnen keine allgemein erreichbare Administrationsschnittstelle. Der Netzwerkdienst läuft mit reduzierten Rechten; ein kleiner lokaler Helper führt nur typisierte erlaubte Operationen aus. Freie Shelltexte aus UI oder Backupmanifesten sind keine Auftragsart.

Jeder Quellhost erhält ein eigenes restic-Repository mit eigener Identität und Schlüssel. Das opfert standardmäßig hostübergreifende Deduplizierung zugunsten einfacher Isolation. rest-server läuft mit privater Repositoryzuordnung und Append-only-Zugriff für Clients. Wartung und endgültiges Löschen sind ausschließlich serverseitige Aktionen. Ein kompromittierter Client kann weiter Platz verbrauchen, deshalb gelten Hostquoten. Append-only schützt nicht vor einem kompromittierten Appliance-Root. [rest-server](https://github.com/restic/rest-server).

Die Appliance besitzt im Standardprofil die für Kopien und Restores notwendigen Repositoryschlüssel. Es wird daher keine Ende-zu-Ende-Geheimhaltung gegenüber der Appliance behauptet. LUKS, Transportverschlüsselung und Backupformatverschlüsselung haben getrennte Schutzgrenzen. Ein späteres Profil ohne Appliance-Schlüsselzugriff benötigt einen gesonderten Kopier- und Rettungsablauf.

### 6.2 Persistente Zustandsmaschine

```text
geplant → Voraussetzungen geprüft → Ressourcen reserviert
        → Konsistenzpunkt hergestellt → Übertragung
        → Backendabschluss bestätigt → Katalog/Abhängigkeiten erfasst
        → Prüfstatus aktualisiert → Archivkopien ausstehend/abgeschlossen
```

Vorbereitung, Wiederanlauf der Anwendung und Transfer haben eigene Fristen. Agent/Helper verfügen über einen lokalen Watchdog: Ein eingefrorenes Dateisystem wird auch ohne Controllerverbindung wieder freigegeben. Standardgrenze für Freeze: 30 Sekunden; längere geplante Stilllegung ist eine eigene, explizit konfigurierte Betriebsart. Nicht erreichte Konsistenz wird nicht still als Erfolg umbenannt.

Ein natives Backup kann abgeschlossen sein, während seine Archivkopie noch fehlt. Beide Zustände bleiben sichtbar. Erfolg wird erst nach dauerhaftem nativen Backendabschluss und geprüftem Ergebniscode vergeben; partielle Dateisicherungen sind unvollständig. Verifikation und praktischer Restoretest sind zusätzliche Zustände. Bei unbekanntem Ergebnis nach Verbindungsabbruch wird abgeglichen, nicht blind erneut gestartet.

Eine Lease pro Quellobjekt schützt Konsistenz-/Checkpointoperationen. Native Repositorylocks bleiben zusätzlich maßgeblich. Prune, GC, Archivkopie und Speicherumbau werden mit betroffenen Schreib-/Restorejobs koordiniert. Abhängige Basen und Logs erhalten persistente Pins. Wartungsabläufe können eine Sperre nicht allein aufgrund abgelaufener Netzwerkzeit überschreiben.

### 6.3 Verbindlich: Verschlüsselung, Deduplizierung und Kompression

Diese drei Funktionen gehören zum vereinbarten Kernumfang. Der Ausschluss einer eigenen Krypto-/Deduplizierungsengine in Abschnitt 1.2 bedeutet, dass vorhandene Implementierungen genutzt werden; er streicht die Funktionen nicht. Sie sind auch keine erst später hinzukommenden optionalen Erweiterungen.

| Ebene | Verbindliche Ausführung |
| --- | --- |
| Übertragung | Authentifiziertes TLS für Agenten, restic, PBS und S3; keine automatische unverschlüsselte Ersatzverbindung. |
| Interne Daten und Dienstedaten | LUKS2 für Datenpool und persistenten Dienstebereich einschließlich Metadaten und Secret-Vault. Arbeitsdateien liegen im RAM oder auf einem entsperrten verschlüsselten Bereich; unverschlüsselter Swap ist ausgeschlossen. |
| Datei-/Anwendungsbackups | Native restic-Inhaltsverschlüsselung bereits auf der Quelle; Chunk-Deduplizierung vor Upload; Kompression im Repositoryformat 2. |
| Proxmox-Backups | Native PBS-Clientverschlüsselung wird bei Einrichtung aktiviert; native Chunk-Deduplizierung und Kompression auf dem Quellpfad. Der Freigabetest bestätigt den tatsächlich wirksamen Verschlüsselungsstatus. |
| USB-Archive | LUKS2 des Mediums plus native Inhaltsverschlüsselung des jeweiligen Backupformats; eigenständig restaurierbares Repository mit wirksamer Deduplizierung innerhalb des Ziels. |
| S3-Archive | Native Backupinhaltsverschlüsselung vor dem Upload. S3-Serververschlüsselung darf ergänzen, ersetzt sie aber nicht. Deduplizierung innerhalb des Zielrepositories bleibt erhalten. |

Der konzeptionelle Quellpfad lautet: konsistent lesen → in native Blöcke/Chunks zerlegen → vorhandene Inhalte erkennen → fehlende Inhalte komprimieren → verschlüsseln → per TLS übertragen. Dadurch lassen sich Deduplizierung und Verschlüsselung kombinieren. Ein Server muss nicht versuchen, beliebigen bereits verschlüsselten Datenverkehr nachträglich zu deduplizieren. Die genaue Implementierung folgt dem nativen Backendformat. [restic-Datenformat](https://restic.readthedocs.io/en/stable/100_references.html), [PBS-Architektur](https://pbs.proxmox.com/docs/technical-overview.html).

Deduplizierung wirkt bei restic innerhalb eines Repositories über dessen Sicherungsstände und Dateien. Bei PBS gilt sie innerhalb eines Datastores und des kompatiblen Verschlüsselungskontexts. Gleicher Inhalt in getrennten restic-Repositories oder unter verschiedenen PBS-Schlüsseln wird nicht automatisch gemeinsam abgelegt. Die Vorgabe eines restic-Repositories pro Quellhost begrenzt deshalb bewusst die hostübergreifende Einsparung; sie deaktiviert nicht die Deduplizierung der Backups dieses Hosts. Eine gemeinsame Vertrauensdomäne mit geteiltem Repository wäre eine gesonderte Architekturentscheidung über Zugriff und Schlüssel, kein Schalter ohne Sicherheitswirkung.

Bei nativer PBS-Replikation bleiben bereits verschlüsselte Sicherungen samt benötigtem Quellschlüsselkontext erhalten; ein unabhängiger Archivzugang erzeugt nicht automatisch einen neuen Inhaltsverschlüsselungsschlüssel. Das Recoverybundle muss die tatsächlich benötigten Schlüssel enthalten. restic-Zielrepositories haben dagegen die in Abschnitt 9.1 festgelegten eigenen Schlüssel. Beide Verfahren bleiben auf USB und S3 verschlüsselt.

Die UI zeigt Verschlüsselung aktiv/gesperrt, Schlüsselkontext, Deduplizierungsbereich sowie gemessene Quell-, Netzwerk- und Speicherbytes. Freigabe verlangt Tests mit wiederholten und teilweise geänderten Daten, unlesbaren Sicherungen ohne Schlüssel sowie inhaltlich identischen Restores mit Schlüssel. Eine Kompressionsquote oder ein grünes Konfigurationsfeld allein gilt nicht als Funktionsnachweis.

## 7. Sicherungsverfahren und Quellclients

### 7.1 Dateibestände und Docker

Native Linuxpakete und Windowsdienst nutzen denselben Agentenkern; Unraid verwendet Abschnitt 13. Initialer Umfang: x86-64 Linux und Windows, keine pauschale Zusage für alle Dateisysteme und Metadaten. Windows-Dateisicherung verwendet VSS im qualifizierten Pfad. Auf Linux werden vorhandene Snapshot-/Freezeverfahren eingebunden. Ohne Konsistenzpunkt darf nur ein ausdrücklich gewähltes Live-Dateiprofil laufen; es trägt keine transaktionale Konsistenzzusage.

macOS wird als verbindliche spätere Clientplattform für `darwin/arm64` und `darwin/amd64` eingeplant. Protokoll, Quellobjekte, Policies und Archivformate dürfen deshalb weder Linuxpfade noch Windows-/Linux-Dienstverwaltung voraussetzen. Plattformadapter melden tatsächlich verfügbare Fähigkeiten, Berechtigungen und Konsistenzverfahren; eine bekannte Plattform bedeutet noch keinen freigegebenen Sicherungsclient.

Der spätere Mac-Client erhält ein signiertes/notarisiertes Paket und eine native Dienstintegration. Einrichtung und Diagnose berücksichtigen macOS-Datenschutzzugriffe einschließlich Festplattenvollzugriff; fehlende Rechte werden als konkrete Voraussetzung gemeldet und nicht durch eine pauschale Rootannahme übergangen. APFS-Konsistenzpunkte, Extended Attributes/Resource Forks, ACLs, Unicode-/Großkleinschreibung und iCloud-Platzhalter erhalten eigene Backup-/Restoretests. Datei-/Anwendungsdatenrestore ist das erste Mac-Ziel; ein bootfähiges komplettes macOS-Systemimage wird daraus nicht abgeleitet. [Apple-Dateizugriff](https://support.apple.com/guide/mac-help/control-access-to-files-and-folders-on-mac-mchld5a35146/mac), [Notarisierung](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution).

Der Agent stellt den lesbaren Sicherungspunkt bereit und startet restic. Native Inhaltszerlegung, Deduplizierung, Kompression und Verschlüsselung erfolgen vor Übertragung. Unveränderte Inhalte werden nach Backendverfahren wiederverwendet. Scan-/Lesekosten bleiben sichtbar; Inhaltsdeduplizierung allein garantiert keine vermiedenen Quellreads. ACLs, Extended Attributes, Hardlinks und lange Pfade werden für jede freigegebene Quellplattform im Restore geprüft.

Docker wird als Anwendungseinheit gesichert: deklarative/ermittelte Konfiguration, Image-Digests, Netzwerke, Volume-/Bind-Mountzuordnung und Daten. Compose-Dateien nur, wenn vorhanden; Unraid-Templates zusätzlich erfassen. Datenbanken werden über ihre Adapter behandelt. Andere schreibende Anwendungen benötigen einen Hook mit eng begrenztem Vertrag oder einen geplanten Stop mit Snapshot. Gibt es keinen Snapshot, kann die Stilllegung bis zum sicheren Ende der Datenkopie dauern; das wird nicht als kurze Unterbrechung ausgegeben.

Restore erzeugt zunächst neue Volumes und eine deaktivierte Anwendungskonfiguration. Secrets bleiben geschützt, Mounts und Netzwerkbindungen werden geprüft. Das System führt keine aus dem Backup gelesenen beliebigen Befehle automatisch aus. `docker.img` und Containerexporte sind kein Ersatz für Anwendungsdaten und Definitionen.

### 7.2 Proxmox

PVE erstellt über seine native PBS-Integration VM-/Containerbackups. Die Appliance registriert Datastore und eingeschränkte Tokens, steuert Aufgaben über unterstützte APIs und importiert reale Ergebnisse. Quellplattform und native Bitmapfähigkeit bestimmen Quell-I/O; ungültige Bitmaps werden sichtbar neu aufgebaut. Es gibt keinen regelmäßigen Ersatz durch vollständige vzdump-Dateien.

Pro Vertrauensdomäne wird ein separater PBS-Datastore verwendet; Namespaces strukturieren Objekte und Rechte innerhalb dieser Domäne. Dedup zwischen getrennten Datastores wird nicht versprochen. Ein eigenes Backuprecht für PVE erlaubt keine Archivbereinigung. PBS-interne Zeitpläne werden durch den Controller gesetzt; es gibt keinen zweiten unkoordinierten Scheduler mit anderen Regeln.

### 7.3 Unraid-VMs

Der native Agent nutzt libvirt/QEMU-Backup-API und Checkpoints, nicht eine unkoordinierte Kopie laufender vDisks. Erster freigegebener Inkrementalpfad: unterstützte qcow2-Disks mit dauerhaft funktionierenden Bitmaps, vollständigem VM-XML, UEFI/NVRAM und benötigtem vTPM-Zustand. Passthrough-Datenträger sind nicht implizit enthalten. Nicht unterstützte Kombinationen werden vor Jobanlage blockiert oder erhalten einen ausdrücklich gewählten geplanten Offline-Modus.

Im Push-Modus entstehen abgeschlossene Backup-Artefakte auf einem reservierten Quellspool: zuerst eine Basis, danach qcow2-Inkremente mit dokumentiertem Elterncheckpoint. Freeze → Backupbeginn und neuer Checkpoint → Thaw; der lang laufende Kopiervorgang erfolgt danach. Erst nach Aufnahme des Artefakts und seines Deskriptors in restic wird der neue Punkt fachlich bestätigt. Der vorherige benötigte Checkpoint und das Spool-Artefakt bleiben bis dahin erhalten. Bei Bitmapverlust ist eine neue Basis erforderlich. [libvirt-Backupformat](https://www.libvirt.org/formatbackup.html), [Checkpointmechanik](https://www.libvirt.org/kbase/internals/incremental-backup.html).

Restore stellt Basis und alle benötigten Inkremente in einen isolierten Arbeitsbereich, baut dort mit den passenden QEMU-Werkzeugen die kontrollierte Backing-Chain auf und erzeugt ein eigenständiges Zielimage. Originale Backup-Artefakte werden dabei nicht geändert. Das registrierte Ergebnis ist eine neue, zunächst ausgeschaltete VM mit geprüften Netz-/Gerätezuordnungen. Ein Boot-/Dateisystemtest ist Pflicht vor Adapterfreigabe. Nach spätestens 30 Inkrementen wird eine neue Basis eingeplant; der dafür nötige Quell-I/O und Spoolbedarf werden angezeigt.

### 7.4 Datenbanken in Docker

Erster Qualifikationsumfang: PostgreSQL 16–18, MariaDB 10.11/11.4 und MySQL 8.4 Community mit den jeweils passenden Tools. Weitere Versionen werden anhand derselben Verträge ergänzt. Die Versionsliste ist ein Testumfang, keine bereits bestandene Kompatibilitätszusage.

| Datenbank | Festgelegtes Verfahren | Restore |
| --- | --- | --- |
| PostgreSQL | Physische Basis mit `pg_basebackup`, anschließend kontinuierlich gesicherte abgeschlossene WAL-Segmente und Timelineinformationen. | Passende Majorversion, Basis und lückenlose WAL-Folge bis zum gewählten Zeitpunkt. |
| MariaDB | Native physische Basis und LSN-geführte Inkremente mit kompatiblem `mariadb-backup`; Binlogs für PITR. | Arbeitskopie der Basis vorbereiten, Inkremente in Reihenfolge anwenden, danach benötigte Binlogs. |
| MySQL | Konsistente InnoDB-Basis einschließlich Binlog-/GTID-Position mit Communitywerkzeugen, danach Binlogfolge; erste Basis als konsistenter logischer Export. | Passende Version, Basis importieren und Logs ab dokumentierter Position bis zum Ziel anwenden. |

Die Basissicherung wird nicht durch einen täglichen Dump als alleinige Strategie ersetzt. PostgreSQL-Regelbetrieb sichert WAL; MariaDB-Regelbetrieb physische Inkremente und Logs; MySQL-Regelbetrieb Logs. Neue Basen sind geplante Wartung zur Begrenzung der Restorekette, standardmäßig nach 30 Tagen. PG-Dumps werden nicht mit physischer WAL-Recovery verwechselt. Nicht-InnoDB-Tabellen und konkurrierende DDL benötigen ein nachgewiesenes Sperr-/Stilllegungsverfahren. [PostgreSQL](https://www.postgresql.org/docs/17/continuous-archiving.html), [MariaDB](https://mariadb.com/docs/server/server-usage/backup-and-restore/mariadb-backup/incremental-backup-and-restore-with-mariadb-backup), [MySQL](https://dev.mysql.com/doc/refman/8.4/en/point-in-time-recovery.html).

Logs werden in unveränderliche, begrenzte Pakete übernommen. Erst das bestätigte externe Backendende macht ein Paket für die Wiederherstellung verfügbar; Agentpuffer allein zählen nicht zum RPO. Der Collector prüft Sequenz, Timeline/LSN/GTID und bestätigt sichere Aufbewahrung. Quellseitige Loglöschung wird bis dahin verhindert oder ausreichend abgesichert; Spoolgrenzen und ein drohender Vollstand werden rechtzeitig gemeldet. Verlorene oder vorzeitig gelöschte Logs erzeugen eine sichtbare Recoverylücke und nötigenfalls eine neue Basis.

Die geführte Einrichtung erkennt Typ/Version, erstellt eine passende Anleitung für einen dedizierten Backupbenutzer, erklärt Rechte und Logging, prüft Zugriff und führt eine Testsicherung mit Restore durch. Zugriff der Hilfscontainer auf Quelldaten erfolgt über validierte Volumes; ihnen wird kein allgemeiner Docker-Socket gegeben. Datenbank und externe Anwendungsdateien sind nur dann gemeinsam konsistent, wenn der Anwendungsadapter die Transaktion/Stilllegung koordiniert. Der Restorebericht nennt sonst getrennte Zeitgrenzen.

### 7.4 QNAP-NAS als Sicherungsquelle

QNAP ist verbindlicher Quellumfang, kein optionales Archivziel als Ersatz für die Quellsicherung. QTS und QuTS hero werden mit konkretem Modell, CPU-Architektur und Firmware getrennt qualifiziert. Freigaben, Auswahl/Ausschlüsse, Zeitpläne, Zustände, Restore und USB-/S3-Kopien verwenden denselben Controller, dieselbe Go-Fachlogik und native restic-Repositories wie andere Dateiquellen. Eigene NAS-Oberfläche oder Backupengine entstehen dadurch nicht.

Die [QNAP-Sicherheitsentscheidung](../../architecture/2026-10-26-qnap-sources.md) und der [QNAP-Teilplan](../plans/2026-10-26-qnap-source-qualification.md) legen die weitere Qualifikation fest. Gewählt ist eine eigene dünne QPKG-App mit dem gemeinsamen Go-Agenten, quellseitigem restic und authentifiziertem TLS; Paketierbarkeit, Minimalrechte und Snapshotzugriff auf QNAP sind noch nachzuweisen. Die App erhält denselben Release-/Wartungsvertrag wie die anderen Plattformintegrationen. Ein alternativ untersuchter Pullzugriff über verschlüsselte SMB3-Freigaben benötigt eine eigene Transport-/Metadatenprüfung. SMB ist kein TLS; die bestehenden TLS-Regeln werden durch diese Planung nicht geändert. Beim Pull können NAS-Lesedaten trotz geringer Repositoryübertragung umfangreich sein.

Ein qualifizierter Snapshot liefert einen festgehaltenen Dateizustand; ohne Snapshot wird nur ein ausdrücklich gewähltes Live-Dateiprofil angeboten. Laufende Datenbanken, Apps und VMs benötigen weiterhin ihre jeweiligen Konsistenzadapter. ACLs, Eigentümer/SIDs, xattrs, Links und Namen werden nur im nachgewiesenen Umfang zugesagt. Verschwindet der gewählte Snapshot oder fehlt eine Freigabe, wird kein leeres Ersatzverzeichnis als erfolgreiche Sicherung übernommen.

Restore erfolgt zunächst in ein neues isoliertes Ziel, danach auf ein qualifiziertes Ersatz-NAS mit geprüfter Identitäts-/Berechtigungszuordnung. USB-/S3-Archive müssen ohne ursprüngliches NAS restaurierbar sein. Freigabedaten sind der erste Lieferumfang; NAS-Systemkonfiguration, Apps, VMs und iSCSI-LUNs werden als eigene noch zu qualifizierende Fähigkeiten erfasst. Eine vollständige QNAP-Geräterettung ist mit Dateisicherung allein nicht nachgewiesen. Anforderungen: REQ-QNAP-001–003, A19, T18.

## 8. PBS ohne virtuelle Maschine

PBS läuft in einem eigenen minimalen Debian-13-Userspace als OCI-Dienstcontainer auf dem Rocky-Kernel. Darin liegen die unveränderten, fest gepinnten PBS-Pakete und ihre notwendigen Abhängigkeiten. Keine Desktopumgebung, kein Gastkernel, keine KVM-VM, keine von uns gepflegte PBS-RPM-Portierung. Ein kleiner Systemdienstaufbau startet nur erforderliche PBS-Dienste; eine systemd-PID1-Variante wird unter Podman qualifiziert. Quadlet steuert den äußeren Lebenszyklus. [PBS-Installation](https://pbs.proxmox.com/docs/installation.html), [Podman-Systemd-Integration](https://docs.podman.io/en/latest/markdown/podman-systemd.unit.5.html).

Das ist unsere Integrationsvariante und keine behauptete offizielle PBS-Containerfreigabe. Freigabepflichtig sind Rocky-Kernel, Namespaces, systemd/cgroups, SELinux, Benutzerzuordnung, Zeit-/atime-Verhalten, API, Shutdown und Rettung. Wird der Betrieb nur mit pauschalem `--privileged`, allen Hostgeräten oder deaktiviertem SELinux möglich, besteht er den Test nicht. Eine VM wird nicht still als Ersatz eingeführt; ein nicht lösbarer Containerblocker erfordert eine offen ausgewiesene Konzeptänderung vor Proxmox-Freigabe.

Der Host mountet ein dediziertes XFS-LV und reicht ausschließlich dessen PBS-Verzeichnis in den Container durch. Konfiguration, dauerhafter Dienstzustand und S3-Cache sind separate persistente Mounts. Stabile UID/GID-Zuordnung wird bei Anlage festgelegt; Updates chownen keine kompletten vorhandenen Repositories um. SELinux-Regeln und Labels sind Teil des Pakets. Der Container erhält weder Host-Docker-/Podman-Socket noch Host-/dev oder allgemeine Speicherverwaltung. Nur PBS schreibt sein Datastoreformat; der Host-Executor verwaltet das darunterliegende Gerät.

Backendkommunikation wird über ein internes Containernetz und freigegebene Ports geführt. PVE erreicht den PBS-TLS-Endpunkt; die Verwaltung verwendet einen internen API-Zugang. Der Endpunkt ist eine Protokollschnittstelle und kein zweites Produkt-UI. Konfiguration und Wartung laufen vollständig über Ur-BackupOS.

Die Datastore-Dauerhaftigkeit wird mit allen Mount-/Flushschichten getestet. Für GC notwendige Zugriffszeitsemantik wird erhalten; pauschales `noatime`-Tuning oder deaktivierte Sicherheitsprüfungen sind ausgeschlossen. Neustart des Containers darf weder Datastores neu initialisieren noch alte Daten löschen. Das Image muss mit exportierter Konfiguration und erhaltenen Datastores auf einem Ersatzhost startbar sein.

## 9. USB- und S3-Archive

### 9.1 Eigenständigkeit und Aufbewahrung

Jedes Archivziel enthält alle Daten und Indizes seiner zugewiesenen Wiederherstellungspunkte. Deduplizierung innerhalb des Ziels ist zulässig; Verweise auf Daten ausschließlich auf Primärspeicher, einer anderen USB-Platte oder einem anderen Archivziel sind unzulässig. Archivjobs berechnen die vollständige Abhängigkeitshülle von VM-/DB-Punkten, pinnen die Quellen und lösen Pins erst nach Zielabschluss und vorgesehener Prüfung.

Ein Archivziel hat eigene Zugangsdaten, Schlüsselbeschreibung, Retention und Prüfzustände. Quelllöschungen werden nicht automatisch gespiegelt. Fehlende Ziele erzeugen sichtbaren Kopierverzug. Pins bleiben nicht heimlich unbegrenzt bestehen: Bei gefährdeter Reserve werden neue betroffene Sicherungen angehalten und eine Entscheidung über Zielbereitstellung oder ausdrücklich protokollierte Aufgabe des Kopierauftrags erforderlich. Bereits geschützte Zielpunkte werden dabei nicht gelöscht.

Die Policy-Oberfläche schlägt folgende änderbare Startwerte vor: lokal 30 Tagespunkte, USB je Medium 4 Wochen- und 12 Monatspunkte, S3 30 Tages-, 12 Monats- und 3 Jahrespunkte. Abhängigkeiten dürfen zusätzliche Punkte erhalten. Monat/Jahr bezieht sich auf den realen Sicherungszeitpunkt, nicht auf einen nachträglich erfundenen historischen Punkt. Für jeden Zielpunkt werden Aufbewahrungsgrund und frühestmögliche Löschung angezeigt.

restic kopiert ausgewählte native Snapshots samt allen im Ziel benötigten Inhalten in separate Repositories; die Zielanlage berücksichtigt die Chunkerparameter. Jede Quelle und jedes Archiv erhält eigene Schlüssel. Daten werden bei Bedarf entschlüsselt und neu verschlüsselt; Zeit und Bytes werden gemessen. [Native restic-Kopie](https://restic.readthedocs.io/en/stable/045_working_with_repos.html).

PBS nutzt native Syncjobs zwischen getrennten Datastores. Für dieselbe PBS-Instanz wird ein eingeschränkter TLS-Remote auf die eigene API mit getrenntem Quell- und Zielstore verwendet; keine erfundene Dateikopie von `.chunks`. `remove-vanished` bleibt aus. Die erwarteten Punkte werden nach dem Sync am Ziel abgeglichen; ein kopiertes Superset ist zulässig und wird durch Zielretention verwaltet. Schutzflags werden am Ziel ausdrücklich neu gesetzt, weil sie nicht automatisch mitkopiert werden. Lokale Pins und native Locks koordinieren Quellwartung. [PBS-Sync](https://pbs.proxmox.com/docs/managing-remotes.html).

### 9.2 Rotierende USB-Medien

Einrichtungsassistent registriert Medien A/B mit eindeutiger Geräte-/Dateisystemkennung. Standardformat für die Appliance: GPT, LUKS2, XFS. Auf demselben Medium dürfen getrennte restic- und PBS-Verzeichnisse liegen; beide enthalten jeweils eigenständige Archive. Die PBS-Verzeichnisse werden bei Bedarf exklusiv an den Dienstcontainer gebunden. Kein Hostprozess bearbeitet dabei native PBS-Dateien direkt.

Vor jedem Auftrag: richtige Medienkennung, echtes Mount, richtige Repositoryidentität, Schlüsselzugriff und freie Reserve prüfen. Fehlender Mount bedeutet Warten/Fehler, niemals Schreiben in ein leeres Mountverzeichnis auf dem Systemlaufwerk. Medien werden bei Wiederkehr auf unvollständige native Jobs geprüft. Dauerhaft angeschlossenes USB wird als online ausgewiesen.

Entnahmeablauf: Aufnahme neuer Zieljobs sperren → laufende Jobs beenden → Prüfung abschließen → PBS-Zugriffe und Bind-Mounts beenden → Flush/Unmount → LUKS schließen → UI meldet entnehmbar. Unvermitteltes Abziehen ist ein Fehlerfall mit anschließendem Backend-/Dateisystemcheck. Eine Platte benötigt zum Restore nicht die andere Rotationsplatte. Lesen unter Windows ist nicht Teil dieses Linux-Archivformats; ein dokumentierter Linux-Rettungsweg gehört dazu.

### 9.3 Laufendes S3-Archiv

Erster konkret zu qualifizierender Anbieter ist AWS S3 mit unmittelbar lesbarer Speicherklasse; S3-kompatible Anbieter folgen nach eigener Fähigkeitsprüfung. restic verwendet sein natives S3-Ziel. PBS verwendet einen separaten S3-Datastore mit persistentem lokalem Cache und nativem Sync vom lokalen Primärdatastore. Bei PBS werden zunächst 128 GiB SSD-Cache reserviert und überwacht. Der Cache ist keine zusätzliche unabhängige Sicherung. [PBS-S3-Speicher](https://pbs.proxmox.com/docs/storage.html#datastores-with-s3-backend).

Alltägliche Kopierzugänge sind auf ihren Zielbereich begrenzt. Für restic werden Löschrechte auf notwendige temporäre Lockobjekte von Datenlöschrechten unterschieden; eigentliche Wartungsrechte werden getrennt und nur im kontrollierten Wartungslauf verwendet. Ein Backend, das für seinen Normalbetrieb weitere Rechte braucht, erhält diese ausdrücklich im getesteten Rechteprofil. PBS- und restic-Rechteprofile werden nicht pauschal gleichgesetzt. Versionierung wird aktiviert, ersetzt aber keine Unveränderbarkeitsgarantie.

Keine Lifecycle-Löschung nach bloßem Objektalter im aktiven deduplizierten Repository. Alte Objekte können noch zu neuen Punkten gehören. Glacier Flexible Retrieval/Deep Archive ist im laufenden Ziel deaktiviert; ein späteres Cold-Archive-Modul benötigt Wiederbereitstellung der benötigten Daten und Indizes, Kostenanzeige und einen eigenen Restoretest. [AWS-Archivrestore](https://docs.aws.amazon.com/AmazonS3/latest/userguide/restoring-objects.html).

### 9.4 Optionaler unveränderbarer Archivmodus

Für verbindlichen Object-Lock-Schutz wird ein eigener Modus mit abgeschlossenen Archivgenerationen definiert. Ein aktives, ständig deduplizierend fortgeschriebenes Repository erhält nicht einfach einen pauschalen Default-Lock. Das vermeidet eine unkontrollierte Mischung aus Lockdateien, GC und ablaufendem Schutz alter gemeinsam verwendeter Daten.

Eine Generation ist ein neu angelegter, vollständig eigenständiger nativer Archivsatz für die ausgewählten Objekte und ihre Abhängigkeiten. Innerhalb der Generation wird dedupliziert; zwischen Generationen wird keine Platzersparnis vorausgesetzt. Das kann pro Generation annähernd einen weiteren Vollbestand kosten. Monats-/Jahresgenerationen sind deshalb ausdrücklich kapazitäts- und kostenpflichtig.

Versiegelungsablauf: exklusiven Zielzugang herstellen → native Kopie abschließen → Struktur-/Inhaltsprüfung → Backendzugriffe und Wartung beenden → Inventar aller erforderlichen Objektversionen erzeugen → gleiche Mindestschutzfrist auf Daten, Konfiguration und Indizes anwenden → Inventar und Fristen unabhängig prüfen → Generationszugang schließen → erst jetzt als versiegelt bestätigen. Bei Fehler bleibt der Status unvollständig/unversiegelt. Kein Prune/GC in versiegelten Generationen.

AWS Object Lock arbeitet auf Objektversionen. Governance kann durch entsprechend berechtigte Identitäten umgangen werden; Compliance verkürzt die Frist nicht durch normale Administratoraktionen. Neue Versionen und Delete Marker bleiben grundsätzlich möglich. Deshalb werden erforderliche Versions-IDs sowie ein geschütztes Inventar festgehalten und der Restore gegen diese Versionen getestet. Die zur Änderung von IAM-/Schutzregeln berechtigte Archivadministration liegt außerhalb des alltäglichen Appliance-Zugangs. [AWS Object Lock](https://docs.aws.amazon.com/AmazonS3/latest/userguide/object-lock.html).

Rettung einer versiegelten Generation materialisiert die im Inventar benannten Versionen in einen neuen beschreibbaren Arbeitsbereich und startet dort das jeweilige native Werkzeug. Sie hängt nicht von der Schreibbarkeit des gesperrten Ursprungs ab. Inventar, Schlüsselzugang und Werkzeuge werden extern aufbewahrt. Diese Orchestrierung ist von uns zu entwickeln; sie ändert nicht das Backupformat. Der Modus wird erst nach Angriffstest und vollem Restore je Engine freigegeben und ist keine behauptete fertige restic-/PBS-Standardfunktion.

## 10. Retention, Integrität und Wiederherstellung

Der Controller berechnet Policygründe und Abhängigkeitshüllen; die Engines führen Löschung/GC nativ aus. Bei restic werden nur nach vollständigem Abgleich ausgewählte Snapshot-IDs entfernt, anschließend wird im Wartungsfenster `prune` ausgeführt. Bei PBS werden dessen Prune-/Schutzmechanismen verwendet. Clients erhalten keinen Löschauftrag als Teil eines normalen Backups. Selbstschutz einer UI ersetzt keine externe Schutzdomäne.

Geplante Wartung: tägliche Strukturprüfungen, wöchentlich verteilte Inhaltsprüfung und monatlich vollständiger Lesetest je aktivem Repository, soweit im Wartungsfenster möglich. Nicht abgeschlossene Prüfzyklen erscheinen als überfällig. Offline-USB-Prüfungen laufen bei Anwesenheit mit sichtbarem Rückstand. Lesetests erkennen Fehler; sie reparieren ohne gesunde redundante Kopie keine Nutzdaten.

Wiederherstellungspfade sind konkret getrennt: Dateien in neuen Ordner; Docker in neue Volumes/deaktivierte Definition; Proxmox als neue VM/CT; Unraid aus Basis/Inkrementen in neues Image; Datenbank als isolierte Instanz bis zu einem geprüften Zeitpunkt. Überschreiben ist eine zusätzliche bewusste Aktion. Isolierte Restoretests verwenden keine produktiven Netzwerkidentitäten, Hooks oder Autostarts aus dem Backup.

Rettung bei Applianceverlust: Rocky-Rettungsimage starten → Daten-/USB-Medium entsperren oder S3-Zugang einrichten → Recoverybundle/Schlüssel laden → native Engine mit passender Version starten → vorhandene Repositories lesen/prüfen → Daten restaurieren → erst danach Verwaltung neu aufbauen. restic benötigt dafür keinen laufenden Ur-BackupOS-Controller. PBS benötigt seine Dienstumgebung und Konfiguration; diese sind als reproduzierbares Image und Export verfügbar. Ein beschädigtes Primärrepository wird nicht vor Rettung der gesunden Zweitkopie überschrieben.

## 11. Netzwerk und Durchsatz

Einzelport mit 2,5 oder 10 Gbit/s ist Standard. Optional: LACP-Bond oder Active-Backup, VLANs und MTU 1500; Jumbo Frames nur nach durchgängigem Test. NetworkManager ist der alleinige Host-Netzverwalter. Änderungen erhalten 120 Sekunden Bestätigungsfrist über den neuen Verwaltungspfad und automatischen Rückfall. Ein lokaler Konsolenweg bleibt vorhanden.

LACP benötigt eine korrekt konfigurierte Gegenstelle und gleich schnelle Vollduplex-Mitglieder. Ein TCP-Fluss bleibt an einen Port gebunden; mehrere unabhängige Verbindungen können sich verteilen. Eingehende Verteilung bestimmt der Switch, ausgehende die Appliance-Hashpolicy. HTTP/2-Streams in einem TCP-Fluss sind dafür keine getrennten Verbindungen. [Linux-Bonding](https://docs.kernel.org/networking/bonding.html).

Der Agent darf mehrere Übertragungsarbeiter verwenden. Für restic werden zunächst vier Backendverbindungen qualifiziert; der dedizierte HTTPS-Empfangspfad wird für HTTP/1.1 konfiguriert, damit tatsächliche parallele Verbindungen nicht nur multiplexierte Streams sind. PBS behält sein natives Protokoll; Parallelität wird zunächst durch unabhängige Quellobjekte/Jobs und Syncgruppen erzeugt. Es gibt keinen selbst erfundenen Multistream-PBS-Client.

Startlimits: zwei aktive große Schreibjobs pro HDD-Pool, einer pro Quellobjekt, maximal ein schwerer GC-/Vollprüflauf je Pool; Restore priorisieren, Logpakete mit reserviertem kleinen Kontingent behandeln. Lastabhängige Anpassung folgt erst gemessenen Grenzen. Mehr HDD-Suchbewegungen oder mehr Worker sind nicht automatisch schneller.

Messung pro Job: logischer Umfang, tatsächliche Quellreads, Scanzeit, wiederverwendete Inhalte, Netzwerkbytes, zusätzliche Repositorybelegung, CPU/RAM und Abschlusszeit. Kleine Dateien erhalten zusätzlich Dateien/s und Metadatenlatenz; Restore erhält eigene Durchsatz-/Latenzwerte. Unbekannte Backendwerte werden nicht geschätzt und als Messung dargestellt.

Entwicklungsziel bleibt mindestens 250 MB/s dauerhaft bei großen geeigneten Daten auf dem Referenzpool aus acht 4-TB-HDDs, inklusive Verschlüsselung und nach Ende des RAM-Cacheeffekts. Das ist weder eine allgemeine Hardwaregarantie noch 10-Gbit-Sättigung. Testmatrix: mindestens eine Million kleine Dateien, große Images ab 100 GiB, komprimierbare und eindeutige Daten, Erst-/Folgelauf, hoher Füllstand und RAID-Rebuild. Mindestens drei dokumentierte Läufe; Kopie und Restore werden ebenso gemessen wie Erstbackup.

## 12. Einheitliche Bedienung

Eine Anwendung mit den Bereichen Übersicht, Quellen, Aufträge, Wiederherstellung, Speicher, Archive/Aufbewahrung, Prüfungen und System. Gemeinsame Anmeldung, Rollen, Komponenten, Begriffe, Statusfarben, Einheiten, Fehler- und Bestätigungslogik. Backendnamen erklären technische Grenzen, ersetzen aber keine Produktoberfläche. Fremde UIs werden nicht eingebettet, um fehlende Produktfunktionen zu kaschieren.

Alle üblichen Aufgaben sind vollständig ausführbar: Quelle aufnehmen, Voraussetzungen beheben, Policy setzen, sichern, Kopie prüfen, Medien entnehmen, restaurieren, Netzwerk ändern und Updates verwalten. Fehlende Fähigkeiten erscheinen mit Ursache. Leere, ladende, unterbrochene, fehlgeschlagene und teilweise erfolgreiche Zustände werden konsistent behandelt. Tastaturbedienung, lesbare Fehler, stabile Tabellen und ausreichender Kontrast sind Teil der Abnahme.

Das UI zeigt je Objekt drei getrennte Aussagen: letzter erfolgreicher lokaler Punkt, Zustand der externen Kopien und letzter praktischer Restoretest. Beispiel: „Lokal erfolgreich; S3 wartet seit 2 Tagen; Restoretest vor 12 Tagen“ wird nicht zu einem einzigen grünen Haken zusammengefasst.

## 13. Unraid-Client als wartbares Plugin

Das eigene Plugin ist der dünne Plattforminstaller, nicht eine zweite Backupanwendung. Es installiert signierte Agent-/Helperpakete, bindet Start/Stop in den Unraid-Lebenszyklus ein und bietet nur Registrierung, Status und Diagnosehinweis. Die normalen Einstellungen und Restoreabläufe bleiben im gemeinsamen Appliance-UI.

Agent, Helper, Update- und Wiederanlauflogik werden in Go entwickelt. Notwendige Plugin-/Startskripte delegieren an diese Programme; sie enthalten keine eigenständige Sicherungs- oder Policylogik. Die Sprachregel aus Abschnitt 2.1 gilt auch für zusätzliche Clientplattformen.

Der Pluginloader startet vor bzw. unabhängig von der Verfügbarkeit aller Arrays/Pools. Deshalb beginnt der Agent im Wartezustand und akzeptiert datenbezogene Jobs erst nach erfolgreich geprüften Mounts. Dauerzustand, Logs und begrenzter Spool liegen auf einem explizit ausgewählten persistenten Pool-/appdata-Pfad, nicht im flüchtigen RAM-Root oder als laufend beschriebene Flashdatei. Bootmedium enthält nur Plugin-/Startkonfiguration und geschützte Registrierung bzw. deren Bezugsweg. Plugin-/Template- und Appdatenhaltung entsprechen unterschiedlichen Unraid-Lebenszyklen. [Unraid-Startablauf](https://docs.unraid.net/unraid-os/troubleshooting/common-issues/boot-and-startup-failures/), [Anwendungsvorlagen](https://docs.unraid.net/unraid-os/manual/applications/).

Installation speichert aktuelle und vorherige signierte Agentenversion lokal, damit ein Neustart nicht von einem Downloadserver abhängt. Ein neuer Agent wird atomar ausgewählt und per Handshake geprüft. Bei Startfehler wird die vorige kompatible Version gewählt. Source-State-Migrationen sind genauso versioniert wie die Verwaltungsdatenbank; ein altes Binary auf neuer inkompatibler Datenbank ist kein Rollback.

Der native Helper vermittelt nur validierte libvirt-, Docker- und Mountoperationen für erlaubte Objekte. Ein Docker-Container mit uneingeschränktem `docker.sock`, Hostroot und libvirt-Socket ist nicht die Standardsicherheitsgrenze. Temporäre Toolcontainer erhalten nur konkret benötigte Daten-/Zielmounts und Secrets. Der Agent trägt die Verantwortung für deren Ende, Freigabe von Freeze/Checkpoints und die Bereinigung verwaister Prozesse.

Ein reiner Docker-Dateiclient kann später angeboten werden, deckt aber nicht automatisch VM-, Host- und Bootintegration ab. Unraid-Plugins, Host-Agent und Hilfsimages erhalten eigene Artefaktversionen innerhalb derselben getesteten Produktrelease. Entfernung des Plugins stoppt Dienste und widerruft die Registrierung; vorhandene Backups werden dabei nicht gelöscht.

## 14. Wartung, Releases und Updates

### 14.1 Verantwortlichkeiten

| Bestandteil | Pflege durch Upstream | Unser Wartungsumfang |
| --- | --- | --- |
| Rocky, Kernel, md/LUKS/LVM/XFS | Betriebssystemprojekte und Distribution | Imagebau, Treiber-/Speichertests, sichere Update-/Rettungsabläufe. |
| restic/rest-server | Native Formate, Engine und Protokoll | Gepinnte Pakete, Adapter, Rechteprofil und Restore-/Archivtests. |
| PBS | Unveränderte Debian-Pakete und native Verfahren | Debian-OCI-Image, benötigte Dienste, Rocky-/SELinux-/Mountintegration und Upgradetests. |
| Podman/Quadlet | Laufzeit und systemd-Anbindung | Deklarative Dienste, Mount-/Startabhängigkeiten und Ressourcenbudgets. |
| Agent/UI/Controller/Executor | Eigene Entwicklung | APIs, Benutzerführung, Sicherheit, Migrationen, Zustandsmodell und Fehlerbehandlung. |
| Unraid-Plugin | Unraid als Plattform | Dünner Installer, Boot-/Poolereignisse, Pakete, Rollback und Hostversionsmatrix. |
| DB-Hilfsimages | Native Tools des Datenbankherstellers | Je Version reproduzierbar bauen, minimal halten und gegen Restorefälle testen. |

Wir betreiben keine Patchsammlung für einen PBS-Rocky-Fork. Ein notwendiger Eingriff in PBS selbst ist eine ausdrückliche Architektur-/Pflegeentscheidung. Sicherheits- und Lizenzinformationen einschließlich notwendiger Quellenangebote werden im Releaseprozess verarbeitet; Containerweitergabe hebt Upstreambedingungen nicht auf.

### 14.2 Ein getestetes Release statt unabhängiger Auto-Updater

Ein signiertes Release-Manifest nennt Hostimage, Komponentenversionen, OCI-Digests, Agent-/Pluginpakete, API-/Schemaspannen, Quellversionsmatrix, Migrationsschritte und bekannte Grenzen. Images werden in CI gebaut; laufende Container führen kein spontanes `apt upgrade` aus. OCI-Tags sind nicht der Vertrauensanker; der getestete Digest ist es. Podman-/Unraid-Autoupdater dürfen diese Auswahl nicht eigenständig überholen.

Standardpolitik: monatliches Wartungsangebot, zusätzliche Sicherheitsreleases nach Prüfung; Installation in einem konfigurierten Wartungsfenster. Agentupdates werden in kleinen Gruppen ausgerollt. Controller und Agent unterstützen die aktuelle und vorherige qualifizierte Protokollgeneration; inkompatible Agenten melden einen blockierenden Zustand. Ein altes nicht mehr sicheres Paket bleibt nicht unbegrenzt als stiller Dauerzustand akzeptiert.

Updateablauf: Release verifizieren → Artefakte und Reserve vorladen → aktive Jobs geordnet drainen → Lease-/Quellzustände abgleichen → Zustands-/Backendkonfiguration sichern → betroffene Komponente stoppen → Migration/Update → Start-/API-/Repositorytests und kleine Testsicherung → wieder freigeben. Objekt-/Jobidentitäten überleben das Update. Ein Controllerneustart darf allein keine neue Basissicherung auslösen.

### 14.3 Rollback nach Komponente

| Komponente | Rückfall |
| --- | --- |
| Hostimage | Voriger Systemslot; persistente Daten nur mit kompatibler Schema-/Formatversion öffnen. |
| Controller | Voriges Binary nur bei kompatiblem Schema; sonst getestete Datenrückmigration oder wiederhergestellter Zustand plus vollständiger Backendabgleich. |
| Agent/Unraid-Plugin | Voriges lokal vorhandenes signiertes Paket samt kompatiblem Zustand; Quellartefakte nicht voreilig entfernen. |
| PBS-Image | Voriger Digest und Konfigurationssatz nur, wenn Upstream-/Datastoreformate kompatibel bleiben; Major-/Formatmigration separat. |
| DB-Werkzeugimage | Passenden Digest für bestehenden Backup-/Serverstand wiederverwenden. |

Keine automatische Repositoryformatmigration als Nebeneffekt eines Containerupdates. Formatänderungen erfordern vorherigen unabhängigen Rettungsnachweis und einen eigenen Wartungsplan. Neuere Backups werden vor Freigabe eines alten Controllers erneut entdeckt; ein altes SQLite-Backup allein berechtigt nicht zu Retentionaktionen.

## 15. Planungswerte und verbleibende Einrichtungsangaben

| Parameter | Vorgeschlagener Startwert | Bei Einrichtung festzulegen |
| --- | --- | --- |
| Dateisicherung/VMs | täglich, RPO-Ziel 24 Stunden | Datenmenge, Laufzeit, Quelllast, Wartungsfenster. |
| Datenbanklogs | Pakete spätestens alle 5 Minuten, RPO-Ziel 15 Minuten | Lograte, Segmentabschluss, Quelllogreserve und erreichbare Übertragung. |
| Verwaltungszustand | alle 15 Minuten und vor relevanten Änderungen | Externes Recoveryziel und Aufbewahrung. |
| S3-Kopie | nach erfolgreichem Primärjob, eigenes RPO-Ziel 24 Stunden | Uploadrate, Kostenmodell, Konto, Region und Schutzmodus. |
| USB-Kopie | bei registriertem Medium; A/B-Wechsel mindestens wöchentlich vorgeschlagen | Tatsächliche Rotation und außer Haus gelagertes Medium. |
| Restorezeit | aus gemessenem Pfad, Umfang und Aufbauaufwand schätzen | Fachlich gewünschtes RTO je Objekt; keine pauschale Hardwaregarantie. |

RPO bezeichnet den letzten tatsächlich nutzbaren Wiederherstellungszeitpunkt, nicht das Startintervall eines fehlgeschlagenen Jobs. Überschrittene Ziele und fehlende Kopien werden gemeldet. Zeitpläne haben eine explizite Zeitzone; Ereignisse werden intern mit UTC und eindeutiger Ausführungs-ID geführt. Bei Zeitumstellung wird ein Tagesauftrag höchstens einmal ausgeführt, übersprungene lokale Zeiten werden nachgeholt.

Fehlende Angaben blockieren die konkrete Betriebsfreigabe der betroffenen Quelle, nicht die Architektur dieses Dokuments. Gemeinsame Go-Oberfläche und -Dienste, SQLite, restic und PBS-Dienstcontainer sind entschieden; die früher diskutierten Varianten erfordern vor der Implementierungsplanung keine erneute Auswahl.

## 16. Umsetzung und überprüfbare Freigabe

### M0: kritische technische Nachweise

Noch keine schreibenden Versuche an echten Nutzdatenplatten. In isolierten Testumgebungen werden Speicherplaner, Stromausfall/Wiederanlauf, PBS-Container, Unraid-Inkrementrestore, SQLite-Selbstbackup, unabhängiger USB-/S3-Restore und Updateabbruch geprüft. Das Ergebnis ist eine konkrete kompatible Versions-/Hardwarematrix und gemessene Leerlauflast. Das ist kein neuer Variantenvergleich ohne Ende, sondern Prüfung der gewählten Architektur.

### M1: erste durchgängige Appliance

Rocky-Image, ein gemeinsames UI, Controller/SQLite, Agentregistrierung, restic-Dateibackup, Retention, Restore, Selbstsicherung und eigenständige USB-Kopie. Installation, Ersatzbootmedium und Update-/Rollbackpfad gehören bereits dazu. Ein grünes Dashboard allein schließt M1 nicht ab.

### M2: vollständiger vereinbarter Kernumfang

PBS-Container/Proxmox, Unraid-Plugin und VM-Inkremente, Docker-/Datenbankadapter, S3-Archive, LACP/Active-Backup, Schutz-/Prüf-/Benachrichtigungsfunktionen vervollständigen. Alle Abläufe sind über dieselbe UI bedienbar. Physische Windows-Komplettimages bleiben außerhalb dieses Kernumfangs. Der optionale versiegelte Archivmodus hat eine gesonderte Freigabe vor Bewerbung als unveränderbar.

### M3: Auslieferungsfreigabe

Wiederholte Ausfall-, Update-, Restore- und Dauertests, Rettungsmedien, Offlinepakete, Administrator-/Installationsdokumentation und veröffentlichte Unterstützungsgrenzen. Der Release enthält die vollständig qualifizierte Kombination seiner Komponenten und einen Wartungsplan.

| Test | Mindestnachweis |
| --- | --- |
| T01 Anforderungen/Planer | Jede Gruppe bleibt bei beliebigen zwei physischen Datenplattenausfällen innerhalb RAID6; falsche Fehlerdomänen werden abgelehnt. |
| T02 Stromausfall | Native erfolgreiche Punkte bleiben restaurierbar; unbekannte/partielle Versuche werden korrekt abgeglichen. |
| T03 Ressourcen | Leerlaufbudgets mit/ohne Proxmox sowie RAM-/Spool-/Quotagrenzen unter Last prüfen. |
| T04 Dateidaten | Kleine/große Dateien, Metadaten, Quelländerungen, Abbruch und inhaltlicher Restore. |
| T05 Proxmox/PBS | Native Folgebackups, Wiederanlauf des Containers und Restore auf anderes PVE-Testziel. |
| T06 Unraid | Plugin-/Poolstart, libvirt-Checkpoints, verwaiste Jobs, fehlende Bitmaps und Boot aus rekonstruierter Inkrementkette. |
| T07 Datenbanken | Für jede Version Basis, Inkremente/Logs, Lücke, PITR und SQL-/Anwendungsprüfung nach Restore. |
| T08 Archive | USB A und B sowie S3 einzeln ohne Primärspeicher und ursprüngliche SQLite-Datenbank restaurieren. |
| T09 Aufbewahrung | Quell-/Zielpolicies, Pins, Monats-/Jahrespunkte, Logketten, fehlende Medien und GC-Konkurrenz. |
| T10 Sicherheit | Quellzugang kann keine fremden Repositories lesen oder alte Punkte löschen; Helper erlaubt keine freien Rootoperationen. |
| T11 Netzwerk | Ein-/Mehrverbindung, Portverteilung, Linkausfall und automatischer Rückfall bei Fehlkonfiguration. |
| T12 Wartung | Strom-/Netzverlust in Updatephasen, inkompatibles Schema, alter Agent, Ersatzboot und vollständiger Dienstebereichsverlust. |
| T13 Optionaler Object Lock | Unvollständige Versiegelung, alte referenzierte Daten, Delete Marker, manipulierte aktuelle Versionen und Restore aus fixiertem Inventar. |
| T14 Einheitliches UI | Ganze Standardabläufe einschließlich Fehler/Wiederaufnahme, Rollen und Archivrestore ohne Wechsel zu fremden UIs. |
| T15 Verschlüsselung und Datenreduktion | TLS, verschlüsselte lokale/USB-/S3-Ablage, PBS-Clientverschlüsselung, fehlender/falscher Schlüssel, Deduplizierung bei Wiederholung/Teiländerung und inhaltlich geprüfter Restore; Einsparung je Deduplizierungsbereich messen. |
| T16 Spätere Clientplattformen | Protokoll-/Modelltests berücksichtigen macOS arm64/amd64 von Anfang an; die spätere Mac-Freigabe verlangt native Dienst-, Datenschutz-, Metadaten- und Restoretests. Cross-Compilation allein gilt nicht als Clientfreigabe. |
| T17 Monitoring | Echte Prometheus-Scrapes für Host-/Fachmetriken, mTLS-/Firewall-Negativtests, korrekte Alarme bei fehlenden/veralteten Daten, RPO/Archiv-/Prüfalter und Hostfehlern; Controllerausfall lässt Node Exporter erreichbar, Monitoringausfall lässt Backups/Restore weiterlaufen. Last und Labelgrenzen nachweisen. |
| T18 QNAP-Quellen | QTS und QuTS hero je konkreter Modell-/Firmware-/Zugriffskombination: Erst-/Folgesicherung und Teiländerung, geschützte Identität/Transport, Snapshotbindung bzw. explizites Liveprofil, ACL-/Metadatenrestore, NAS-/Linkausfall und fehlende Freigabe. Isolierter Ersatz-NAS-Restore sowie unabhängiger USB-/S3-Restore ohne Original-NAS; keine pauschale App-/LUN-/Geräterettungszusage aus Dateibackup. |

Scheitert ein Muss-Nachweis, wird der betroffene Adapter bzw. Release nicht freigegeben. Leistungszahlen werden gemessen und veröffentlicht; technische Tatsachen werden nicht durch alternative Beschriftung ersetzt.

## 17. Quellen und Entscheidungsstand

Für das Konzept wurden offizielle Projekt-/Herstellerdokumentationen verwendet, für API-/Betriebsfragen zusätzlich Context7. Die Quellen belegen Mechanismen der Einzelkomponenten; sie belegen keine bereits getestete Ur-BackupOS-Gesamtlösung. Die vorgeschlagenen Ressourcen-, Intervall- und Belegungswerte stammen aus diesem Konzept und müssen gegen die Referenzinstallation geprüft werden.

- [Rocky Linux 10.1 und CPU-/Systembasis](https://docs.rockylinux.org/releases/release_notes/10_1/)
- [Linux Ethernet Bonding](https://docs.kernel.org/networking/bonding.html)
- [SQLite-WAL](https://www.sqlite.org/wal.html), [synchronous](https://www.sqlite.org/pragma.html#pragma_synchronous), [Online Backup](https://www.sqlite.org/backup.html)
- [rest-server](https://github.com/restic/rest-server), [restic-Backends](https://restic.readthedocs.io/en/stable/030_preparing_a_new_repo.html), [Kopien](https://restic.readthedocs.io/en/stable/045_working_with_repos.html), [Aufbewahrung](https://restic.readthedocs.io/en/stable/060_forget.html)
- [PBS-Installation](https://pbs.proxmox.com/docs/installation.html), [Datastores und S3](https://pbs.proxmox.com/docs/storage.html), [Sync](https://pbs.proxmox.com/docs/managing-remotes.html), [Releasehistorie](https://pbs.proxmox.com/wiki/Roadmap)
- [Podman/Quadlet](https://docs.podman.io/en/latest/markdown/podman-systemd.unit.5.html)
- [libvirt-Backupformat](https://www.libvirt.org/formatbackup.html), [Inkremente](https://www.libvirt.org/kbase/internals/incremental-backup.html)
- [Unraid-Startablauf](https://docs.unraid.net/unraid-os/troubleshooting/common-issues/boot-and-startup-failures/), [Anwendungen und Templates](https://docs.unraid.net/unraid-os/manual/applications/)
- [PostgreSQL-Basis](https://www.postgresql.org/docs/current/app-pgbasebackup.html), [WAL/PITR](https://www.postgresql.org/docs/17/continuous-archiving.html)
- [MariaDB-Inkremente](https://mariadb.com/docs/server/server-usage/backup-and-restore/mariadb-backup/incremental-backup-and-restore-with-mariadb-backup)
- [MySQL-PITR](https://dev.mysql.com/doc/refman/8.4/en/point-in-time-recovery.html)
- [AWS Object Lock](https://docs.aws.amazon.com/AmazonS3/latest/userguide/object-lock.html), [Archivrestore](https://docs.aws.amazon.com/AmazonS3/latest/userguide/restoring-objects.html)
