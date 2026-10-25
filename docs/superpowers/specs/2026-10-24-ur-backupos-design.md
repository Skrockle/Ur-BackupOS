# Ur-BackupOS: Gesamtentwurf

> Architekturstand abgelöst am 25. Oktober 2026 durch das [technische Gesamtkonzept 1.0](2026-10-25-ur-backupos-technical-concept.md). Dieses Dokument bleibt als Anforderungs- und Diskussionshistorie erhalten. Für aktuelle technische Entscheidungen, insbesondere PBS ohne VM, Komponentenpflege und Clientverteilung, gilt das neue Konzept.

Stand: 24. Oktober 2026. Status: Entwurf zur Freigabe, keine Implementierungs- oder Produktionszusage.

Diese Überarbeitung ergänzt Datenoptimierung, Netzwerkbetrieb und die Bewertung zusätzlicher Archive auf USB-Platten und S3-Speicher. Vom Nutzer vorgegeben sind überwiegend 2,5-/10-Gbit-LAN, optional LACP und eine durchgängig einheitliche Oberfläche für sämtliche Verwaltungsfunktionen. Vollständiger Restore physischer Windows-PCs auf eine leere Ersatzplatte soll später optional hinzukommen. Die nachfolgend als Vorschlag bezeichneten Standardwerte und Backendzuordnungen sind Entwurfsentscheidungen dieser Überarbeitung und noch keine bestätigten Produktvorgaben.

## 1. Ziel und Grenzen

Ur-BackupOS wird eine Rocky-Linux-basierte Backup-Appliance mit gemeinsamer Weboberfläche für Speicher, Sicherungen, Wiederherstellung und Systemverwaltung. Es ist kein TrueNAS-Fork mehr. TrueNAS dient als Funktionsreferenz für NAS-Verwaltung, Veeam als Referenz für Aufbewahrung.

Das System nimmt Backups anderer Rechner entgegen. Es stellt keinen aktiven VM-/Datenbankspeicher bereit und betreibt keine Benutzer-VMs oder Benutzeranwendungen. Interne Sicherungsdienste sind davon getrennt zu betrachten. NAS-Freigaben werden getrennt von internen Backup-Repositories verwaltet; Backup-Repositories werden nicht pauschal schreibbar freigegeben.

Erste Quelltypen: Dateibestände unterstützter Rechner, Proxmox VE und Unraid. Docker-Anwendungen und Datenbanken sind eigenständige Sicherungsobjekte. UrBackup-Kompatibilität und spätere physische Windows-Images werden als optionale Adapter bewertet; sie legen die allgemeine Dateibackupengine nicht mehr fest.

## 2. Architekturentscheidung

Rocky Linux bleibt verbindliche Hostbasis. Keine eigene Entwicklung eines RAID-Algorithmus, Dateisystems oder Proxmox-Backup-Protokolls in der ersten Version.

Die Verwaltung besteht aus Weboberfläche, API, persistentem Jobdienst und privilegiertem Speicherexecutor. Ein eigener Host-Agent koordiniert vorhandene Backupengines und Quelladapter auf unterstützten Hosts. Plattformadapter melden Fähigkeiten, Voraussetzungen und Grenzen an die gemeinsame Oberfläche. Die Backendentscheidung berücksichtigt den gesamten Weg bis zur unabhängig restaurierbaren USB-/S3-Zweitkopie. UrBackup ist ein optionaler Backendkandidat und wird nicht als universelles Hypervisor- oder Datenbankbackend ausgegeben.

Jobzustände und externe Ressourcen werden persistent verfolgt. Nach Neustart oder Verbindungsverlust wird der tatsächliche Zustand abgeglichen, bevor ein Auftrag wiederholt wird. Gleichzeitige widersprüchliche Speicheroperationen werden gesperrt. Keine frei zusammengesetzten Shellbefehle aus Benutzerfeldern.

### 2.1 Steuerung, Datenpfad und Backendvertrag

Die API plant und überwacht Aufträge; Nutzdaten fließen direkt zwischen Quelladapter und zuständigem Sicherungsbackend. Weboberfläche und Verwaltungsdatenbank werden nicht zum Durchleitungspunkt aller Backupdaten. Der privilegierte Executor erhält eng begrenzte, validierte Operationen; Backenddienste und Quellagenten erhalten eigene Identitäten und nur die notwendigen Rechte.

Jeder Adapter beschreibt versioniert: unterstützte Quellversionen, Konsistenzverfahren, Änderungserkennung, Deduplizierungseinheit und -bereich, Transport-/Speicherkompression, Verschlüsselung, Wiederaufnahme, Aufbewahrung, Integritätsprüfung und Restoreziele. Die Oberfläche zeigt gewünschte und tatsächlich wirksame Einstellungen einschließlich ihrer Ausführungsseite. Ein allgemeiner Schalter darf keine Fähigkeit vortäuschen, die das Backend nicht besitzt.

Ein Wiederherstellungspunkt gilt erst als erfolgreich, wenn das Backend seinen vollständigen Abschluss einschließlich dauerhafter Daten- und Metadatenablage bestätigt hat. Empfangene Bytes, temporäre SSD-Dateien und Fortschritt 100 % reichen dafür nicht. Stromausfalltests prüfen diese Zusage über alle Speicher- und Virtualisierungsschichten. Integritätsprüfung und praktischer Restoretest haben davon getrennte Zustände.

Aufträge definieren gewünschtes RPO (maximales Alter eines brauchbaren Sicherungspunkts), Priorität, Restoreziel und RTO (angestrebte maximale Wiederherstellungsdauer). Nicht eingehaltene Ziele werden sichtbar. Quellcheckpoints, Logketten und Wiederanlaufaktionen gehören zur persistenten Auftragsbeschreibung; ein Neustart darf sie weder versehentlich freigeben noch unbegrenzt vergessen.

### 2.2 Einheitliche Produktoberfläche und Cockpit

Eine uniforme Oberfläche ist eine verbindliche Grundanforderung und bestimmt die Integrationsarchitektur. Backup, Restore, Speicher, Netzwerk und Systemverwaltung gehören zu einer gemeinsamen Anwendung mit gemeinsamer Anmeldung, Navigation, Rollenprüfung und Bedienlogik. Die Backendwahl darf keinen Wechsel zu einer anderen Verwaltungsoberfläche verlangen.

