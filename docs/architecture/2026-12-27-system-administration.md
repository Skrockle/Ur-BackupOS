# Systemverwaltung der Appliance über Weboberfläche und lokales Notfallmenü

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Unabhängige Sicherheitsabnahme bleibt Folgegate.
- Status: vorläufig entschieden. Dieses Dokument ändert keinen Code. Jede Stufe‑1‑Funktion wird einzeln gebaut, geprüft und freigegeben.
- Betroffen: REQ-UI-001, REQ-NET-001, REQ-SELF-001, REQ-OPS-002, REQ-OPS-003, REQ-MON-001, REQ-POWER-002; SEC-005, SEC-006, SEC-009, SEC-018, SEC-019, SEC-020. Komponenten: Server, Root-Helfer, Image, lokale Konsole.
- Problem: Das Image hat keine Shell-Anmeldung. Was nicht in der Weboberfläche steht, kann auf der Appliance niemand tun. **Ziel:** Der ganze Betrieb läuft über die Weboberfläche, der Notfall über ein festes Menü an der lokalen Konsole.

### Stand heute (am Quelltext geprüft)

Nachtrag: Adresswechsel beim Start und Serverzertifikat sind mit der [Server-CA](2026-12-27-server-ca.md) gelöst; die Tabelle zeigt den Stand davor.

| Thema | Stand |
| --- | --- |
| Netzwerk | NetworkManager ist im Image, eine eigene Netzkonfiguration nicht; es gilt sein DHCP-Standard. Die Ersteinrichtung verlangt genau eine private IPv4-Adresse und schreibt sie fest in `server.json` (`listen`, `web_listen`, `browser_origin`). |
| Adresswechsel | Danach kann der Server seine Adresse nicht mehr öffnen und startet nicht. Das trifft auch einen gewöhnlichen DHCP-Wechsel, nicht nur eine gewollte Änderung. |
| Serverzertifikat | Ein selbstsigniertes Zertifikat, nur für diese IP, zwei Jahre gültig, für 9300 und 9301. Agenten vertrauen genau dieser Datei (`server_ca_file`) und wählen die IP an. **Ein neues Zertifikat oder eine neue Adresse trennt heute alle Agenten.** Die Vorlage auf „Agent anbinden“ nennt außerdem die Webadresse mit Port 9301, dort gibt es die Agentenschnittstelle nicht. |
| Neustart, Ausschalten | [Umgesetzt](2026-12-27-power-helper.md): Seite „Neustart“ mit Warten auf laufende Aufträge und Root-Helfer. |
| Name, Zeitzone, Zeit | Fest `ubos-appliance`, keine Zeitzone gesetzt, chrony mit Paketvorgabe. Keine Bedienung. |
| Benutzer | Anlegen und Zurücksetzen nur per Befehl bei gestopptem Server. Im Web gibt es Liste, Rechte und Widerruf der Identitäten. |
| Firewall | Das Image hat nftables und **kein** firewalld. Der vorhandene Helfer ruft nur `firewall-cmd` auf; seine Unit bleibt aus, und die Ersteinrichtung setzt kein `firewall_spool_dir`. Die Firewallseite wirkt also nur auf dem Testsystem, nicht auf der Appliance. |
| Systemprotokoll | [Umgesetzt](2026-12-27-system-journal.md): Seite „Protokoll“ über einen eigenen Leser, dauerhaft gespeichert. |
| Zwei Slots | GRUB-Konfiguration, Zustandsmaschine und Adapter sind da. Der Aktualisierungshelfer fehlt, Slot B ist beim Bau leer. Alles unter `/etc` und `/var` gehört zu einem Slot; nur `/srv/ubos` überlebt den Wechsel. |
| Lokale Konsole | Anmeldeaufforderung ohne nutzbares Konto (root gesperrt). Das GRUB-Menü ist zwei Sekunden offen und nicht durch ein Passwort geschützt. |

### Was vergleichbare Geräte bieten (nur Funktionsumfang)

