# Konfiguration sichern und zurückspielen (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Schritt 1 (Herunterladen) und Schritt 2 ([Zurückspielen](2026-12-27-config-restore.md)) und Schritt 3 (automatische Kopien) sind gebaut. Teil von Stufe 2 der [Systemverwaltung](2026-12-27-system-administration.md).
- REQ-SELF-001, REQ-SELF-002, REQ-CLIENT-001; SEC-003, SEC-008, SEC-010, SEC-016, SEC-019.
- Problem: Geht die Systemplatte kaputt, sind die acht Datenplatten noch da, aber niemand kann sie öffnen. Schlüssel der Platten, Repository-Passwörter, Konten und Pläne liegen nur auf der Systemplatte. Das Rettungsbündel liegt ebenfalls dort und lässt sich nicht herunterladen.
- `vault-export` und `vault-restore` sichern nur Zustand und Tresorschlüssel. Ein damit hergestellter Zustand bleibt gesperrt, bis ein Auditzeuge den Widerrufsstand bestätigt. Die Appliance hat keinen Zeugen und käme aus dieser Sperre nicht heraus.

## Optionen

1. `vault-export` ins Web heben: Plattenschlüssel, RustFS-Zugänge, Zertifizierungsstellen und Pläne fehlen. Reicht nicht.
2. Ganze Partition `/srv/ubos` kopieren: groß, laufende SQLite-Datei, enthält auch Systemprotokoll und Updatepakete. Verworfen.
3. **Gewählt:** eine kleine verschlüsselte Datei mit fester Liste, erstellt von einem Root-Helfer.

## Vorschlag

### Datei

`ur-backupos-konfiguration-<Name>-<Zeit>.age`: ein tar, mit age an den Papierschlüssel verschlüsselt. Ohne Papierschlüssel ist sie wertlos, auch für das Gerät selbst.

| Inhalt | Quelle |
| --- | --- |
| Zustand | native SQLite-Sicherung bei laufendem Server, geprüft |
| Servereinstellungen, Zertifizierungsstellen, Tresorschlüssel | `/srv/ubos/server` |
| Je Plan nur `plan` und `registry` | `/srv/ubos/server/plans` |
| Der im Plan festgelegte Launcher | `/srv/ubos/server/plan-runtime/tools` |
| Name, Zeit, Firewall, Netzwerk | `/srv/ubos/system`, ohne den Updateteil |
| Zugänge des Speicherdienstes | `/srv/ubos/rustfs`, `rustfs-ca.pem` |
| Poolbeschreibung und Plattenschlüssel | `/srv/ubos/pool`, `/srv/ubos/keys` |
| Manifest mit Version, Schema, Zeit, Größen und Prüfsummen | neu |
| Rettungsbündel des Pools (LUKS-Header und Schlüssel) | neuestes aus `/srv/ubos/rescue`, unverändert |

Damit gibt es nur eine Datei und einen Weg. Das Rettungsbündel ist schon an denselben Papierschlüssel verschlüsselt und wiegt bei acht Platten etwa 128 MiB; einen eigenen Knopf bekommt es nicht. Ohne Rettungsbündel, Plattenschlüssel oder Zugänge des Speicherdienstes entsteht bei vorhandenem Pool keine Datei. In das Bündel hineinsehen kann der Helfer nicht. Automatische Kopien lassen es weg, weil es sich nur mit dem Pool ändert.

Nicht enthalten: Sicherungen, Systemprotokoll, Updatepakete und der Updatestand unter `/srv/ubos/system/update`.

### Seite „Konfiguration“

- **Herunterladen** erstellt eine neue Datei. Verlangt einen neuen Code aus der App.
- **Zuletzt heruntergeladen** mit Zeitpunkt. Die Übersicht zeigt einen offenen Punkt mit Link, wenn es noch keine gibt oder sich Schlüssel, Rechner, Ziele, Konten oder der Pool seitdem geändert haben.
- **Papierschlüssel prüfen** vergleicht den eingegebenen Schlüssel mit dem hinterlegten öffentlichen Teil. Er wird nicht gespeichert.
- **Zurückspielen**: Datei hochladen, Papierschlüssel eingeben, Inhalt ansehen (Gerät, Zeitpunkt, Anzahl Rechner), mit Code bestätigen.

### Zurückspielen