Cockpit ist eine optionale Integrationsbasis und keine zu erhaltende Produktvorgabe. Zunächst wird geprüft, ob eine Cockpit-Erweiterung die vollständige Ur-BackupOS-Oberfläche mit konsistenter Gestaltung und vollständigen Abläufen tragen kann. Falls dies nicht ohne wesentliche Brüche möglich ist, ist die vollständige Ablösung von Cockpit durch eine eigene gemeinsame Ur-BackupOS-Oberfläche vom Nutzer ausdrücklich erlaubt. In dieser Variante wird Cockpit nicht als zweite Verwaltungsoberfläche ausgeliefert; die Appliance benötigt weder Cockpit-Pakete noch dessen Webdienst. Die benötigten Funktionen werden vollständig in Ur-BackupOS bereitgestellt und binden vorhandene Systemdienste über geeignete Schnittstellen ein. Die uniforme Oberfläche hat Vorrang vor der Wahl des UI-Unterbaus. [Cockpit](https://cockpit-project.org/), [Cockpit-Erweiterungen](https://github.com/cockpit-project/cockpit/blob/main/doc/modules/guide/pages/packages.adoc).

Die nativen UrBackup-/PBS-Oberflächen werden nicht als reguläre Produktseiten eingebettet oder verlinkt, um fehlende Integration zu ersetzen. Alle freigegebenen Standardaufgaben müssen innerhalb von Ur-BackupOS vollständig durchführbar sein. Derselbe Speicher- und Netzwerkzustand darf nicht von zwei unabhängigen Verwaltungswegen widersprüchlich verändert werden; auch wiederverwendete Cockpit-Funktionen müssen die Auftrags-, Sperr- und Berechtigungsregeln der Appliance einhalten.

## 3. Speicher

Vorgesehener Aufbau von unten nach oben:

1. Physische Laufwerke mit stabilen Gerätekennungen und verwalteten Partitionen.
2. Linux-Software-RAID6-Gruppen über geeignete Laufwerksbereiche.
3. LUKS2 je RAID-Gruppe.
4. LVM mit Thin-Pool und getrennten logischen Volumes.
5. XFS-Dateisysteme für Backup-Repositories und Dienste.

Bei gleich großen Laufwerken beginnt der Aufbau mit einer RAID6-Gruppe. Bei gemischten Größen können zusätzliche Bereiche weitere Gruppen bilden. Jede Gruppe muss den Ausfall zweier beliebiger physischer Laufwerke verkraften. Mehrere Partitionen derselben Platte zählen niemals als unabhängige Fehlerdomänen. Nicht redundant nutzbare Restkapazität wird als reserviert angezeigt.

Der Planer berechnet Kapazität, Gruppen, physische Fehlerdomänen, Restflächen und erforderliche Umbauten. LVM verbindet Kapazität; es garantiert keinen addierten Durchsatz über mehrere Gruppen. Keine garantierte lineare Leistungssteigerung pro neuer Platte.

Eine Erweiterung wird vorab simuliert und als konkreter Plan angezeigt. Während der Ausführung werden Vorbedingungen, Fortschritt und Wiederaufnahmeinformationen gespeichert. Die konkrete Unterstützung sicherer Reshapes, insbesondere nach Stromausfall, ist vor Freigabe echter Datenträgeroperationen nachzuweisen. Konfiguration und RAID-/LVM-/LUKS-Metadaten erhalten ein exportierbares Wiederherstellungspaket ohne ungeschützte Schlüssel.

XFS lässt sich nicht verkleinern. Die erste Version bietet deshalb kein allgemeines Entfernen eines Laufwerks oder Verkleinern eines bestehenden Pools an. Geräteersatz und Kapazitätserweiterung sind getrennte Vorgänge.

RAID-Parität ersetzt keine durchgehenden Nutzdatenprüfsummen. Prüfungen der Backupformate, Integritätsprüfungen und Restoretests werden separat erfasst.

XFS bleibt die vorgesehene Ablage. Inhaltsdeduplizierung und Kompression werden durch das Backupformat beziehungsweise Backend erbracht; XFS-Reflinks allein erkennen keine gleichen Inhalte und komprimieren keine Daten. Eine zusätzliche transparente Deduplizierungsschicht wie VDO oder ein FUSE-Kompressionslayer gehört nicht zum Standardaufbau. Sie wäre ein separat zu prüfender Architekturwechsel mit eigenen Ressourcen-, Fehler- und Wiederherstellungsanforderungen.

Die Kapazitätsplanung rechnet zunächst ohne erwartete Datenreduktion. Ausgewiesen werden Dateisystembelegung, Thin-Pool-Daten und -Metadaten, Snapshotbelegung sowie Arbeitsreserve für den größten zugelassenen Auftrag und Wartung. Bei fehlender Reserve werden neue Aufträge kontrolliert zurückgestellt; laufende Jobs müssen vor Erreichen harter Grenzen abbrechen können. Schutzfristen werden auch bei Platzmangel nicht automatisch aufgehoben. Freier Platz im Dateisystem ist erst nach unterstützter Freigabe/TRIM auch wieder freie Thin-Pool-Kapazität; dieser Weg wird mit Verschlüsselung und Snapshots geprüft.

## 4. Bereiche und Bootmedium

- Systemimage: USB-Stick oder internes Bootlaufwerk.
- Interne Dienste: Datenbank, Katalog, Konfiguration und dauerhafte Protokolle; optional eigener SSD-Bereich, einzeln oder gespiegelt.
- Sicherungsdaten: HDD-Pool.
- Temporäre Daten: begrenzter RAM-Bereich oder geeigneter persistenter Arbeitsbereich.

Der SSD-Bereich ist kein impliziter Schreibcache. Sein Ausfall muss durch dokumentierte Wiederherstellung von Konfiguration und Katalog beherrschbar sein. Getrennte SSD-/HDD-Snapshots sind nicht automatisch gemeinsam konsistent.

Wiederaufbaubare Suchkataloge und Caches werden von unverzichtbaren Backendmanifesten und Indizes unterschieden. Letztere müssen mit den zugehörigen Sicherungsdaten geschützt werden. Die Verwaltungsdatenbank allein darf nicht die einzige Beschreibung vorhandener Backups sein. Nach Neuinstallation müssen erhaltene Repositories wieder erkannt und über den jeweiligen Backend-Rettungsweg restauriert werden können.

USB-Betrieb ist als Appliance-Image mit wenig Schreibzugriffen vorgesehen. Systemabbild im RAM oder eine gleichwertig schreibgeschützte Ausführung wird im Boot-Prototyp bewertet. Dieselben Releases sollen für USB und interne Laufwerke gelten. Updates benötigen Integritätsprüfung, vorherige Version und eine Strategie für Datenbankmigrationen; ein altes Systemimage allein garantiert kein sicheres Rollback.

## 5. Verschlüsselung und Entsperrung

LUKS2 liegt unterhalb der LVM-Schicht, sodass auch Snapshot-Inhalte und LVM-Metadaten verschlüsselt gespeichert werden.

Entsperrquellen: manuelle Passphrase, TPM, Schlüsseldatei auf USB oder Schlüsseldatei auf Netzwerkfreigabe. Ein separater Wiederherstellungsschlüssel wird unterstützt. Geheimnisse werden nicht protokolliert oder ungeschützt exportiert.

Für Netzwerkquellen müssen Netzwerkkonfiguration und notwendige Zugangsdaten vor Poolentsperrung erreichbar sein. Zirkuläre Abhängigkeiten werden abgelehnt. Ist die Quelle nicht erreichbar, startet die Verwaltung mit gesperrtem Pool, meldet den Zustand und wiederholt den Zugriff begrenzt; Backupdienste bleiben angehalten. Kein stiller Wechsel zu unverschlüsselter Speicherung.

Ein Schlüssel auf dem Bootstick schützt nicht gegen dessen gemeinsamen Diebstahl mit den Datenplatten. Diese Schutzgrenze wird bei der Einrichtung erklärt.

Transportverschlüsselung, LUKS-Verschlüsselung der Appliance und optionale clientseitige Ende-zu-Ende-Verschlüsselung werden getrennt ausgewiesen. LUKS schützt einen entsperrten Server nicht gegen dessen Administrator. Bei Ende-zu-Ende-Verschlüsselung erfolgen Inhaltsvergleich und Kompression vor der Nutzdatenverschlüsselung auf der Quelle; der Server kann den Klartext nicht nachträglich optimieren. Backendschlüssel und Wiederherstellungsschlüssel brauchen einen unabhängig von der Appliance aufbewahrten, getesteten Exportweg.

## 6. Sicherungsverfahren und Clients

Nach der ersten Basissicherung soll der Regelbetrieb inkrementell erfolgen. Änderungserkennung, übertragene Bytes und zusätzlich gespeicherte Bytes werden getrennt ausgewiesen. Vollständiges Lesen mit anschließender Deduplizierung darf nicht als vermiedener Quell-I/O dargestellt werden.

- Dateien: bestehende Engine hinter dem eigenen Agenten; restic als vorläufig bevorzugten Kandidaten und Kopia als Vergleich anhand von Abschnitt 6.6 prüfen.
- Physische Windows-PC-Images: spätere optionale Erweiterung, etwa über UrBackup; Client-/Dateisystemfähigkeiten und vollständigen Rettungsweg separat nachweisen.
- Proxmox: native inkrementelle Sicherung mit PBS-Backend als bevorzugte Richtung. Wiederholte vollständige vzdump-Archive erfüllen die Anforderung nicht.
- Unraid-VMs: QEMU/libvirt-basierte Änderungserkennung und Backupadapter, abhängig von Hostversion und Diskformat. Basiskopie, Checkpoints, Abbruch und Restore müssen gemeinsam getestet werden.
- Docker: Containerdefinition, Netzwerke, Image-Referenzen, Volumes, Bind-Mounts und Anwendungsdaten. Compose-Dateien nur dann, wenn vorhanden; Unraid-Templates werden berücksichtigt. Ein Containerexport oder docker.img allein ist kein vollständiges Anwendungsbackup.

Bei nicht unterstützten Verfahren zeigt der Agent einen blockierenden Fähigkeitsstatus oder einen ausdrücklich gewählten Ersatzmodus. Kein stiller Wechsel zu laufenden, unkoordinierten Dateikopien.

Unterbrechungen sind pro Auftrag konfigurierbar: Wartungsfenster, maximale Dauer und Verhalten bei Überschreitung. Vorbereitung, Stilllegung, Sicherungspunkt, Wiederanlauf und Transfer sind eigene Phasen. Wiederanlauf muss auch nach Fehlern sichergestellt werden. Kurze Unterbrechungen sind nur möglich, wenn der Quellhost einen geeigneten Sicherungspunkt bereitstellt.

### 6.1 Entscheidung zur Datenoptimierung

Deduplizierung und Kompression werden als ergänzende Funktionen eingeplant. Vorschlag: Verfahren der nach Abschnitt 6.6 ausgewählten bestehenden Engines nutzen, statt in Version 1 einen gemeinsamen Chunkstore oder ein eigenes Übertragungsprotokoll zu entwickeln. Es gibt keine zugesagte Deduplizierung zwischen unterschiedlichen Backendformaten oder unabhängigen Archivzielen.

| Verfahren | Bevorzugter Ort | Nutzen und Grenze |
| --- | --- | --- |
| Änderungserkennung durch Journal, Bitmap oder native Datenbanklogs | Quelle | Vermeidet erneutes Lesen unveränderter Nutzdaten, sofern die Quelle dies zuverlässig unterstützt. |
| Inhaltsvergleich vor Upload | Client mit Backendabgleich | Spart Übertragung bereits bekannter Inhalte; ohne Änderungserkennung kann trotzdem vollständiges Lesen nötig sein. |
| Transportkompression | Client vor Verschlüsselung | Spart Netzwerkbytes gegen CPU-Aufwand auf beiden Seiten. |
| Deduplizierte Ablage | Backupbackend | Spart zusätzliche Speicherung; spart allein keine bereits erfolgte Übertragung. |
| Speicherkompression | Client im Zielformat oder Backend | Spart Schreibvolumen und Kapazität; bei ausschließlicher Serverkompression bleiben Netzwerkbytes unverändert. |
| Bündelung, offene Verbindungen und begrenzte Parallelität | Beide Seiten | Verringert Verwaltungsaufwand; zu viele parallele Zugriffe können HDD-Durchsatz verschlechtern. |

Konzeptioneller Datenfluss für ein chunkbasiertes Backend; native Backends dürfen Schritte zusammenfassen:

```text
Quelle: konsistenter Sicherungspunkt → Änderungen bestimmen → lesen
        → backendgerechte Blöcke/Chunks und Inhaltskennungen
        → vorhandene Inhalte im erlaubten Bereich wiederverwenden
        → fehlende Inhalte komprimieren → optional Ende-zu-Ende verschlüsseln
        → authentifiziert und transportverschlüsselt übertragen
Server: Daten/Referenzen prüfen → dauerhaft ablegen
        → vollständigen Wiederherstellungspunkt abschließen und bestätigen
```

Reihenfolge, Chunkgröße, Codec und Hashverfahren folgen dem jeweiligen Backendformat. Keine vorgeschalteten monolithisch komprimierten Archive für Daten, die anschließend effizient dedupliziert werden sollen. Native Datenbankformate bleiben maßgeblich; ihre eigene Kompression wird mitbetrachtet. Zweifache Kompression wird vermieden, soweit das Backend dies steuern lässt.

### 6.2 Verbindliche Grenzen je Backendkandidat

Die Matrix beschreibt Kandidaten und deren Grenzen; sie fordert nicht die gleichzeitige Implementierung aller Engines. Die Auswahl erfolgt nach Abschnitt 6.6.

| Pfad | Geplanter Funktionsumfang | Vor Freigabe nachzuweisen |
| --- | --- | --- |
| Dateisicherung mit restic oder Kopia | Native inhaltsbasierte Deduplizierung, Kompression und Verschlüsselung; eigener Agent für Registrierung und Ablaufsteuerung. | Plattformmetadaten, Konsistenzpunkt, Ressourcenverbrauch, Archivkopie nach USB/S3 und Restore ohne ursprüngliche Appliance. |
| UrBackup-Dateisicherung | Native dateibasierte Deduplizierung und Änderungserkennung; optional clientseitiges Hashing und Blockdifferenztransfer entsprechend Version/Verbindungsmodus. | Ob gleiche Dateien vor Upload erkannt werden; reale Quelllese- und Netzwerkersparnis. Kein allgemeines Chunk-Deduplizierungsversprechen für veränderte Dateien auf XFS. |
| UrBackup-Images | Native Änderungserkennung und unterstütztes komprimiertes Imageformat. | Format-/Client-/XFS-Matrix, Inkrementketten und Restore; Transport- und Imagekompression getrennt ausweisen. |
| Proxmox über PBS | Native Chunk-Deduplizierung und Zstandard-Kompression auf dem Quellpfad; bestehendes PBS-Protokoll. | Nutzbarer Dirty-Bitmap-Pfad, CPU-Kosten, Datastorebetrieb unter Rocky und Schlüsselwiederherstellung. |
| Docker-Dateidaten auf unterstützten Linux-Quellen | Konsistent bereitgestellte Dateibestände mit der ausgewählten Dateibackupengine übertragen; vorhandener PBS-Dateiclient als gesonderter Kandidat bei begründetem Integrationsvorteil. | Agent-/Clientpaket, Metadaten-/Dateirestore, Archivkopie und Zusammenspiel mit Anwendungssicherungspunkt. |
| Unraid-VMs und Datenbankartefakte | Native Inkrement-/Logerzeugung, danach ein nachgewiesener bestehender Transportpfad. | Zuordnung von Quellinkrementen und Backend-Wiederherstellungspunkten; kein automatisches PBS-CBT-Versprechen durch bloßes Ablegen von Image- oder Backupdateien. |

UrBackup dokumentiert Kompression im Internet-Verbindungsmodus; daraus folgt keine allgemeine LAN- oder XFS-Dateikompression. Der geschützte Internet-Verbindungsmodus darf im LAN als Kandidat vermessen werden, wird aber nicht ungeprüft zum Standard. Das ältere 2.5-Handbuch und die aktuelle Featureliste unterscheiden sich bei Image-/XFS-Angaben; die freigegebene Versionsmatrix entscheidet. [UrBackup-Handbuch](https://www.urbackup.org/administration_manual.html), [UrBackup-Funktionen](https://www.urbackup.org/features.html).

PBS verwendet für Imagebackups feste, für Dateisicherungen inhaltsabhängige Chunkgrenzen. Deduplizierung erfolgt innerhalb eines Datastores; unterschiedliche Verschlüsselungsschlüssel begrenzen die Wiederverwendung. Das native Format verwendet Zstandard. Daraus folgt kein frei einstellbarer Kompressionslevel für jeden Adapter. [PBS-Architektur](https://pbs.proxmox.com/docs/technical-overview.html), [PBS-Datenformat](https://pbs.proxmox.com/docs/file-formats.html).

### 6.3 Kleine Dateien und große Datenmengen

**Viele kleine Dateien:** Verzeichnisdurchlauf, Metadaten, Latenz und Repositoryoperationen werden separat vermessen. Wo das Backend es unterstützt, werden Datei-/Hashanfragen gebündelt, Verbindungen wiederverwendet und Daten in indizierten Archiv-/Chunkströmen verarbeitet. Ein Dateirestore muss möglich bleiben, ohne den gesamten Datenbestand wiederherzustellen. Bei UrBackup bleibt die native Ablage erhalten; nachträgliches Umpacken durch Ur-BackupOS würde dessen Verwaltung und Restore gefährden. Schnellere SSD-Kataloge beschleunigen nicht automatisch alle HDD-Verzeichnisoperationen.

**Große Dateien und Images:** Geänderte Bereiche möglichst quellnah bestimmen; für unveränderte Bereiche vorhandene Referenzen verwenden. Ohne gültige Checkpoints/Bitmaps erfolgt ein sichtbarer Neuabgleich beziehungsweise eine neue Basissicherung. Spärliche Dateien, Nullbereiche und Gast-TRIM werden nur im nachgewiesenen Quell-/Backendpfad optimiert. Übertragung läuft mit begrenzten Puffern als Pipeline; eine vollständige RAM-Kopie oder ein zusätzlicher vollständiger SSD-Zwischenstand ist keine Voraussetzung.

**Komprimierte oder verschlüsselte Quelldaten:** Wenig zusätzliche Reduktion erwarten und Kapazität entsprechend planen. Innerhalb eines bereits verschlüsselten Gastlaufwerks kann der Adapter Klartextähnlichkeit nicht erkennen. Für Datenbanken zählt zuerst die native Konsistenz-/Logstrategie; Deduplizierung ersetzt keine solchen Inkremente.

### 6.4 Profile und Ressourcensteuerung

Vorschlag für die gemeinsame Oberfläche; angeboten werden ausschließlich die vom Adapter tatsächlich steuerbaren Optionen:

| Profil | Verhalten |
| --- | --- |
| Automatisch, vorgeschlagener Standard | Native Deduplizierung nutzen; Kompression und Parallelität nach gemessenem Engpass und verfügbaren Backendoptionen wählen. |
| Client schonen | CPU-/I/O-Budget auf der Quelle begrenzen; optionale Transportkompression reduzieren, wenn unterstützt. Die mögliche Mehrlast auf Netz und Speicher anzeigen. |
| Netzwerk sparen | Unterstützten Inhaltsabgleich vor Upload und Transportkompression bevorzugen; Quelllese- und CPU-Aufwand sichtbar machen. |
| Durchsatz | Schnelle native Codecs/Standardeinstellungen und begrenzte parallele Jobs bevorzugen; keine Integritäts- oder Dauerhaftigkeitsgarantien abschalten. |

Automatik beginnt mit einem nachvollziehbaren Backendstandard. Messwerte eines Jobs können Einstellungen des nächsten Jobs innerhalb konfigurierter Grenzen anpassen; wiederholte kleine Schwankungen lösen keinen Profilwechsel aus. Codec-/Format-/Schlüsselwechsel und Repositorymigrationen benötigen eine eigene geplante Aktion. Unsteuerbare Optionen bleiben als Backendvorgabe sichtbar.

Wenn eine bestehende Anbindung Codec und Level frei wählen lässt, ist Zstandard mit niedrigem Level, zunächst 1–3 als Benchmarkkandidat, vorgeschlagen. Es werden keine anderen Codecs in native PBS-/UrBackup-Formate hineingezwungen. Bei unterstützter adaptiver Kompression entscheidet eine begrenzte Stichprobe über den Nutzen; der Standard wird durch Messung von CPU-Zeit, Netzwerk- und Speicherbytes festgelegt. Höhere Kompression ist kein pauschaler Geschwindigkeitsgewinn. [Zstandard](https://github.com/facebook/zstd).

Schedulergrenzen gelten je Quelle, Backend und Pool für CPU, RAM, Quell-I/O, Netzwerk, temporären Speicher und gleichzeitige Jobs. Begrenzte Warteschlangen und Backpressure verhindern unbegrenztes Puffern. Restore, Logkontinuität und RAID-Wiederaufbau werden bei der Priorisierung berücksichtigt. Wiederaufnahme nutzt ausschließlich Backendmechanismen; sonst beginnt ein neuer Versuch auf einem gültigen Sicherungspunkt. Teilübertragungen werden nicht als erfolgreiche Backups gezählt.

### 6.5 Deduplizierungsbereich und Integrität

Vorschlag: Inhalte nur innerhalb einer expliziten Vertrauensdomäne gemeinsam nutzen. Getrennte Berechtigungen allein bedeuten noch keinen getrennten Deduplizierungsbereich; bei PBS sind Namespaces kein Ersatz für getrennte Datastores. Bei UrBackup kann eine Trennung eigene Serverinstanzen/Repositories erfordern. Keine hostübergreifenden Inhaltsabfragen für nicht vertrauenswürdige Clients ohne nachgewiesene Isolation; eine Inhaltskennung ist keine Leseberechtigung.

Es werden backendnative kryptografische Inhaltskennungen verwendet; ein schneller Grenzfindungs-Hash oder CRC allein ist kein Integritätsnachweis. Geteilte Inhalte erhöhen die Auswirkung eines defekten Datenblocks auf mehrere Sicherungspunkte. Regelmäßige Backendverifikation, Dateisystem-/RAID-Prüfung, unabhängige Zweitkopie und praktische Restoretests ergänzen sich. Auch eine synthetisch vollständige Sicherung ist nur restaurierbar, wenn sämtliche referenzierten Inhalte vorhanden sind.

### 6.6 Backendbewertung über den gesamten Sicherungsweg

Die wichtigsten Auswahlkriterien gelten in dieser Reihenfolge: nachgewiesene vollständige Wiederherstellung; Konsistenz und Integrität; Schutz gegen Verlust oder kompromittierte Quellen/Appliance; unabhängige Aufbewahrung und Wiederherstellung der Zweitkopie; Betriebs- und Formatpflege; danach Datenreduktion, Durchsatz und Gesamtkosten. Ein nicht bestandener Restore- oder Schutztest kann nicht durch bessere Geschwindigkeit aufgewogen werden. Eine Funktionsliste ist kein Zuverlässigkeitsbenchmark.

| Kandidat | Eignung für unser Ziel | Entscheidende Grenze/Prüfung |
| --- | --- | --- |
| restic | Bevorzugter Prüfkandidat für Datei-/Anwendungsartefakte und eigenständige USB-/S3-Repositories; native Auswahl und Kopie von Wiederherstellungspunkten. | Eigener Agent und zentrale Steuerung erforderlich; Quellkonsistenz, Windows-Metadaten, Repositorywartung und S3-Löschschutz gemeinsam testen. Kein vollständiger PC-Image-/Hypervisoradapter allein durch Datei-Backup. |
| Kopia | Vergleichskandidat mit Chunk-Deduplizierung, steuerbarer Kompression und Repositoryreplikation. | Blob-Synchronisierung und Migration in unabhängige Repositories unterscheiden; gewünschte Zielaufbewahrung und Berechtigungsisolation nachweisen. |
| PBS | Bevorzugter Proxmox-Pfad mit nativer VM-/Containerintegration und backendgerechter Zweitkopie. | Rocky-Betriebsweg, Wechselmedien, S3-Cache und Rettung nach Hostverlust nachweisen; kein allgemeiner Ersatz für beliebige Quelladapter. |
| UrBackup | Optional für bestehende UrBackup-Clients und spätere physische Windows-Images. | Eigenständige USB-/S3-Archivierung samt Katalog, Imageabhängigkeiten und Rettungsweg benötigt einen separaten Nachweis. Kein zusätzlicher Pflichtdienst allein wegen des Projektnamens. |
| Eigene Backupengine | Erst bei einem belegten, mit bestehenden Engines nicht erfüllbaren Muss-Kriterium erneut bewerten. | Eigene Formate, Krypto, Chunkindex, GC, Reparatur und langfristige Lesbarkeit wären dauerhaft zu pflegen. In der ersten Version ist dieser Umfang nicht vorgesehen. |

Vorläufige Entwurfsrichtung: eigene Produktoberfläche, API, Host-Agent und Plattformadapter; eine ausgewählte bestehende Dateibackupengine plus PBS für Proxmox. Unraid und Datenbanken erzeugen weiterhin ihre nativen konsistenten Sicherungspunkte/Inkremente. Es werden nicht alle Backends vorsorglich parallel eingebaut. Die endgültige Dateibackupengine wird erst nach dem USB-/S3-/Restorevergleich in Stufe 1 festgelegt.

Belege zur Einordnung: [restic-Repositorykopien](https://restic.readthedocs.io/en/stable/045_working_with_repos.html), [Kopia-Replikation](https://kopia.io/docs/advanced/synchronization/), [Kopia-Snapshotmigration](https://kopia.io/docs/reference/command-line/common/snapshot-migrate/). PBS unterstützt S3-Datastores laut Releasehistorie seit Version 4.2 offiziell; ältere Aussagen zur reinen Vorschau dürfen nicht unverändert übernommen werden. [PBS-Releasehistorie](https://pbs.proxmox.com/wiki/Roadmap).

## 7. Datenbankadapter für Docker

Erster Umfang: PostgreSQL, MariaDB und MySQL.

Erkennung anhand von Image-/Label-/Konfigurationshinweisen, anschließend aktive Prüfung von Typ und Version. Zugangsdaten und Rechte werden geprüft; Erkennung allein bedeutet keine Sicherbarkeit.

- PostgreSQL: konsistente Basissicherung und WAL-Verfahren für nachfolgende Änderungen und zeitpunktbezogene Wiederherstellung.
- MariaDB: kompatible native physische Voll-/Inkrementverfahren, bei Bedarf Binlogs.
- MySQL: konsistente Basissicherung plus Binlogs; Basisverfahren nach unterstützter Version/Edition auswählen, ohne kostenpflichtige Werkzeuge vorauszusetzen.

Die konkrete Versionsmatrix und Toolauswahl werden vor Implementierung des jeweiligen Adapters durch Dokumentation und Integrationstests festgelegt. Ein einheitlicher täglicher SQL-Dump ist kein Ersatz für die geforderte native Inkrementalstrategie.

Geführte Einrichtung: versionierte Anleitung zum Erstellen eines dedizierten Backupbenutzers, Erklärung der erforderlichen Rechte, kopierbare Befehle, Containerhinweise, notwendige Logging-Konfiguration, Zugangstest und Testsicherung. Backup- und Restoreberechtigungen bleiben getrennt. Passwörter können geschützt hinterlegt oder über unterstützte Secret-Quellen bezogen werden.

Der Restore erfasst passende Datenbankversion, Basisbackup, nötige Logs und Anwendungsdaten. Ein gemeinsamer Snapshot allein garantiert keine transaktionale Konsistenz zwischen Datenbank und externen Anwendungsdateien.

## 8. Aufbewahrung, Snapshots und Löschschutz

Gemeinsame Policy-Oberfläche mit backendgerechter Ausführung:

- Kurzfristig nach Tagen oder Anzahl erfolgreicher Wiederherstellungspunkte.
- Optionale Wochen-, Monats- und Jahresaufbewahrung (GFS).
- Ein Punkt kann mehrere Aufbewahrungsregeln erfüllen.
- Abhängige Basissicherungen, Inkremente und Datenbanklogs bleiben erhalten.
- Fehlgeschlagene Jobs ersetzen keinen erfolgreichen Punkt.
- Fehlende Archivpunkte werden angezeigt; Nachholen erfolgt aus einer geeigneten erfolgreichen Sicherung, ohne einen falschen historischen Zeitpunkt zu behaupten.
- Vorschau mit Aufbewahrungsgrund, Schutzfrist und geplantem Löschzeitpunkt.
- Zweitkopien können unabhängige Policies haben.

LVM-Thin-Snapshots haben eigene Aufbewahrungsregeln. Daten- und Metadatenbelegung, Reserve und Kapazitätsgrenzen werden überwacht. Keine unbeschränkte Überprovisionierung als Standardeinstellung. Interne Dienste und Repositories brauchen koordinierte Konsistenzpunkte.

Löschschutz ist optional. Administrative Löschsperre und Schutz gegen kompromittierte Administratorrechte sind unterschiedliche Zusagen. Lokale Snapshots oder Dateiattribute allein werden nicht als unüberwindbare WORM-Garantie beworben. Stärkerer Schutz wird erst angeboten, wenn Bedrohungsmodell und technische Durchsetzung nachgewiesen sind.

Retention löscht über das zuständige Backend. Bei Chunkstores werden freigegebene Daten erst durch dessen Garbage Collection physisch entfernt; bei LVM-Snapshots können alte Blöcke weiter belegt bleiben. Die Oberfläche unterscheidet abgelaufene Wiederherstellungspunkte, noch referenzierte Inhalte und tatsächlich zurückgewonnenen Platz. Garbage Collection muss gleichzeitige Uploads und Restores nach Backendregeln berücksichtigen. Keine eigene Dateilöschung im Chunkverzeichnis. [PBS-Wartung](https://pbs.proxmox.com/docs/maintenance.html).

Eine Zweitkopie liegt außerhalb der ursprünglichen physischen Fehlerdomäne und erhält eigene Zugangsdaten und Löschregeln. Ein weiterer Snapshot desselben Pools ist keine solche Kopie. Replikations- und Restoretests umfassen Backendindizes, nötige Logs und separat gesicherte Schlüssel. Verschlüsselungsschlüsselwechsel können Datenreduktion und Platzbedarf verändern; frühere Schlüssel bleiben bis zum Ende aller davon abhängigen Backups wiederherstellbar.

### 8.1 Eigenständige USB-/S3-Archive

Ein Archivziel muss die ihm zugewiesenen Wiederherstellungspunkte vollständig aus seinen eigenen Daten restaurieren können. Deduplizierung innerhalb dieses Ziels ist erlaubt; Verweise auf Daten, die nur auf der Appliance oder einer anderen USB-Platte liegen, sind unzulässig. Eigene Schlüssel, Herstellerwerkzeuge, benötigte Versionen und Rettungsanleitung werden unabhängig von der ursprünglichen Verwaltungsdatenbank verfügbar gehalten. Ein fehlender Suchkatalog darf den dokumentierten Rettungsweg nicht verhindern.

Archivaufträge kopieren fest ausgewählte, abgeschlossene Sicherungspunkte einschließlich aller benötigten Daten, Metadaten und Datenbanklogs. Die Quelle bleibt bis zum bestätigten Kopierabschluss und der vorgesehenen Zielprüfung vor vorzeitiger Bereinigung geschützt. Dauerhaft fehlende Ziele erzeugen eine sichtbare RPO-/Aufbewahrungsverletzung; sie führen nicht zu unbegrenzter stiller Belegung des Primärspeichers. Vor Erschöpfen der Reserve wird der betroffene Ablauf kontrolliert angehalten und gemeldet.

Jedes Ziel erhält eine eigene Policy, etwa kurze lokale Aufbewahrung und längere Monats-/Jahresarchive. Spiegelung und unabhängiges Archiv sind unterschiedliche Auftragsarten. Löschungen der Quelle werden bei unabhängigen Archiven nicht automatisch weitergereicht. Synchronisierung ohne Löschung ist allein noch kein Nachweis eigener Snapshotaufbewahrung.

Bei restic kann die native Snapshotkopie ein separates Repository mit eigenen Schlüsseln befüllen. Passende Chunkerparameter werden bei der Zielanlage berücksichtigt. Fehlende Inhalte werden im Ziel neu verschlüsselt; bereits kopierte Punkte werden wiedererkannt. CPU-Aufwand, Quelllesevolumen und S3-Verkehr werden gemessen, statt eine reine Dateispiegelung anzunehmen. [restic-Kopien](https://restic.readthedocs.io/en/stable/045_working_with_repos.html), [Implementierung des Inhaltsabgleichs](https://github.com/restic/restic/blob/master/cmd/restic/cmd_copy.go).

Kopias `repository sync-to` repliziert Repositoryblobs und löscht am Ziel standardmäßig nicht. Für eigene Archivschlüssel und Zielpolicies wird der separate Migrationsweg geprüft; eine Blobkopie wird nicht ungeprüft als gleichwertig bezeichnet. [Kopia-Synchronisierung](https://kopia.io/docs/advanced/synchronization/), [Kopia-Migration](https://kopia.io/docs/reference/command-line/common/snapshot-migrate/).

PBS-Inhalte bleiben im PBS-Format und werden über unterstützte Sync-/Datastoreverfahren archiviert. Einen laufenden Chunkstore zusätzlich als beliebige Dateien in eine andere Backupengine einzupacken, ist kein Standardweg: Konsistenz, GC-Konkurrenz und zusätzlicher Restoreaufwand wären gesondert nachzuweisen. Bei UrBackup sind entsprechend dessen Katalog, Dateiverknüpfungen und Imageabhängigkeiten zu erhalten. Ein zusätzliches Dateibackup eines Backendverzeichnisses ist nicht automatisch eine gültige Archivierung.

Verschlüsselte Kopien sind nicht automatisch mit unabhängigen Schlüsseln versehen. Für eine native Neuverschlüsselung benötigt der zuständige Kopierprozess Zugriff auf die erforderlichen Schlüssel. Soll die Appliance keinen Klartextzugriff erhalten, muss dieser Vorgang auf einer autorisierten Quelle erfolgen oder ein nachgewiesener verschlüsselter Replikationsweg mit dessen Schlüsselgrenzen verwendet werden.

### 8.2 USB-Rotation und Offlinebetrieb

Vorschlag: registrierte Wechselplatten A/B mit jeweils eigenständigem Repository, eindeutiger Medienkennung und bei Bedarf zusätzlicher Datenträgerverschlüsselung. Die Einrichtung formatiert kein unbekanntes Medium automatisch. Ein Auftrag prüft Geräte-/Dateisystemkennung, tatsächlichen Mount, Repositorykennung und Platzreserve. Bei fehlendem Mount wird nicht in das darunterliegende Systemverzeichnis geschrieben. Ein A/B-Wechsel verteilt keine zwingend zusammengehörige Backupkette über beide Platten.

Die Oberfläche zeigt je Medium letzte vollständige Kopie, enthaltene Sicherungspunkte, letzten Prüf-/Restoretest, freien Platz und fällige Wartung. Nach Abbruch oder Abziehen wird der tatsächliche Backendzustand geprüft und die Kopie kontrolliert fortgesetzt; ein unvollständiges Archiv erscheint nicht als erfolgreich. Erst nach Schreibabschluss, Flush und sauberem Aushängen wird das Medium als entnehmbar angezeigt. Eine dauerhaft angeschlossene USB-Platte gilt nicht als Offlinekopie.

Das Dateisystem wird je Backend festgelegt. Insbesondere sind PBS-Wechseldatastores auf geeigneten Linux-Dateisystemen vorgesehen; deren Wiederverwendung auf einem Ersatzsystem ist Teil des Tests. USB-/Dateisystemkompatibilität und bequemes Lesen unter Windows sind unterschiedliche Anforderungen. [PBS-Wechselmedien](https://pbs.proxmox.com/docs/storage.html#removable-datastores).

### 8.3 S3, Löschschutz und Kosten

S3 ist ein Objektspeicherziel, keine automatische Zusage von Unveränderbarkeit oder langfristiger Lesbarkeit. Pro freigegebenem Anbieter werden API-/TLS-Verhalten, Zugangstrennung, Listen-/Schreib-/Löschoperationen, Multipart-Abbrüche und Rettung aus einer frischen Installation geprüft. AWS S3 und S3-kompatible Anbieter erhalten keine ungeprüfte gemeinsame Fähigkeitszusage. Primärspeicher und Archiv erhalten getrennte Berechtigungen; Bereinigung und das Ändern von Schutzregeln werden vom normalen Kopierzugang getrennt, soweit das Backend dies zulässt.

Object Lock wird nur zusammen mit dem vollständigen Backup-Lebenszyklus freigegeben. Bei AWS schützt es Objektversionen; neue Versionen und Delete Marker bleiben möglich. Governance- und Compliance-Modus haben unterschiedliche Umgehungsmöglichkeiten. Ein bestandener Upload beweist deshalb noch keinen funktionierenden geschützten Restore. Tests umfassen gesperrte Daten, Repository-Locks, Indexwechsel, Prune/GC und Wiederherstellung nach böswilligen Löschmarkierungen oder Überschreibungen. [AWS Object Lock](https://docs.aws.amazon.com/AmazonS3/latest/userguide/object-lock.html).

Bei deduplizierten Archiven müssen alte gemeinsam genutzte Datenobjekte mindestens so lange erhalten und gegebenenfalls geschützt bleiben wie der letzte auf sie verweisende Sicherungspunkt. Eine neue Manifest-Schutzfrist verlängert nicht automatisch die Frist alter Datenobjekte. Pauschale S3-Lifecycle-Löschung allein nach Objektalter ist für aktive Repositories nicht zulässig. Der Freigabetest muss eine tragfähige Methode für Schutzverlängerung oder abgeschlossene, vollständig geschützte Archivgenerationen nachweisen. Eine beliebige Kombination aus Engine, Default-Object-Lock und GC wird nicht als WORM-Lösung ausgeliefert.

Zunächst werden unmittelbar lesbare S3-Speicherklassen vorgesehen. Glacier Flexible Retrieval/Deep Archive und entsprechende Archivklassen anderer Anbieter benötigen einen eigenen Wiederbereitstellungsablauf mit bekannten Wartezeiten und Kosten; aktives Repository oder Index werden nicht unbemerkt dorthin verschoben. [AWS-Archivrestore](https://docs.aws.amazon.com/AmazonS3/latest/userguide/restoring-objects.html).

Angezeigt werden gespeicherte Bytes, zusätzliche Objektversionen, API-Anfragen, Upload/Download, Prüfverkehr und Restorekosten nach hinterlegtem Anbietermodell. Langzeitarchive berücksichtigen Mindestabrechnungsdauer und den zusätzlichen Platz durch Schutzfristen oder neue Archivgenerationen. Es gibt keine erfundene feste Cloudkostenpauschale.

PBS-S3-Datastores benötigen einen persistenten lokalen Cache; laut Dokumentation sind 64–128 GiB empfohlen. Der Cache ist kein Ersatz für ein zweites Datastoreziel. Neuaufbau nach Verlust des Caches/Backuphosts sowie korrekte Zuordnung zum S3-Datastore gehören zum Rettungstest. [PBS-S3](https://pbs.proxmox.com/docs/storage.html#datastores-with-s3-backend).

## 9. Benchmark und Leistungsziele

Laufwerks- und Poolmessungen erfassen sequenziellen Durchsatz, Latenz, Plattenbereiche und Lastzustand. Belegte Geräte werden nicht destruktiv vermessen. Benchmarks liefern nachvollziehbare Planungshinweise; sie lösen keine automatischen Reshapes aus.

Zielnetzwerke: 2,5 und 10 Gbit/s. Referenzfall: acht 4-TB-HDDs, zwei Ausfälle toleriert, mindestens 250 MB/s dauerhafter großer sequenzieller Backuptransfer bei geeigneter Quelle und intaktem Pool als Entwicklungsziel. Keine allgemeine Hardwaregarantie. Tests übersteigen den RAM-Cache; zusätzlich werden hoher Füllstand, Verschlüsselung, Snapshots und Wiederaufbau vermessen.

### 9.1 Netzwerk, LACP und Ausfallsicherheit

Einzelanschlüsse mit 2,5 oder 10 Gbit/s bleiben der einfache Standard. Optional unterstützt die Appliance Linux-Bonding mit LACP (802.3ad) oder Active-Backup; die Verwaltung erfolgt über NetworkManager. VLANs ermöglichen getrennte Verwaltungs-, Backup- und Replikationsnetze. MTU 1500 ist der vorgeschlagene Standard, größere MTUs werden nur nach geprüftem durchgehendem Pfad angeboten. [RHEL-Netzwerkverwaltung](https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/configuring_and_managing_networking/configuring-network-bonding_configuring-and-managing-networking).

LACP braucht eine passende Switch-Portgruppe und gleich schnelle Vollduplex-Links. Ein TCP-Fluss bleibt auf einen Mitgliedsport begrenzt; mehrere unabhängige Flüsse können sich verteilen, ohne garantierte Gleichverteilung. HTTP/2-Streams in derselben TCP-Verbindung sind keine zusätzlichen Flüsse. Beispielsweise sind 2 × 2,5 Gbit/s bis zu 5 Gbit/s aggregierte Bruttokapazität, aber keine 5-Gbit/s-Zusage für einen einzelnen Backupstream. [Linux-Bonding](https://docs.kernel.org/networking/bonding.html).

Der Switch bestimmt die Verteilung eingehender Backups; der Bond-Hash der Appliance betrifft deren Ausgangsverkehr. Vorschlag: `layer2+3` als konservativer Ausgangsstandard, `layer3+4` nach Prüfung von Switch und Fragmentierung optional. Unterschiedliche Ports können damit unabhängige Verbindungen zum selben Gegenüber verteilen. Mehrere Switches benötigen eine gemeinsame LACP-Gegenstelle, etwa Stack/MLAG. Active-Backup braucht keine LACP-Gruppe und dient dem Failover. [Linux-Bonding](https://docs.kernel.org/networking/bonding.html).

Die Oberfläche zeigt Mitgliedsports, ausgehandelte Rate, aktiven Aggregator, Linkausfälle und Durchsatz je Port. Parallelität wird an tatsächlich unabhängigen Backendverbindungen geprüft. Ein LACP-Bond erzeugt weder zusätzliche Quellleistung noch zusätzliche RAID-Leistung.

Netzänderungen werden mit Vorschau, zeitlich begrenztem Test und automatischem Rückfall ohne Bestätigung über den neuen Verwaltungspfad angewendet. Lokaler Konsolenzugang bleibt als Rettungsweg dokumentiert. Änderungen an Bond, VLAN, Route oder MTU werden nicht unbemerkt während laufender Sicherungen ausgeführt. Switchänderungen bleiben ein eigener, angeleiteter Schritt.

### 9.2 Messgrößen statt einer einzigen Geschwindigkeitszahl

Pro Auftrag werden Zeit für Scan/Sicherungspunkt, Nutzdatenlesen, Übertragung, Abschluss und Wiederanlauf sowie folgende Größen erfasst:

- Logischer Umfang des Wiederherstellungspunkts, tatsächlich gelesene Quellbytes und durch Änderungserkennung übersprungene Bereiche.
- Vor Reduktion neu zu verarbeitende Nutzdaten, davon wiederverwendete Inhalte und verbleibende Nutzdaten vor/nach Kompression, soweit das Backend diese Werte liefert.
- Netzwerkbytes, zusätzlich belegte Repositorybytes, Metadaten und Belegung durch Snapshots; diese Werte dürfen nicht gleichgesetzt werden.
- Dateien/s und Metadatenlatenz bei kleinen Dateien; MB/s bei großen Daten; CPU/RAM, I/O-Wartezeit, Warteschlangen und erkennbare Engpässe auf beiden Seiten.
- Vollrestore- und Einzeldateirestorezeit einschließlich Zusammenführen, Entschlüsselung und Dekompression.

Quell-Lesedurchsatz, tatsächlicher Netzwerkdurchsatz und logischer Sicherungsdurchsatz erhalten getrennte Beschriftungen. Ein Job mit 1 TB logischem Umfang und wenigen geänderten GB darf keinen 1-TB-Netztransfer suggerieren. Deduplizierungs- und Kompressionsquoten nennen Bezugsmenge und Zeitraum; fehlende Messwerte werden als unbekannt angezeigt. Physische Einsparung wird nicht aus logischem Umfang oder bereits vorhandenen Hardlinks hochgerechnet.

### 9.3 Reproduzierbare Prüfmatrix

Vorgeschlagene Mindestfälle: mindestens eine Million Dateien von 4–64 KiB, große Dateien/Images ab 100 GiB sowie gemischte Bestände. Getrennte Datensätze enthalten gut komprimierbare, bereits komprimierte und weitgehend eindeutige Inhalte. Identische Wiederholungen und gezielte Änderungen, etwa 1 % des Bestands sowie Einfügungen in große Dateien, prüfen unterschiedliche Reduktionswirkungen.

Je Backend: Erstbackup, unverändertes Inkrement, verändertes Inkrement, Verifikation, Retention/GC, Vollrestore und stichprobenartiger Einzeldateirestore. Verglichen werden Backendstandard, angebotene Profile und abschaltbare Optimierungen bei identischer Schutzwirkung. Mindestens drei Läufe, Cachezustand, Hard-/Softwareversionen, CPU/RAM, Poolfüllstand und Datenmix dokumentieren; Datensätze für Speicherdurchsatztests sind größer als der verfügbare Cache.

Netzwerktests trennen Übertragungsgrenze und dauerhafte Backupleistung: 2,5-/10-Gbit-Einzelport sowie verfügbare 2-Port-LACP-Konfigurationen mit einem und mehreren unabhängigen Flüssen in beiden Richtungen. Linkausfall und Wiederkehr werden unter Last getestet. 2,5 Gbit/s entsprechen brutto 312,5 MB/s, 10 Gbit/s 1.250 MB/s; Protokolle und übrige Engpässe reduzieren die nutzbare Rate. Das 250-MB/s-Poolziel belegt keine 10-Gbit-Sättigung.

Vor Stufe 2 werden anhand dieser Messungen numerische Budgets für Client-CPU, RAM, Parallelität, Dateien/s und Restorezeiten festgelegt. Bis dahin gelten sie ausdrücklich als offen. Kompression muss bei geeignetem Datenmix Netzwerk-/Speicherbytes senken, Deduplizierung bei Wiederholungen zusätzliche Speicherung und – bei Quellabgleich – Übertragung. Beides muss per Restore auf identische Inhalte geprüft werden. Eine gemessene Regression erhält einen dokumentierten Grund beziehungsweise ein anderes Standardprofil.

## 10. Oberfläche und Wiederherstellung

Gemeinsame Navigation: Übersicht, Quellen/Hosts, Backupaufträge, Wiederherstellung, Speicher, Aufbewahrung, Prüfungen und System.

Für alle Bereiche gelten dieselben Komponenten und Gestaltungsregeln: Typografie, Farben, Abstände, Symbole, Tabellen, Filter, Formulare und Dialoge. Begriffe, Einheiten, Datums-/Zeitdarstellung und Statusbezeichnungen werden zentral festgelegt. Fortschritt, Fehler, Bestätigungen, Abbruch und Wiederaufnahme folgen derselben Bedienlogik; Backendfehler werden verständlich erklärt und behalten technische Details für die Diagnose.

Anmeldung und Sitzung gelten für die gesamte Anwendung. Die gemeinsame Rollenprüfung wird serverseitig durchgesetzt; ein ausgeblendeter Menüpunkt allein ist keine Berechtigungsgrenze. Backendzugänge werden intern verwaltet und erfordern bei normalen Verwaltungsabläufen keine zusätzliche Anmeldung. Lade-, Leer-, Fehler- und Verbindungsabbruchzustände sowie Tastaturbedienung werden bereichsübergreifend gleich behandelt.

Aufträge zeigen Optimierungsprofil, wirksame Backendfähigkeiten, Deduplizierungsbereich, Kompressionsort und gemessene Einsparungen. Netzwerkverwaltung unter System zeigt Einzelports, Bond/VLAN-Konfiguration, LACP-Voraussetzungen und Verbindungsdiagnose. Einstellungen ohne messbaren oder unterstützten Effekt werden nicht als wirksam dargestellt.

Docker und VMs erhalten eigene Objektauswahl und Restoreabläufe. Angezeigt werden Konsistenzniveau, verfügbare Wiederherstellungszeiten, geschützte/exkludierte Daten, Fähigkeitsgrenzen und letzter erfolgreicher Restoretest. Nicht verfügbare Funktionen erscheinen mit Ursache; keine simulierten Erfolgsmeldungen.

Restoreziele: ursprüngliches Objekt, neues Objekt oder isoliertes Testziel, soweit der Adapter dies unterstützt. Überschreiben ist eine explizite Aktion. Fortschritt und Fehler bleiben nach Neuladen der Oberfläche erhalten.

## 11. Umsetzung in überprüfbaren Stufen

### Stufe 1: Machbarkeit und sichere Modelle

Noch keine Eingriffe in echte Datenplatten. Speicherplaner und Retentionmodell anhand gemischter Größen, Geräteausfällen und Backupabhängigkeiten prüfen. In isolierten Testumgebungen Reshape mit Unterbrechung, Thin-Snapshots, Verschlüsselung und Wiederherstellung nachweisen.

Parallel im selben technischen Vorprojekt den PBS-Betriebsweg unter Rocky bewerten. Kandidaten: isolierte Debian-Service-VM auf dem Backuphost oder eine von uns gepflegte Rocky-Portierung. Eine Service-VM wäre eine interne Komponente, keine Benutzer-VM. Keine Variante gilt vor dem Test als freigegeben; eine endgültige Auswahl mit Wartungsaufwand wird vor Stufe 2 vorgelegt. Unraid-Checkpoint-Unterstützung und Datenbank-Inkrementalverfahren gehören ebenfalls zu diesen Nachweisen.

Vorschlag zur Reihenfolge: zuerst die Debian-Service-VM untersuchen; eine Rocky-Portierung ist nur bei belegtem Vorteil und tragbarem Pflegeaufwand Kandidat. Der Nachweis umfasst Datenpfad, Flush-/Discard-Verhalten, konsistente Sicherung der Dienstkonfiguration und Rettung nach VM-/Hostverlust. Keine ungetestete Freigabe eines Hostverzeichnisses als PBS-Datastore; die konkrete Datastore-Anbindung und ihre GC-/Dateisystemsemantik sind ein Freigabepunkt.

In dieser Stufe außerdem die Matrix aus Abschnitt 6.2 und die Messungen aus Abschnitt 9 prüfen: Deduplizierung vor/nach Transfer, Kompressionsort, kleine Dateien, große Images, schwache Clients, Ressourcenlimits und LACP/Active-Backup unter Last. Vor Stufe 2 liegen Backendversionen, Datenpfade, gemessene Grenzen und ein begründeter Standard je Sicherungstyp vor. Nicht erfüllte Muss-Anforderungen sperren den betroffenen Adapter; sie werden nicht durch unbewiesene Eigenentwicklungen ersetzt.

Vor Stufe 2 außerdem den UI-Unterbau anhand von Abschnitt 2.2 auswählen: Cockpit-Erweiterung oder vollständiger Ersatz durch die eigene gemeinsame Oberfläche. Der Nachweis umfasst einen zusammenhängenden Ablauf aus Hostregistrierung, Backup, Restore und System-/Netzwerkverwaltung mit gemeinsamer Sitzung und Rollenprüfung. Wiederverwendung von Cockpit ist nur dann eine geeignete Lösung, wenn dabei Gestaltung, Bedienlogik und Schutzregeln konsistent bleiben. Beim vollständigen Ersatz werden Funktionsabdeckung und Betrieb ohne Cockpit-Pakete und -Webdienst nachgewiesen.

Die Dateibackupengine wird nach Abschnitt 6.6 ausgewählt. Der Vergleich umfasst Verlust des Primärsystems, eigenständigen USB-/S3-Restore, unterschiedliche Quell-/Zielaufbewahrung, unterbrochene Kopien, fehlende Mounts und Zielwartung. Löschschutz erhält einen separaten Freigabestatus je Engine/Anbieter; Kopierfähigkeit allein ist kein Bestehen dieses Tests.

### Stufe 2: Erste durchgängige Sicherung

Rocky-Testinstallation, Verwaltungsdienst, Registrierung eines Host-Agenten, Anbindung der ausgewählten Dateibackupengine und eine tatsächlich getestete Proxmox- oder Unraid-Integration. Auftrag, Inkrement, Aufbewahrung und Restore funktionieren gemeinsam. Eine eigenständig restaurierbare Zweitkopie auf USB oder S3 gehört zu diesem ersten Ablauf. Erst danach weitere Adapter verbreitern.

Zur durchgängigen Sicherung gehören wirksames Optimierungsprofil, nachvollziehbare Messwerte, begrenzter Ressourcenverbrauch und Wiederherstellung nach unterbrochener Übertragung. Für diese Stufe wird die zuerst nachgewiesene Hypervisorintegration ausgewählt; der Umfang der ersten nutzbaren Version wird nicht stillschweigend auf sämtliche Adapter erweitert.

### Stufe 3: Plattform- und Betriebsumfang

Beide Hypervisorplattformen, Docker und die drei Datenbanken einschließlich Einrichtungsanleitungen und Wiederherstellungstests vervollständigen. Benutzerrechte, Benachrichtigungen und Wiederherstellungspaket ergänzen. Schreibende Speicheraktionen erst nach bestandenen Stufe-1-Prüfungen freigeben.

Bonding-/VLAN-Verwaltung mit Rückfallmechanismus, USB-Rotation und S3-Archive mit unabhängiger Aufbewahrung sowie Backendwartung einschließlich GC vervollständigen. Jede zusätzliche Quell-/Backend-/Archivkombination erhält dieselben Reduktions-, Konsistenz- und Restoreprüfungen. Physische Windows-Komplettimages bleiben eine spätere optionale Erweiterung.

### Stufe 4: Appliance-Auslieferung

USB-/SSD-Bootimage, Update- und Migrationsstrategie, Wiederanlauf- und Ausfalltests, Installations- und Rettungsdokumentation. Keine Produktivreife allein aufgrund einer funktionierenden Weboberfläche.

## 12. Abnahme

- Speicherplanung hält den Zwei-Platten-Schutz in allen freigegebenen Gruppen ein.
- Abbruch und Neustart verursachen keine unkontrollierten doppelten Jobs oder verlorenen Wiederanlaufzustände.
- Inkrementelle Jobs messen Quell-I/O, Transfer und Speicherung getrennt.
- Restoretests für Dateien, Proxmox, Unraid-VMs, Docker und jede unterstützte Datenbank; physische PC-Images erst bei Freigabe der späteren optionalen Erweiterung.
- Retention entfernt keine benötigten Abhängigkeiten und verletzt keine aktive Schutzfrist.
- USB-Ersatz und Verlust des internen Dienstebereichs haben getestete Wiederherstellungswege.
- Dokumentierte Leistungswerte entstehen mit Verschlüsselung und repräsentativer Snapshot-/Aufbewahrungslast.
- Deduplizierung und Kompression sind je Backend nachgewiesen; Ersparnis bei Quell-I/O, Netzwerk und Speicherung wird getrennt ausgewiesen.
- Kleine-Dateien- und große-Image-Tests umfassen unveränderte sowie geänderte Inkremente und inhaltlich geprüfte Restores.
- Nicht komprimierbare Daten und CPU-schwache Clients halten die freigegebenen Ressourcenbudgets ein; fehlende Fähigkeiten bleiben sichtbar.
- Stromausfall nach bestätigtem Abschluss hinterlässt einen nutzbaren Sicherungspunkt; vorherige Teilübertragungen erscheinen nicht als erfolgreich.
- GC, Retention, laufende Uploads und Restores verlieren keine referenzierten Daten. Thin-Snapshots und verzögerte Platzfreigabe werden korrekt berücksichtigt.
- LACP wird mit mehreren unabhängigen Flüssen geprüft; Einzelstreamgrenze, Portverteilung und Linkfailover werden dokumentiert. Fehlerhafte Netzänderungen fallen automatisch zurück.
- Neuinstallation mit erhaltenem Repository und Wiederherstellung aus unabhängiger Zweitkopie funktionieren einschließlich Indizes, Logketten und extern gesicherter Schlüssel.
- Alle freigegebenen Standardabläufe für Backup, Restore, Speicher, Netzwerk und Systemverwaltung sind innerhalb derselben Oberfläche mit gemeinsamer Anmeldung und konsistenter Gestaltung/Bedienlogik durchführbar. Einbettungen oder Links zu Backendoberflächen ersetzen diesen Nachweis nicht.
- Rollen und Aktionssperren werden über sämtliche integrierten Verwaltungsfunktionen serverseitig eingehalten; wiederverwendete Systemmodule eröffnen keinen widersprüchlichen Schreibpfad.
- Jedes USB-Rotationsmedium und jedes S3-Archiv restauriert zugewiesene Sicherungspunkte ohne Primärrepository und ursprüngliche Verwaltungsdatenbank; notwendige Schlüssel und Werkzeuge sind separat verfügbar.
- Quellbereinigung zerstört keine noch benötigte Archivquelle; eigene Zielaufbewahrung überlebt Löschungen am Primärsystem. Fehlende Ziele und Kopierverzug werden sichtbar.
- Fehlender USB-Mount, falsches Medium, Abziehen und abgebrochener S3-Upload führen nicht zu falschem Erfolg oder Schreiben auf das Systemlaufwerk.
- Löschschutz wird pro Engine/Anbieter mit Angriffssimulation, Schutz alter referenzierter Daten, Prune/GC und Rettung aus vorhandenen Objektversionen nachgewiesen. Nicht nachgewiesene Kombinationen werden nicht als unveränderbares Archiv angeboten.

## 13. Offene Entscheidungen und Freigabepunkte

| Entscheidung | Vorgeschlagene Richtung | Nachweis/Zeitpunkt |
| --- | --- | --- |
| Rocky-/Kernel-/Backendversionen | Gemeinsame freigegebene Versionsmatrix statt unbestimmter Plattformzusagen. | Stufe 1, vor Auswahl des produktnahen Stacks. |
| Gemeinsamer UI-Unterbau | Cockpit optional prüfen; vollständiger Ersatz bei unzureichender Integration ausdrücklich erlaubt. Die uniforme Bedienung ist verbindlich. | Stufe 1, vor Stufe 2: zusammenhängender Ablauf, gemeinsame Sitzung, Rollen und Schreibsperren; bei Ersatz vollständige Funktionsabdeckung ohne Cockpit. |
| PBS-Betriebsform und Datastore | Zuerst interne Debian-Service-VM bewerten; Speicheranbindung ausdrücklich festlegen. | Stufe 1: Leistung, GC, Stromausfall und Rettung. |
| Dateibackupengine | restic bevorzugt prüfen, Kopia vergleichen; UrBackup optional für Kompatibilität/spätere PC-Images. Keine eigene Backupengine in Version 1. | Stufe 1: unabhängige USB-/S3-Kopien, Restore, Metadaten, Wartung, Kosten und Durchsatz. |
| USB-/S3-Archiv und Löschschutz | Eigene Zielaufbewahrung und vollständige Rettung; Object Lock nur mit nachgewiesenem Lebenszyklus. | Stufe 1: Kopier-/Restorepfad; vor Löschschutzfreigabe zusätzlich Engine-/Anbietermatrix und Angriffstest. |
| Unraid- und Datenbanktransport | Vorhandene Backendclients bevorzugen; Quellinkremente und Restoreketten vollständig modellieren. | Vor Implementierung/Freigabe des jeweiligen Adapters. |
| Standardprofile und Hardwarebedarf | Native Datenreduktion, begrenzte Parallelität, keine garantierte Reduktionsquote. | Stufe 1: repräsentative Messungen einschließlich Client-/Serverbudgets. |
| Vertrauensdomänen und Schlüssel | Gemeinsame Deduplizierung nur für ausdrücklich zusammengehörige Quellen. | Vor Repositoryeinrichtung; Isolation und Schlüsselrettung prüfen. |
| Netzwerk | Einzelportstandard; optional LACP oder Active-Backup mit sicherem Rückfall. | Vor Freigabe der Netzverwaltung; reale Switch-/NIC-Matrix testen. |
| Schutz- und Restoreziele | RPO/RTO je Auftrag und unabhängige Zweitkopie. | Bei Einrichtung konkretisieren und durch Restore-/Ausfalltests prüfen. |

Diese Punkte sind bewusste technische Prüfaufträge. Ein nicht bestandener Nachweis wird mit Auswirkung auf Funktionsumfang und Alternative vorgelegt; er wird nicht als bereits gelöste Eigenschaft beworben.

## Quellen

Für die Ergänzungen wurden am 24. Oktober 2026 die oben direkt verlinkten UrBackup-, PBS-, restic-, Kopia-, AWS-S3-, Cockpit-, Zstandard- und Netzwerkdokumentationen geprüft, für UrBackup, PBS, restic, Kopia und Linux-Bonding zusätzlich über Context7. Die übrigen Quellen bleiben Referenzen des ursprünglichen Entwurfs. Dokumentierte Backendfähigkeiten sind von den oben vorgeschlagenen Ur-BackupOS-Policies zu unterscheiden. Versionsabhängige Aussagen sind vor Implementierung gegen die gewählte Version erneut zu prüfen; insbesondere ist das UrBackup-2.5-Handbuch keine vollständige aktuelle Fähigkeitsmatrix.

- https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/10/html/managing_storage_devices/managing-raid
- https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/managing_storage_devices/encrypting-block-devices-using-luks_managing-storage-devices
- https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/configuring_and_managing_logical_volumes/advanced-logical-volume-management_configuring-and-managing-logical-volumes
- https://www.urbackup.org/administration_manual.html
- https://www.urbackup.org/features.html
- https://pbs.proxmox.com/docs/installation.html
- https://pbs.proxmox.com/docs/technical-overview.html
- https://pbs.proxmox.com/docs/file-formats.html
- https://pbs.proxmox.com/docs/storage.html
- https://pbs.proxmox.com/docs/maintenance.html
- https://github.com/facebook/zstd
- https://docs.kernel.org/networking/bonding.html
- https://docs.redhat.com/en/documentation/red_hat_enterprise_linux/9/html/configuring_and_managing_networking/configuring-network-bonding_configuring-and-managing-networking
- https://www.libvirt.org/kbase/internals/incremental-backup.html
- https://docs.unraid.net/unraid-os/troubleshooting/common-issues/docker-troubleshooting/
- https://www.postgresql.org/docs/16/continuous-archiving.html
- https://mariadb.com/docs/server/server-usage/backup-and-restore/backup-and-restore-overview
- https://dev.mysql.com/doc/refman/8.4/en/point-in-time-recovery.html
- https://helpcenter.veeam.com/docs/vbr/userguide/gfs_retention_policy.html