| Produkt | Für uns wichtig |
| --- | --- |
| TrueNAS | Netzänderung [auf Probe, 60 Sekunden, dann Rückfall](https://www.truenas.com/docs/scale/scaletutorials/network/interfaces/); [Menü an der Konsole](https://www.truenas.com/docs/scale/gettingstarted/configure/) für die erste Adresse |
| Proxmox Backup Server | [Netz, Zeit, Benutzer, Pakete und Systemprotokoll im Web](https://pbs.proxmox.com/docs/gui.html), [Zertifikate mit ACME](https://pbs.proxmox.com/docs/sysadmin.html), [Benachrichtigungen mit Zielen und Regeln](https://pbs.proxmox.com/docs/notifications.html) |
| OPNsense | [Konsolenmenü](https://docs.opnsense.org/manual/install.html): Adresse setzen, Passwort zurücksetzen, Neustart, Ausschalten, Konfiguration zurückspielen |
| Unraid | [Diagnosepaket](https://docs.unraid.net/unraid-os/manual/troubleshooting/), Sicherung des Startmediums, USV |
| Synology DSM | [Zeit und NTP](https://kb.synology.com/en-us/DSM/help/DSM/AdminCenter/system_time), [USV](https://kb.synology.com/en-global/DSM/help/DSM/AdminCenter/system_hardware_ups?version=7), [Taste setzt Administrator und Netz auf DHCP zurück](https://kb.synology.com/en-us/DSM/tutorial/How_to_reset_my_Synology_NAS_7), ohne Daten zu löschen |

Gemeinsam ist allen: Netz, Zeit, Benutzer, Neustart, Updates, Protokoll und Benachrichtigung im Web, dazu ein Weg zurück ohne Netz. Daraus folgt die Reihenfolge unten. Freigaben, Apps, VMs und eine Web-Shell übernehmen wir nicht.

## Optionen und Entscheidung

1. *Bleibt wie es ist:* Ein DHCP-Wechsel macht das Gerät unerreichbar. Verworfen.
2. *Fertige Verwaltung wie Cockpit oder eine Web-Shell:* zweite Anmeldung, freie Befehle mit Root-Rechten, Widerspruch zu REQ-UI-001 und SEC-006. Verworfen.
3. *Server mit Root-Rechten:* Ein Fehler im Netzdienst wäre ein Fehler mit voller Macht. Verworfen.
4. **Gewählt:** das vorhandene Muster der Firewall- und Pool-Helfer für jede schreibende Funktion.

### Gemeinsames Muster

- Der Server prüft Rolle, Sitzung und CSRF, schreibt den Auditeintrag und legt eine kleine typisierte Anfrage in ein privates Verzeichnis. Eine `.path`-Unit startet einen schmalen Root-Helfer. Der prüft alles **selbst noch einmal**, führt nur feste Programme mit festen Argumenten aus und schreibt eine Statusdatei.
- Eine Aufgabe, ein Helfer. Keine freien Befehle, Pfade, Unit-Namen oder Konfigurationstexte aus dem Web.
- Was sich selbst aussperren kann und vorher nicht prüfbar ist (Netz), gilt 120 Sekunden auf Probe und fällt ohne Bestätigung zurück. Erst die Bestätigung schreibt dauerhaft. Ein Stromausfall in der Probe führt zum alten Stand.
- Dauerhafte Systemeinstellungen liegen root-eigen unter `/srv/ubos/system/`, nicht unter `/etc`. Eine Unit setzt sie bei jedem Start um. So gelten sie nach einem Slotwechsel weiter und stehen später in der Konfigurationssicherung. Ist `/srv/ubos` nicht verfügbar, gelten DHCP und die Grundregel der Firewall.
- Nur Administratoren dürfen ändern. Prüfer dürfen den Stand lesen.

## Stufe 1: ohne diese Funktionen nicht allein bedienbar

### 1. Netzwerk

- Seite: Adresse per DHCP oder fest (Adresse, Präfix, Gateway, DNS) für **eine** Schnittstelle, nur private IPv4-Adressen. Bündelung und VLAN folgen in Stufe 3.
- Helfer `urbackupos-network`: legt über NetworkManager einen [Sicherungspunkt mit Rückfallzeit](https://networkmanager.dev/docs/api/latest/gdbus-org.freedesktop.NetworkManager.html) an. Den Rückfall macht also NetworkManager, auch wenn der Helfer stirbt. Das Profil liegt nur unter `/run/NetworkManager/system-connections`; nach der Bestätigung schreibt der Helfer `/srv/ubos/system/network.json`.
- **Adresse mitziehen:** Vor jedem Serverstart gleicht ein kleiner Schritt mit den Rechten des Serverbenutzers `listen`, `web_listen` und `browser_origin` mit der tatsächlichen Adresse ab und stellt bei Bedarf ein passendes Serverzertifikat aus. Verschwindet die Adresse im Betrieb, beendet sich der Server und startet so neu. Damit sind gewollte Änderung, Rückfall und DHCP-Wechsel derselbe Weg. Mit ACME-Namen bleibt `browser_origin` der Name.
- **Vertrauen erhalten:** Künftig stellt eine eigene Server-CA auf dem Gerät das Zertifikat aus. Agenten vertrauen der CA statt dem einzelnen Zertifikat; sie bleibt beim Adresswechsel gleich. Sie ist getrennt von der Client-CA, deren Zwischenstelle nur Clientzertifikate ausstellen darf. Agenten bekommen dazu eine Liste von Serveradressen oder einen Namen, damit eine neue Adresse nicht an jedem Gerät eingetragen werden muss.
- Ablauf: Vorschau mit neuer Adresse und Fingerabdruck der CA, Probe, an der **neuen** Adresse anmelden, bestätigen. Laufende Aufträge verhindern die Probe.

### 2. Neustart und Ausschalten

- Der Server schließt die Auftragssperre und wartet auf laufende Ausführungen. Die Seite zeigt, worauf gewartet wird, und erlaubt Abbrechen. Erst bei null laufenden Ausführungen geht die Anfrage an den Helfer `urbackupos-power`, der nur Neustart oder Ausschalten kennt.
- Die Sperre liegt nur im Speicher. So bleibt nach dem Start nichts zu öffnen, und die Sperre eines Updates (`intake.closed`) bleibt unberührt.
- Kein erzwungener Neustart im Web. Der bleibt am Gerät.

### 3. Name, Zeitzone und Zeit

- Name (ein DNS-Label), Zeitzone aus der Liste des Systems, bis zu vier Zeitserver oder die Vorgabe. chrony liest eigene Server aus einem [`sourcedir`](https://chrony-project.org/doc/4.8/chrony.conf.html).
- Die Seite zeigt Abweichung und Zustand der Zeit. Das zählt, weil Anmeldung (TOTP), Zertifikate, Zeitpläne und Schutzfristen an der Uhr hängen. Die Uhr von Hand stellen gibt es nicht. [Umgesetzt](2026-12-27-name-and-time.md).

### 4. Benutzer

- Seite: Konto anlegen (Rolle, Quellen, Ziele), Passwort und zweiten Faktor zurücksetzen, sperren. Der Server zeigt ein erzeugtes Einmalpasswort genau einmal.
- Kein Root-Helfer nötig: Der Server besitzt die Konten bereits. [Umgesetzt](2026-12-27-user-administration.md).
- Das letzte aktive Administratorkonto lässt sich nicht sperren oder herabstufen. Kritische Änderungen verlangen den zweiten Faktor erneut.

### 5. Firewall

- Auf der Appliance spricht der Helfer nftables und verwaltet nur die eigene Tabelle `ubos_filter`. Kein zusätzliches firewalld, denn zwei Verwalter desselben Regelwerks widersprechen sich.
- Erlaubte Netze je Port 9300 (Agenten) und 9301 (Web). Das neue Regelwerk wird als Ganzes geprüft und in einem Schritt geladen. Der eigene Zugang muss enthalten sein, deshalb entfällt die Probe. [Umgesetzt](2026-12-27-firewall-nftables.md).

### 6. Notfallmenü an der lokalen Konsole

- Ersetzt die nutzlose Anmeldeaufforderung auf Bildschirm und serieller Konsole. Fester Go-Dienst, keine Shell, keine freie Eingabe außer Auswahl und Schlüssel.
- Zeigt Adresse, Fingerabdruck und Zustand. Ohne Schlüssel: Netz auf DHCP, geordneter Neustart, Ausschalten.
- Nur mit dem Papierschlüssel: Administrator zurücksetzen (Einmalpasswort, neuer zweiter Faktor), Firewall-Grundregel, vorherige Version starten. Das Menü leitet aus dem Schlüssel den öffentlichen Teil ab und vergleicht ihn mit der root-eigenen Kopie unter `/srv/ubos/rescue`. Der Schlüssel wird nicht gespeichert. [Umgesetzt](2026-12-27-emergency-console.md).
- „Vorherige Version“ erscheint erst, wenn der andere Slot eine bestätigte Version enthält (Stufe 2).

### 7. Systemprotokoll

- Nur lesen, gefiltert nach Dienst (feste Liste), Schwere und Zeitraum, begrenzte Seitengröße. Der Helfer liefert den Ausschnitt; der Server bekommt keinen Zugriff auf das ganze Journal.
- Das Journal muss dafür Neustarts überleben und eine feste Obergrenze haben. [Umgesetzt](2026-12-27-system-journal.md).

## Stufe 2: für die v1-Freigabe

| Funktion | Vorhanden | Fehlt |
| --- | --- | --- |
| Updates mit zwei Slots | Zustandsmaschine, GRUB, Prüfung signierter Quellen für Entwicklungsstände | Helfer, der Slot B schreibt; Seite; Nachweis in qemu ([Entwurf](2026-12-27-system-updates.md)) |
| Konfiguration sichern und zurückspielen | geprüfte Zustandssicherung im Code | [Herunterladen](2026-12-27-config-backup.md) und [Zurückspielen auf Ersatzgerät](2026-12-27-config-restore.md) umgesetzt, dazu automatische Kopien auf dem Gerät und im Pool |
| [Benachrichtigungen](2026-12-27-notifications.md) per Mail und Webhook | nichts | Ziele, Regeln, Testnachricht, Zugangsdaten im Tresor |
| Dienste | feste Units | [Zustand anzeigen, Neustart aus fester Liste](2026-12-27-services-page.md) |
| Messwerte, Temperatur, SMART | Seite, [Werte direkt aus dem Kernel](2026-12-27-local-measurements.md) | [Temperatur und SMART der Platten](2026-12-27-disk-health.md) umgesetzt; offen: Prozessor, Mainboard und Lüfter |
| Zertifikate | ACME per DNS-01, nur über Konfigurationsdatei | [Ablauf und Erneuern](2026-12-27-certificates-page.md); offen: eigenes Zertifikat |
| Rettungsbündel herunterladen | verschlüsselt, root-eigen unter `/srv/ubos/rescue` | Kopie über Helfer, Herunterladen mit erneutem zweiten Faktor |
| Diagnosepaket | `support-summary` als Befehl auf einer Kopie des Zustands | [Paket mit bereinigtem Protokollauszug, Vorschau, kein Versand](2026-12-27-diagnostics-package.md) |

## Stufe 3: nach v1, auf echter Hardware

Bündelung und VLAN (REQ-NET-001 bleibt bis dahin nur für den Einzelport erfüllt), USV, Schlafen und Aufwecken nach dem [Energievertrag](2026-10-28-energy-policy.md).

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Erreichbarkeit und Uhr des Geräts, Konten, Serverschlüssel, Papierschlüssel, Steuerzustand. Gesicherte Daten liest oder ändert keiner der neuen Helfer.
2. **Vertrauensgrenzen:** Browser → Server (Sitzung, CSRF, Rolle), Server → Helfer (Anfrage gilt als feindlich), Mensch am Gerät → Notfallmenü.
3. **Angreifer und Fehler je Funktion:**

| Funktion | Gefahr | Schutz |
| --- | --- | --- |
| Netzwerk | Aussperren; übernommener Server lenkt das Gerät in ein fremdes Netz; falsches Gerät nach Adresswechsel | Probe mit Rückfall durch NetworkManager, nur private Adressen, CA-Fingerabdruck vorab, Zurücksetzen am Gerät |
| Neustart, Ausschalten | Abbruch laufender Sicherungen; Dauerneustart als Ausfall | Warten auf null laufende Ausführungen, Anfrage gilt nur für den laufenden Systemstart, Audit |
| Name und Zeit | Falsche Uhr macht TOTP und Zertifikate ungültig oder verkürzt Schutzfristen | Uhr nicht von Hand stellbar, Abweichung sichtbar, große Sprünge nur beim Start |
| Benutzer | Rechteausweitung, Verlust des letzten Administrators, Einmalpasswort im Protokoll | frische Rollenprüfung im selben Schreibvorgang, Sperre für das letzte Konto, Anzeige nur einmal |
| Firewall | Aussperren, versehentliches Öffnen | feste Ports, Regelwerk als Ganzes, eigener Zugang muss enthalten sein |
| Notfallmenü | Fremder am Gerät übernimmt die Verwaltung | Papierschlüssel für alles, was Zugang verschafft; Wartezeit nach Fehlversuchen; Audit |
| Protokoll | Geheimnisse oder Steuerzeichen in Meldungen | feste Dienstliste, Längen- und Mengengrenze, Ausgabe nur als Text |

4. **Rechte und Secrets:** Jeder Helfer läuft mit den kleinsten nötigen Rechten und nur mit seinem Verzeichnis. Keine Anfrage und keine Statusdatei enthält Passwörter. Der Schlüssel der Server-CA liegt wie der heutige Serverschlüssel privat beim Server: Wer den Server übernimmt, kann sich gegenüber Agenten als Server ausgeben, wie heute auch.
5. **Datenerhalt:** Keine Funktion löscht Sicherungen, Schlüssel oder Aufträge. Neustart und Netzwechsel warten auf laufende Ausführungen; nach dem Start gilt der vorhandene Abgleich.
6. **Wiederherstellung:** Restore ohne Appliance ist nicht betroffen. Eine kaputte Einstellungsdatei führt zu DHCP und Grundregel, nicht zum Startabbruch.
7. **Verworfene Alternativen:** siehe oben; dazu Mitgliedschaft des Servers in der Journalgruppe (zu weiter Lesezugriff) und Zurücksetzen des Administrators ohne Schlüssel (Zugang genügt dann zur Übernahme).
8. **Restrisiken:**
   - Die Startzeile im GRUB-Menü ist seit dem [Notfallmenü](2026-12-27-emergency-console.md) gesperrt. Gegen den Ausbau der Platte hilft erst der verschlüsselte Dienstebereich (SEC-009, noch offen).
   - Ein übernommener Server kann erlaubte Anfragen stellen, zum Beispiel neu starten oder ein anderes privates Netz erproben und bestätigen. Er bekommt dadurch keine Root-Rechte.
   - Die Ersteinrichtung scheitert weiter bei mehreren privaten Adressen. Das Notfallmenü muss dann die Auswahl anbieten.

## Nachweis und Freigabe

- Der heutige Stand ist am Quelltext geprüft, Commit `7ec06f8`. Ausgeführt wurde dafür nichts.
- Netzänderungen nur in qemu oder einem Netzwerk-Namensraum, nie am Netz eines Entwicklungsrechners.
- Vor Freigabe je Funktion: ungültige und fremde Anfragen, Tod des Helfers, Stromausfall in der Probe, Ablauf der 120 Sekunden, Bestätigung an der neuen Adresse, SELinux ohne Ablehnungen. Für das Netz zusätzlich: DHCP-Wechsel im Betrieb und ein Agent, der danach ohne Eingriff wieder verbunden ist.
- Offen und in qemu zu klären: ob der Sicherungspunkt von NetworkManager auch ein Profil unter `/run` sauber zurücknimmt und ob das minimale Image NetworkManager und chrony wie angenommen startet.
- Migration: Testgeräte mit altem selbstsigniertem Zertifikat brauchen einmalig die neue CA-Datei an jedem Agenten. Backupformate bleiben unberührt.
- Reihenfolge: Netzwerk, Neustart, Benutzer, Firewall, Name und Zeit, Notfallmenü mit GRUB-Passwort, Protokoll. Danach Stufe 2.