1. Der Helfer entschlüsselt in ein neues Verzeichnis und prüft alles, bevor er etwas anfasst: Manifest, Prüfsummen, feste Dateiliste, Schema nicht neuer als das Programm, Tresorschlüssel öffnet jede Version.
2. Laufende Aufträge abwarten, Server und Speicherdienst anhalten.
3. Der bisherige Stand wird nach `/srv/ubos/replaced/<Zeit>` verschoben, nicht gelöscht. Scheitert ein Schritt oder startet der Server nicht, kehrt er zurück.
4. Die Netzwerkeinstellung des neuen Geräts bleibt, sonst wäre es womöglich nicht erreichbar. Die alte steht auf der Seite „Netzwerk“ als Vorschlag. Der Server stellt sich für die aktuelle Adresse selbst ein Zertifikat aus; Agenten vertrauen weiter derselben CA.
5. Neustart. Mit den Schlüsseln öffnet sich der vorhandene Pool. Formatiert wird nie etwas.
6. Offene Ausführungen aus dem alten Stand werden abgeglichen wie nach einem Stromausfall. Alte Leases gelten nicht.

### Rechner nach dem Zurückspielen

Ein alter Stand kennt Sperren nicht, die danach kamen. Deshalb nimmt der Server nach dem Zurückspielen von keinem Rechner etwas an, bis ein Administrator die Liste einmal freigibt (festgelegt am 27. Dezember 2026). Die Übersicht zeigt das als offenen Punkt mit Link. Die Liste nennt je Rechner Name, letztes Backup und Stand der Sicherung; einzelne Rechner bleiben auf Wunsch gesperrt. Zurückspielen und Freigabe stehen im Nachweis für Systemänderungen.

Alle Löschläufe bleiben angehalten, bis neuere Sicherungen im Pool mit dem alten Stand abgeglichen sind.

### Alter Stand, Audit und Rückrollschutz

- **Zeuge:** Bisher gibt nur ein externer Zeuge einen zurückgespielten Zustand frei. Für Geräte mit Zeugen bleibt es dabei; die Seite lehnt das Zurückspielen dort ab. Die Appliance hat keinen Zeugen. Dort ersetzt die Freigabe durch den Administrator diese Prüfung nicht gleichwertig, sondern macht den Verlust sichtbar.
- **Lücke im Audit:** Ereignisse nach dem gesicherten Stand fehlen im zurückgespielten Audit. Der erste neue Eintrag nennt deshalb Zeitpunkt und Digest des Standes. Liegt auf dem Gerät noch ein bisheriger Zustand, bleibt er mit seinem Audit unter `/srv/ubos/replaced` erhalten.
- **Updates:** Vertrauensanker und höchste angenommene Version bleiben vom laufenden Gerät. Ein alter Stand erlaubt kein älteres Paket.
- **Schema:** Ein älteres Schema wird über die geprüfte Umstellung gehoben, ein neueres abgelehnt.
- **Konten:** Passwörter und Konten gelten wie im alten Stand, auch später gelöschte. Die Seite zeigt nach dem Zurückspielen die Konten zur Prüfung. Sitzungen enden immer.

### Pläne und offene Aufträge

Das Wiederherstellungsziel jedes Plans ist an Gerätenummer und Inode seines Ordners gebunden (`privatefs.DirectoryIdentity`). Kopiert auf eine neue Systemplatte wäre der Plan gesperrt.

1. Tresor und Tresorschlüssel zurückspielen. Der Server steht.
2. Launcher gegen die Prüfsumme im Plan prüfen. Stimmt sie nicht, wird die Datei abgelehnt.
3. Je Plan `plan` und `registry` gegen den Zustand prüfen, dann die vier Restore-Ordner neu anlegen. Ist einer schon da, verweigert die Funktion. Sie entsteht getrennt in `internal/server/agent_plans.go`.
4. Server und Pool starten. Wiederherstellungen, die beim Sichern offen waren, enden über `server.AbandonRestore`. Das greift nur bei `running` und `reconciling` mit abgelaufener Lease und verweigert bei bekanntem Commit oder vermerkter Ablehnung; diese Fälle deckt die Funktion aus Punkt 3 mit ab. Bisher nur aus dem Code gelesen, in qemu zu erproben.

Offene Sicherungsaufträge deckt das nicht ab. Das hängt am Umbau für [unterbrochene Sicherungen](2026-12-27-agent-interrupted-backup.md).

Fertige Wiederherstellungen im Verlauf verweisen danach auf Dateien, die es auf dem neuen Gerät nicht gibt. Die Auftragsseite sagt das.

### Automatische Kopien

Höchstens alle 15 Minuten nach einer Änderung oder einem fertigen Auftrag, sonst täglich:

- **auf dem Gerät**, die letzten zehn: hilft gegen eine falsche Änderung, nicht gegen eine kaputte Systemplatte;
- **im Pool**, eigener Bucket `ubos-config`: die letzten zehn und je Tag die letzte, 30 Tage lang. Eine einmal heruntergeladene Datei öffnet den Pool, und dort liegt der neueste Stand. Nach dem Zurückspielen nennt die Seite eine neuere Kopie.

