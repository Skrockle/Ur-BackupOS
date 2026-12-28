# Updates der Appliance über zwei Systemslots (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: **vorgeschlagen**. Festgelegt sind die Updatequelle (zuerst Hochladen) und das Signieren in der CI. Noch zu bestätigen ist der Ort des Schlüssels. Bis dahin entsteht kein echter Schlüssel, und das Produktimage nimmt keine Testschlüssel an.
- Betroffen: REQ-OPS-001, REQ-OPS-002, REQ-OPS-004, REQ-SELF-001; SEC-018, SEC-019, SEC-023.
- Vorhanden: [Zustandsmaschine, GRUB-Adapter und Verdrahtung mit dem Zustand](2026-12-05-ab-update-rollback.md), TUF-Prüfung für den Entwicklungskanal (`internal/updates`), Image mit zwei Slots.
- Es fehlen: Updatepaket, Helfer, der den anderen Slot schreibt, Gesundheitsprüfung, Abgleich, Seite und der Nachweis in qemu.
- Nicht Teil davon: Updates der Agenten auf den Rechnern, Updates von shim, GRUB und der EFI-Partition.

## Updatequelle und Schlüssel

### 1. Woher kommen Updates? (festgelegt)

Die Herkunft ist nicht der Schutz. Installiert wird nur, was die Signaturprüfung besteht, egal woher die Datei kommt.

| Option | Vorteil | Nachteil |
| --- | --- | --- |
| A. Datei im Web hochladen | Gerät braucht kein Internet, keine Zugangsdaten, kein Dienst nötig | Von Hand; das Gerät weiß nichts von neuen Versionen |
| B. Abruf über HTTPS von einer festen Adresse | „Neue Version vorhanden“ auf der Übersicht, ein Klick | Der Ort muss öffentlich lesbar und dauerhaft erreichbar sein |
| C. GitHub-Releases wie im Entwicklungskanal | Code vorhanden | Privates Repository verlangt ein Token auf jedem Gerät; bindet das Produkt an GitHub |

**Festgelegt: A zuerst, B später.** Beide nutzen dasselbe Paket und dieselbe Prüfung. B kommt hinzu, wenn die Adresse feststeht. C entfällt für die Appliance.

### 2. Wer hält den Signaturschlüssel? (festgelegt)

Justus hat am 27. Dezember 2026 entschieden: **automatisch in der CI**.

- Der Freigabeschlüssel liegt als Secret in der CI und signiert nur dort.
- Der Hauptschlüssel bleibt offline bei Justus, verschlüsselt auf zwei Datenträgern an zwei Orten. Er ersetzt den Freigabeschlüssel, wenn dieser gestohlen wurde. Der Schlüssel des Entwicklungskanals ist schon einmal verloren gegangen ([Ersatz des Trust-Roots](2026-11-15-development-tuf-root-replacement.md)); bei ausgelieferten Geräten hieße das Neuinstallation.
- Verworfen: Justus unterschreibt jede Version von Hand (sicherer, aber ein Handgriff je Version); beide Schlüssel auf dem Bauserver (ein Diebstahl wäre nicht heilbar).

Paketformat und Prüfung hängen nicht davon ab, wo unterschrieben wird.

### 3. Wo in der CI? (von Justus noch zu bestätigen und einzurichten)

Geprüft am 27. Dezember 2026 anhand der Gitea-Dokumentation und des eigenen Servers:

- Geschützte Tags gibt es: Eine Liste legt fest, wer passende Tags anlegen, ändern oder löschen darf ([Protected tags](https://docs.gitea.com/usage/access-control/protected-tags/)). Der Schutz gilt dem Tag, nicht den Dateien einer Veröffentlichung.
- Secrets lassen sich nicht auf Tags oder Branches beschränken. Die Doku nennt keine solche Einstellung, und Gitea ignoriert `environment` ([Vergleich mit GitHub Actions](https://docs.gitea.com/usage/actions/comparison)).
- Folge: Als Secret in `Ur-BackupOS` wäre der Schlüssel für jeden erreichbar, der dort einen Branch pushen darf. Ein geänderter Workflow im eigenen Branch genügt. Ein eigener Workflow nur für Freigaben verhindert das nicht.

**Vorschlag:** ein eigenes privates Repository, zum Beispiel `Ur-BackupOS-Release`.

- Nur Justus darf dort schreiben. Es enthält nur den Freigabe-Workflow und die öffentliche Schlüsselkette.
- Der Workflow wird dort von Hand mit einem Versions-Tag gestartet. Er holt genau diesen geschützten Tag aus `Ur-BackupOS`, baut Image und Slot-Archiv, unterschreibt und legt das Paket ab. Er läuft nie bei Pull Requests.
- Bauen und Unterschreiben sind getrennte Jobs. Nur der zweite bekommt den Schlüssel; er führt keinen Code aus dem gebauten Stand aus, sondern eine festgelegte, vorher geprüfte Version von `urbackupos-sysrelease`.
- Ein Runner nur für dieses Repository, jeder Lauf in einer frischen Umgebung ([Registrierung](https://docs.gitea.com/runner/registration/)). Der Imagebau braucht root und Loop-Geräte; deshalb eine eigene VM statt eines privilegierten Containers neben anderen Jobs.
- Der Schlüssel steht nie in Log, Artefakt oder Befehlszeile. Der Workflow lehnt eine Versionsnummer ab, die nicht höher ist als die letzte.

Restrisiko: Wer den Gitea-Server oder diese VM übernimmt, kann Updates unterschreiben, bis der Freigabeschlüssel ersetzt ist. Geräte erfahren vom Ersatz erst mit dem nächsten Paket, das sie prüfen.

#### Anleitung zum Einrichten (für Justus, erst nach Bestätigung)

1. Auf einem eigenen Rechner ohne CI: `urbackupos-sysrelease init --out schluessel`. Für beide Schlüssel ein eigenes, langes Passwort wählen.
2. `root-key.age` auf zwei Datenträger kopieren, an zwei Orten aufbewahren und vom Rechner löschen. Das Passwort getrennt davon notieren.
3. `appliance-root.json` als `deploy/updates/appliance-root.json` in `Ur-BackupOS` einchecken lassen. Erst Images ab diesem Stand nehmen Updates an.
4. In Gitea das private Repository anlegen, ohne weitere Mitarbeiter und ohne Zugriff für vorhandene Tokens. `roots.json` dort einchecken.
5. Unter „Einstellungen → Actions → Secrets“ den Inhalt von `release-key.age` und das Passwort als zwei Secrets ablegen.
6. Unter „Einstellungen → Actions → Runner“ einen Registrierungstoken nur für dieses Repository erzeugen und damit die eigene VM anmelden.
7. In `Ur-BackupOS` unter „Einstellungen → Tags“ das Muster für Versionen schützen und nur Justus erlauben.

**Schlüssel gestohlen:** Datenträger anschließen, `urbackupos-sysrelease replace-release-key --keys … --out …`, neue Kette und neues Secret ablegen, sofort eine neue Version veröffentlichen.

## Entwurf

### Updatepaket

- Eine Datei je Version: signierte TUF-Metadaten und das Slot-Archiv (tar, gzip) mit einem Manifest je Eintrag: Pfad, Art, Rechte, Besitzer, SELinux-Label, Capabilities, SHA-256.
- Die Metadaten nennen Version, Quellcommit, Größe und SHA-256 des Archivs, Schema der Zustandsdatenbank, die älteste Version, von der aus das Update erlaubt ist, und die enthaltenen Engines.
- Eigene Vertrauenswurzel für die Appliance, getrennt vom Entwicklungskanal. Sie liegt im Image; der geprüfte Stand liegt root-eigen unter `/srv/ubos/system/update` und überlebt den Slotwechsel.
- **Ablauf der Signatur:** Der Entwicklungskanal läuft nach 48 Stunden (`timestamp`) und 7 Tagen ab. Für eine Datei, die jemand Wochen später hochlädt, passt das nicht. Vorschlag: 180 Tage für Pakete. Ältere Versionen als die installierte lehnt der Helfer immer ab, auch bei gültiger Signatur.
- Größe: Das Archiv entpackt nur in den Slot (4 GiB). Vor dem Schreiben prüft der Helfer Paketgröße, entpackte Größe und freien Platz im Dienstebereich.

### Slot schreiben

- Der Helfer legt das Dateisystem im inaktiven Slot neu an, mit **derselben UUID** (`mkfs.xfs -m uuid=`), weil grub.cfg daran hängt. Danach entpackt er, setzt Rechte und Labels und schreibt `fstab` für diesen Slot. `machine-id` übernimmt er aus dem laufenden, denn es bleibt dasselbe Gerät.
- Prüfung: Slot nur lesend einhängen und jeden Eintrag gegen das Manifest lesen. Zusätzliche Dateien sind ein Fehler, außer `fstab` und `machine-id`.
- Das Gerät wird über Partitionsname, UUID und Slotnummer bestimmt. Es darf nicht eingehängt und nicht der laufende Slot sein; `slotswitch` prüft zusätzlich, dass der laufende Slot der bestätigte ist.
- **Kernel je Slot:** grub.cfg nennt heute eine feste Kernelversion für beide Slots. Ein Update mit neuem Kernel würde nicht starten. Künftig heißen die Dateien in jedem Slot fest `/boot/vmlinuz` und `/boot/initramfs.img`; die Version steht nicht mehr in grub.cfg. Das Image muss dafür vor der ersten Auslieferung geändert werden. Geräte mit älterem Image werden neu installiert.
- Paketaufnahme, Prüfung und Schreiben laufen, während Sicherungen weiterlaufen. Erst danach beginnt der Wechsel und sperrt neue Aufträge. `SyncInactive` bestätigt dann nur den vorbereiteten Slot, `Verify` liest ihn erneut.

### Wechsel, Prüfung, Rückfall

1. Neue Aufträge gesperrt, laufende abgewartet, Server gestoppt, Zustand gesichert und geprüft, Einmalstart gesetzt, Neustart.
2. Im neuen Slot läuft der Helfer vor dem Server: Zustand mit `state-migrate` anheben, dann Server starten. Aufträge bleiben gesperrt.
3. Gesund heißt: Server läuft stabil, Zustandsdatenbank hat das erwartete Schema, Webadresse antwortet mit der neuen Version, jede vorher startfähige Laufzeit startet, und der Pool ist offen, wenn er es vorher war. Ein schon vorher fehlender Datenträger löst keinen Rückfall aus.
4. Gesund: neuer Slot wird Standard, Abgleich, Aufträge frei. Sonst: alter Slot wird Standard, Neustart, gesicherten Zustand zurückspielen, Abgleich, Aufträge frei.
5. Startet der neue Slot gar nicht, bootet GRUB nach dem Neustart von selbst den alten. Hängt der Kernel ohne Absturz, greift das nur mit einem Hardware-Watchdog; ohne ihn muss jemand das Gerät aus- und einschalten.

Während der Probe gilt:

- Die neue Version ändert unter `/srv/ubos` nichts außer der Zustandsdatenbank so, dass die alte es nicht mehr lesen kann. Formatwechsel sind erst nach der Bestätigung erlaubt.
- Die Verwaltung ist nur lesbar. Sonst gingen Änderungen beim Rückfall unbemerkt verloren.
- Der Server meldet keinen Auditstand an einen Zeugen. Nach dem Zurückspielen läge der eigene Stand sonst hinter dem gemeldeten.

### Neue restic-Version oder neuer Launcher

Jede Laufzeit speichert beim Anlegen, womit sie arbeitet. `openRuntime` in `internal/restic/config.go` vergleicht das bei jedem Start; bei Abweichung startet sie nicht („native runtime binding changed“). Diese Prüfung bleibt.

- **Launcher:** Für Sicherungspläne schon gelöst. Der Plan nennt die Prüfsumme seines Launchers, und die passende Kopie liegt unter `tools/` im Dienstebereich. Ein neues Image ändert daran nichts.
- **restic:** Hier fehlt der Übergang. Die erlaubte Prüfsumme ist eine einzige Konstante im Programm. Nach einem Wechsel verweigert die neue Version alle bestehenden Laufzeiten.

| Option | Bewertung |
| --- | --- |
| A. Liste geprüfter Engines im Programm; jede Laufzeit behält ihre eigene, bis sie angehoben wird | **Empfohlen.** Update und Enginewechsel sind getrennt, der Rückfall bleibt einfach |
| B. Beim Update alle Laufzeiten umschreiben | Verworfen: Der alte Slot könnte sie nach einem Rückfall nicht mehr öffnen |
| C. Prüfung lockern | Verworfen |

Für A gilt:

1. Das Programm kennt neben der aktuellen Engine die der unmittelbar vorherigen Version, jeweils mit Version und Prüfsumme. Jede andere wird weiter abgelehnt.
2. `openRuntime` liest Engineversion und Prüfsumme aus dem gespeicherten Beleg, verlangt einen Eintrag dieser Liste und vergleicht alles übrige wie bisher. Ausgeführt wird genau die Kopie mit dieser Prüfsumme.
3. Das Anheben ist ein eigener Schritt nach der Bestätigung: keine laufende Ausführung, vollständige Inventur, neuer Beleg neben dem alten, Lesetest des Repositorys mit der neuen Engine, dann atomarer Wechsel mit Audit.
4. Ein Update, dessen Engineliste die Engine einer vorhandenen Laufzeit nicht enthält, wird **vor** dem Schreiben abgelehnt.

5. „Punkt lesbar“ ist eine eigene Liste, getrennt von „Programm ausführbar“. `parseSnapshots` in `internal/restic/protocol.go` verlangt heute je Sicherungspunkt genau die aktuelle Version. Alte Punkte müssen nach dem Anheben lesbar bleiben, auch aus weiter zurückliegenden Versionen.
6. Jeder Rechner bringt sein eigenes restic mit. Appliance und Agent müssen eine Zeit lang mit verschiedenen Versionen am selben Repository arbeiten können.

Stand und Nachweise: [Übergang auf eine neue restic-Version](2026-12-27-engine-succession.md). Bis der ganze Umbau steht, kennt das Programm nur eine Engine; ein Paket mit einer anderen wird **vor** dem Schreiben abgelehnt.

Der Restempfänger (`internal/restreceiver`) hat dieselbe feste Bindung und braucht dieselbe Behandlung.

### Neue RustFS-Version

Ändert eine neue RustFS-Version das Format auf den Datenträgern, kann der alte Slot den Pool nach einem Rückfall vielleicht nicht mehr lesen. Der Pool liegt außerhalb des gesicherten Zustands und lässt sich nicht zurücksetzen. Bis Lesbarkeit in beide Richtungen nachgewiesen ist, lehnt der Helfer auch Pakete mit anderer RustFS-Version vor dem Schreiben ab.

### Helfer und Seite

- `urbackupos-sysupdate` läuft als root und bekommt Aufträge nur über seinen Spool: `prüfen`, `vorbereiten`, `starten`, `zurück`. Er nimmt keine Pfade, Geräte oder Adressen an. Er prüft die Signatur selbst; das Ergebnis des Servers zählt nicht.
- Der Server nimmt die Datei an, nur für Administratoren und mit erneutem zweiten Faktor beim Start. Jede Aktion steht im Audit.
- Seite „Updates“: installierte Version, andere Version im zweiten Slot, Datei wählen, Prüfergebnis, Fortschritt, „Jetzt starten“ und letztes Ergebnis. „Vorherige Version“ erscheint nur, wenn sie zum aktuellen Schema passt; sonst ginge der Zustand seit dem Update verloren.
- Das [Notfallmenü](2026-12-27-emergency-console.md) bekommt denselben Weg, mit Papierschlüssel.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Integrität des ganzen Systems, Zustandsdatenbank, Schlüssel im Dienstebereich, Signaturschlüssel. Gesicherte Daten fasst der Helfer nicht an.
2. **Vertrauensgrenzen:** Quelle und Browser → Server → Helfer. Das Paket gilt bis zur Signaturprüfung im Helfer als feindlich, auch wenn der Server es liefert.
3. **Angreifer und Fehler:**

| Gefahr | Schutz |
| --- | --- |
| Fremdes oder verändertes Paket | Signatur, Größe und SHA-256 vor dem Entpacken; Manifest nach dem Schreiben |
| Altes Paket mit bekannter Lücke | Ältere Versionen werden abgelehnt; Stand liegt root-eigen im Dienstebereich |
| Übernommener Server startet Updates | Er kann nur echte, neuere Pakete installieren, also höchstens die Verfügbarkeit stören |
| Archiv mit `..`, Links nach außen, Gerätedateien | Entpacken innerhalb des gehaltenen Slotverzeichnisses, nur Dateien, Verzeichnisse und Links aus dem Manifest |
| Stromausfall | Journal je Schritt; der bestätigte Slot wird nie beschrieben |
| Zu wenig Platz | Prüfung vor dem Schreiben |
| Falsche Uhr | Geht sie nach, wird ein abgelaufenes Paket angenommen, aber nie eine ältere Version |

4. **Rechte und Secrets:** Der Helfer braucht root für Einhängen, `mkfs` und GRUB. Er hat kein Netz. Auf dem Gerät liegen nur öffentliche Schlüssel.
5. **Datenerhalt:** Zustand wird vor dem Wechsel gesichert und geprüft. Repositorys und Belege bleiben unverändert; ein Enginewechsel ist ein eigener Schritt.
6. **Wiederherstellung:** Rettungsbündel und Restore hängen nicht am Slot. Sind beide Slots defekt, hilft eine Neuinstallation der Slots bei erhaltenem Dienstebereich; dieser Weg ist noch zu bauen.
7. **Verworfen:** `dnf` im laufenden System (kein sauberer Rückfall), blockweises Kopieren des Images (gleiche UUID in beiden Slots, GRUB findet den falschen), Prüfung nur im Server.
8. **Restrisiken:** Fehler in shim oder GRUB lassen sich so nicht beheben. Bei unlesbarer `grubenv` startet immer Slot A, auch wenn B bestätigt ist: Der Helfer erkennt das am Start und hält Aufträge gesperrt. Wer den Freigabeschlüssel hat, kontrolliert alle Geräte.

## Umsetzung in kleinen Schritten

1. Image: feste Kernelnamen je Slot; Bauschritt für Slot-Archiv und Manifest.
2. Paketformat und Prüfung (reines Go, Testschlüssel).
3. Helfer: Slot schreiben und prüfen, in qemu.
4. Wechsel, Gesundheit, Rückfall, Abgleich, in qemu.
5. Seite und Notfallmenü.
6. Übergang für eine neue restic-Version.

Schritt 6 beginnt erst, wenn die laufenden Arbeiten an Poolplänen und Wiederherstellung abgeschlossen sind. Er ändert:

- `internal/nativeexec/pins.go`: Liste statt einer Konstante.
- `internal/restic/config.go`, `engine.go`, `protocol.go`: Engine aus dem Beleg statt aus der Konstante; eigene Liste lesbarer Punktversionen.
- `internal/restoreview`, `internal/sourceexec`: Der Launcher prüft die Engine selbst. Alte Launcher kennen nur ihre alte Engine; Launcher und Engine werden deshalb gemeinsam angehoben.
- `internal/server/agent_plans.go`: `engine()` je Plan; heute steht nur die Prüfsumme des Launchers im Plan.

Für die Schritte 1 bis 5 reicht ein lesender Zugang: Welche Engines benutzen die vorhandenen Laufzeiten, und welche davon starten?

## Nachweis und Freigabe

In qemu, nur mit Testschlüsseln:

- Update mit neuem Kernel und angehobenem Schema, danach Sicherung und Wiederherstellung.
- Rückfall bei: Kernel startet nicht, Server startet nicht, Migration schlägt fehl, Gerät hängt.
- Strom weg in jedem Schritt des Journals.
- Ablehnung von: falscher Signatur, älterer Version, abgelaufenem Paket, verändertem Archiv, zu großem Archiv, geänderter restic- oder RustFS-Version.
- Neue restic-Version: bestehende Laufzeit startet weiter, Anheben, Rückfall vor dem Anheben.

Noch nichts davon ist ausgeführt. Offen bleibt echte Hardware, besonders Watchdog und Secure Boot.