Regeln:

- Kopien sind immer an den Papierschlüssel verschlüsselt. Zum Zurückspielen wird er wieder verlangt; danach gilt derselbe Weg wie für eine hochgeladene Datei.
- Alle Kopien belegen auf dem Gerät höchstens 1 GiB, im Pool höchstens 4 GiB. Das reicht für die volle Zahl: Eine Kopie braucht rund ein Drittel der Zustandsdatei und 6 MiB je verschiedenem Launcher. Bei acht Rechnern sind das etwa 27 MiB nach fünf und 45 MiB nach zehn Jahren (angenommen 62 und 124 MB Zustandsdatei), bei der geplanten Obergrenze von 240 MiB etwa 80 MiB. Gemessen an einer künstlichen Zustandsdatei mit 3000 Aufträgen (1,9 MB, verpackt 0,58 MB). Launcher bleiben in jeder Kopie: Sie getrennt abzulegen spart nach zehn Jahren rund ein Siebtel, macht aber jede Kopie von einer zweiten Datei abhängig. Sind weniger als 5 % des Pools frei, kommt keine neue hinein; der Platz gehört den Backups. Gelöscht werden nur Kopien mit dem eigenen Namensmuster in diesem Bucket, nie Backups.
- Solange Rechner nach einem Zurückspielen auf die Freigabe warten, wird nur gelistet. Sonst könnten neue Kopien die des verlorenen Geräts verdrängen.
- Der Bucket entsteht nur mit allen Platten. Vorher bleibt die Kopie auf dem Gerät und wird nachgereicht.
- Liegt die letzte Kopie mehr als 48 Stunden zurück, zeigt die Übersicht einen offenen Punkt.
- Den Zugang zum Speicherdienst liest nur der Root-Helfer `urbackupos-config copy`. Er erreicht nur Loopback, der Server bekommt den Zugang nicht.
- Restrisiko: Der Bucket hat keine Löschsperre. Wer root auf dem Gerät ist, kann Kopien löschen. Die heruntergeladene Datei bleibt davon unberührt.

Ohne heruntergeladene Datei hilft die Kopie im Pool nicht, denn ohne Plattenschlüssel bleibt er zu. Deshalb die Warnung auf der Übersicht.

## Schritte

1. Format, Root-Helfer, Herunterladen, Papierschlüssel prüfen, offener Punkt auf der Übersicht.
2. Zurückspielen mit Rückweg und Freigabe der Rechner. Nachweis in qemu: Gerät mit acht Datenplatten und einem Backup, neue Systemplatte, nur Datei und Papierschlüssel, dieselben acht Platten öffnen, das Backup wiederherstellen. Vorher und nachher gleiche LUKS-Kennungen und Dateisystem-IDs belegen, dass nichts formatiert wurde.
3. Automatische Kopien auf dem Gerät und im Pool.

„Auf Werkszustand setzen“ aus dem Entwurf ist nicht enthalten. Kopie an einen zweiten Standort folgt mit dieser Funktion.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Die Datei enthält alle Schlüssel des Geräts. Wer sie und den Papierschlüssel hat, liest alle Sicherungen, sobald er die Platten oder einen Zugang dazu hat.
2. **Vertrauensgrenzen:** Browser → Server → Root-Helfer. Die hochgeladene Datei gilt als feindlich, bis sie entschlüsselt und geprüft ist. Der Papierschlüssel kommt beim Zurückspielen über den Server zum Helfer, nur über tmpfs, und wird nach dem Lesen gelöscht.
3. **Angreifer und Fehler:** age belegt nicht, wer die Datei erstellt hat; den öffentlichen Teil des Papierschlüssels kennt auch der Server. Eine untergeschobene Datei könnte fremde Konten einspielen. Dagegen: Administrator, neuer Code, Papierschlüssel und Anzeige von Gerät und Zeitpunkt vor dem Bestätigen. Fremde, abgeschnittene, veränderte, zu große und neuere Dateien werden abgelehnt; Pfade aus dem tar werden nie übernommen. Voller Speicher und Abbruch lassen den bisherigen Stand unverändert.
4. **Rechte und Secrets:** Der Server darf Plattenschlüssel und RustFS-Hauptzugang weiterhin nicht lesen; er sieht nur die verschlüsselte Datei. Kein Schlüssel in Argumenten, Protokoll oder Audit.
5. **Datenerhalt:** Datenplatten werden weder formatiert noch beschrieben, außer durch den normalen Start des Speicherdienstes. Kein Löschlauf vor dem Abgleich.
6. **Wiederherstellung:** geht ohne altes Gerät mit Datei, Papierschlüssel und Datenplatten.
7. **Verworfen:** Passwort statt Papierschlüssel (schwächer, noch etwas zum Aufbewahren); automatische Freigabe der Rechner (nähme Sperren zurück).
8. **Restrisiken:** Papierschlüssel verloren heißt Datei wertlos; darum die Prüfung auf der Seite. Der Papierschlüssel läuft beim Zurückspielen einmal durch den Browser. Zwei Geräte mit demselben Stand dürfen nicht gleichzeitig laufen; das kann das neue Gerät nicht erkennen und sagt es vor dem Bestätigen.

## Umsetzung von Schritt 1

- `internal/configbackup`: Format, feste Liste erlaubter Pfade für Schreiben und Lesen, Manifest mit Prüfsummen am Ende.
- `urbackupos-config`: Root-Helfer ohne Netz, darf nur `/srv/ubos/config` beschreiben. Anfragen liegen unter `/var/lib/urbackupos-config`, weil systemd Dateien unter `/srv/ubos` nach der SELinux-Regel nicht lesen darf. Der Server legt dort eine geprüfte Kopie der Datenbank ab, der Helfer löscht sie danach. Verschlüsselt wird an die root-eigene Kopie des Papierschlüssels unter `/srv/ubos/rescue`.
- Seite „Konfiguration“ und offener Punkt auf der Übersicht. Ob sich etwas geändert hat, zeigt ein Digest über Rechner, Ziele, Pläne, Identitäten, Konten und Schlüsselversionen (`Store.ConfigurationMark`) sowie der letzte Abschluss des Poolhelfers.

## Nachweis und Freigabe

- Tests: vollständiger Hin- und Rückweg, fremder Schlüssel, abgeschnittene und veränderte Datei, untergeschobene Pfade und Rechte, fehlende Bestandteile, Links; Helfer mit fehlender, fremder und alter Anfrage; Seite mit Formularschutz, Rollen, Platzmangel, stummem Helfer und abgelaufener Datei.
- Browserprobe 360 bis 1440 px, vier Farben, hell und dunkel, WCAG A/AA ohne Befund.
- qemu mit dem Appliance-Image, SELinux ohne Meldungen: über die Seite erstellt (unter einer Sekunde, 19 KB ohne Pool), heruntergeladen und mit dem Papierschlüssel vom ersten Start geöffnet. Falscher App-Code und falscher Papierschlüssel werden abgelehnt.
- Noch nicht geprüft: Datei eines Geräts mit echtem Pool.

Geklärt mit Schritt 2: Die Freigabe der Rechner braucht keine Schemaänderung. Neuere Sicherungen, die der alte Stand nicht kennt, sind nicht auswählbar. Eine neuere Kopie aus dem Pool listet alles bis zu ihrem Zeitpunkt; was danach entstand, bleibt im Pool, fehlt aber in der Liste. Die Seite sagt das vor und nach dem Zurückspielen.

Nachweis zu Schritt 3 am 27. Dezember 2026:

- Tests: Anzahl und Größe je Ort, zurückgestellte Uhr, fehlende Platte, nicht erreichbarer und fast voller Pool, Link statt Ordner, Kopie ohne ihren Pool, Pausen des Servers, Rechte und Formularschutz der Seite.
- Browserprobe: 560 Ansichten ohne Befund, dazu Auswahl und Prüfung einer Kopie.
- qemu, neue Systemplatte, acht alte Datenplatten: alte Datei zurückgespielt, freigegeben, neues Backup; die nächste Kopie lag 15 Minuten nach der ersten im Pool. Danach wieder eine neue Systemplatte mit derselben alten Datei: Die Seite nannte die neuere Kopie, sie ließ sich mit dem Papierschlüssel zurückspielen. Das Backup, das die Datei nicht kannte, stand wieder in der Liste und ließ sich wiederherstellen. LUKS-Kennungen aller Platten unverändert.
- qemu, Pool aus acht neuen Platten zu 640 MB: Start ohne Platte 3 vor der ersten Kopie. Die Seite nannte die fehlende Platte, die Kopie blieb auf dem Gerät. Mit allen Platten lag sie beim nächsten Versuch im Pool. Danach füllte ein Backup den Pool auf 96 %. Die nächste Kopie blieb auf dem Gerät, die beiden im Pool blieben liegen, und die Seite nannte den Grund.
- qemu, neue Systemplatte mit dem endgültigen Stand: Nach dem Zurückspielen der alten Datei war die neuere Kopie aus dem Pool vorausgewählt, nicht die jüngere Kopie des leeren Geräts. Sie ließ sich zurückspielen.
- Nicht in qemu geprüft: Bereinigung nach 30 Tagen.
