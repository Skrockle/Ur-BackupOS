# Updates der Appliance über zwei Systemslots (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: angenommen. Festgelegt sind Updatequelle, Signieren in der CI und der Ort des Schlüssels. Das Produktimage nimmt keine Testschlüssel an.
- Betroffen: REQ-OPS-001, REQ-OPS-002, REQ-OPS-004, REQ-SELF-001; SEC-018, SEC-019, SEC-023.
- Vorhanden: [Zustandsmaschine, GRUB-Adapter und Verdrahtung mit dem Zustand](2026-12-05-ab-update-rollback.md), TUF-Prüfung für den Entwicklungskanal (`internal/updates`), Image mit zwei Slots.
- Dazugekommen: [Updatepaket](2026-12-27-update-package.md), [Helfer, Gesundheitsprüfung und Abgleich](2026-12-27-update-helper.md), [Seite](2026-12-27-update-page.md), Freigabe-Workflow.
- Nicht Teil davon: Updates der Agenten auf den Rechnern, Updates von shim, GRUB und der EFI-Partition.

## Updatequelle und Schlüssel

### 1. Woher kommen Updates? (festgelegt)

Die Herkunft ist nicht der Schutz. Installiert wird nur, was die Signaturprüfung besteht, egal woher die Datei kommt.

| Option | Vorteil | Nachteil |
| --- | --- | --- |
| A. Datei im Web hochladen | Gerät braucht kein Internet, keine Zugangsdaten, kein Dienst nötig | Von Hand; das Gerät weiß nichts von neuen Versionen |
| B. Abruf über HTTPS von einer festen Adresse | „Neue Version vorhanden“ auf der Übersicht, ein Klick | Der Ort muss öffentlich lesbar und dauerhaft erreichbar sein |
| C. GitHub-Releases wie im Entwicklungskanal | Code vorhanden | Privates Repository verlangt ein Token auf jedem Gerät; bindet das Produkt an GitHub |

**Festgelegt: A und B.** Beide nutzen dasselbe Paket und dieselbe Prüfung. Die Adresse für B sind die Veröffentlichungen von `https://git.gozdzik.online/Justus/Ur-BackupOS`, siehe Abschnitt 5. C entfällt für die Appliance.

### 2. Wer hält den Signaturschlüssel? (festgelegt)

Justus hat am 27. Dezember 2026 entschieden: **automatisch in der CI**.

- Der Freigabeschlüssel liegt als Secret in der CI und signiert nur dort.
- Der Hauptschlüssel bleibt offline bei Justus, verschlüsselt in seinem Bitwarden. Er ersetzt den Freigabeschlüssel, wenn dieser gestohlen wurde. Der Schlüssel des Entwicklungskanals ist schon einmal verloren gegangen ([Ersatz des Trust-Roots](2026-11-15-development-tuf-root-replacement.md)); bei ausgelieferten Geräten hieße das Neuinstallation.
- Verworfen: Justus unterschreibt jede Version von Hand (sicherer, aber ein Handgriff je Version); beide Schlüssel auf dem Bauserver (ein Diebstahl wäre nicht heilbar).

Paketformat und Prüfung hängen nicht davon ab, wo unterschrieben wird.

### 3. Wo in der CI? (festgelegt)

Justus hat am 27. Dezember 2026 entschieden: **im normalen Repository** `Ur-BackupOS`. Er hat beide Schlüssel selbst erzeugt; sie liegen in seinem Bitwarden. In Gitea stehen nur der Freigabeschlüssel und dessen Passwort als Secrets `UBOS_RELEASE_KEY` und `UBOS_RELEASE_KEY_PASSWORD`. Die öffentliche Kette steht in [`roots.json`](../../deploy/updates/roots.json), die Vertrauenswurzel für das Image in [`appliance-root.json`](../../deploy/updates/appliance-root.json).

Geprüft anhand der Gitea-Dokumentation und des eigenen Servers:

- Secrets lassen sich nicht auf Tags oder Branches beschränken. Gitea ignoriert `environment` ([Vergleich mit GitHub Actions](https://docs.gitea.com/usage/actions/comparison)).
- Der Runner führt Jobs direkt auf seinem System aus, nicht in frischen Containern.

**Angenommenes Restrisiko:** Wer in diesem Repository einen Branch pushen oder auf dem Runner Code ausführen darf, kommt an den Freigabeschlüssel und kann Updates unterschreiben. Ein eigenes Repository mit eigenem Runner hätte das verhindert; Justus hat sich dagegen entschieden. Der Hauptschlüssel liegt nicht in Gitea und ersetzt einen gestohlenen Freigabeschlüssel.

Seit dem 31. Dezember 2026 unterschreibt derselbe Schlüssel auch Dev-Stände aus Branches ([Update-Kanäle](2026-12-31-update-channels.md)).

**Schlüssel gestohlen:** `urbackupos-sysrelease replace-release-key --keys … --out …` auf einem eigenen Rechner, neue Kette einchecken, neues Secret ablegen, sofort eine neue Version veröffentlichen.

### 4. Freigabe

- Start nur von Hand oder durch einen Versions-Tag, nie bei Pull Requests oder Branch-Pushes. Der Commit muss in `main` liegen.
- Drei getrennte Jobs (`.github/workflows/appliance-release.yml`): bauen, unterschreiben, veröffentlichen. Nur der zweite bekommt den Schlüssel, nur der dritte darf schreiben. Der Schlüssel liegt dort nur im Arbeitsspeicher (`scripts/image/sign-release.sh`).
- Zwei Bauteile gibt es sonst nirgends dauerhaft: das gebaute RustFS und den festgelegten Rocky-Paketsatz. Der Bau holt sie samt restic aus dem Release, das die Actions-Variable `UBOS_BUILD_INPUTS` nennt. Vor der Verwendung vergleicht er jede Datei mit Größe und SHA-256 aus dem Commit; ein verändertes Release kann den Bau also nur scheitern lassen.
- Der Imagebau braucht Root-Rechte und Loop-Geräte. Er läuft in einem privilegierten Wegwerf-Container (`scripts/image/container-build.sh`): Rocky-Image mit festem Digest, kein Netz, keine Umgebungsvariablen des Jobs. Der Runner braucht dafür nur Docker, kein `sudo`. Privilegiert heißt: Der Bau könnte den Runner verändern. Das kann dort ohnehin jeder Job, weil der Runnerbenutzer Docker steuert; es gehört zum angenommenen Restrisiko in Abschnitt 3. Der Schlüssel kommt nie in diesen Container.
- `dosfstools` und `parted` kommen aus demselben Release und werden nur mit gültiger Rocky-Signatur installiert. Sie sind Werkzeug des Baus und nicht im Image.
- `urbackupos-sysrelease verify` prüft das fertige Paket mit `appliance-root.json`, so wie ein Gerät. Erst danach entstehen Teile von höchstens 90.000.000 Byte (kleiner über die Actions-Variable `UBOS_PART_BYTES`), weil der Weg über die öffentliche Adresse größere Dateien ablehnt.
- `urbackupos-publish` legt einen Entwurf an, lädt jede Datei einzeln hoch und wieder herunter und veröffentlicht den Entwurf erst, wenn alle stimmen. Eine vorhandene Version überschreibt es nie. Nach einem Fehler bleibt der Entwurf stehen. Veröffentlichungen löscht niemand automatisch.
- Die Liste der Teile (`ur-backupos-<Version>.parts.json`) ist nicht signiert. Sie sagt nur, welcher Teil fehlt oder beschädigt ist. Ob ein Paket installiert wird, entscheidet allein die Signatur des zusammengesetzten Pakets.
- Probe am 28. Dezember 2026: 90.000.000 Byte über die öffentliche Adresse in einen Entwurf geladen (19 s) und unverändert zurückgeholt (20 s). Ohne Anmeldung war der Entwurf nicht abrufbar. Der Entwurf ist wieder gelöscht.
- Probe am 28. Dezember 2026: Bau in einem Container ohne Netz (Podman auf Rocky 10 statt Docker auf dem Runner). Dateien, Rechte und Besitzer stimmen mit einem direkt gebauten Slot überein. Das Paket daraus, mit Testschlüsseln unterschrieben, lief als Update auf einem Gerät in qemu durch bis „Update erfolgreich“. Auf dem Runner selbst ist der Workflow noch nicht gelaufen.

### 5. Suchen und Herunterladen

- Der Server sucht einmal am Tag zu einem zufälligen Zeitpunkt und auf Knopfdruck. Er lädt eine neuere Version von selbst herunter. Beides lässt sich abschalten. Eingespielt wird nie von selbst: Die Übersicht zeigt „Neue Version“, den Start bestätigt ein Administrator wie bisher.
- Der Helfer bleibt ohne Netz. Er bekommt das zusammengesetzte Paket an derselben Stelle wie eine hochgeladene Datei und prüft es genauso.
- `internal/updatesource` behandelt jede Antwort als fremd: Größen- und Zeitgrenzen, Weiterleitungen nur zum selben Host, Entwürfe, Vorabversionen und fremde Tags zählen nicht. Die Downloadadresse entsteht aus der eingestellten Quelle, nicht aus der Antwort. Die Seite zeigt nur eigene Fehlertexte.
- Die Teile werden einzeln geladen und geprüft. Ein beschädigter Teil wird bis zu dreimal neu geladen, nach einem Abbruch geht es beim nächsten fehlenden Teil weiter. Nach einem Fehler wartet der nächste Versuch 15 Minuten, dann jedes Mal doppelt so lange, höchstens einen Tag. 512 MiB bleiben immer frei.
- Die Quelle stellen Administratoren ein, die Änderung steht im Audit. `http://` geht nur mit einer privaten IP-Adresse. „Zertifikat nicht prüfen“ gilt nur für diese Quelle. Signatur, Version und Schutz vor älteren Versionen gelten immer.
- Von Hand lassen sich auch alle Teile einer Version auf einmal hochladen.
- Einstellungen und Fortschritt liegen unter `/srv/ubos/server/update-source`. In die Sicherung der Konfiguration kommen nur die Einstellungen.

**Angenommenes Restrisiko:** Wer im Heimnetz mitliest oder die Antwort verändert, kann Updates verschweigen, aber keine fremden einspielen.

Für Dev-Stände gelten eigene Regeln (häufigere Suche, auf Wunsch von selbst einspielen): [Update-Kanäle](2026-12-31-update-channels.md).

### 6. Kleine Pakete

- Jede Version gibt es vollständig. Dazu kommt ein kleines Paket für genau eine Ausgangsversion: die zuletzt veröffentlichte. Im Labor waren das 163 statt 624 MB.
- Es enthält das vollständige Manifest der neuen Version, aber nur die Inhalte, die der Ausgangsversion fehlen. Für die übrigen nennt es die Datei unter `/usr` im laufenden Slot. Inhalte unter `/etc` kommen immer mit.
- Die signierte Beschreibung nennt Version, Commit und Manifest-Prüfsumme der Ausgangsversion. Passt eine davon nicht, lehnt der Helfer ab.
- Der Helfer baut den anderen Slot vollständig neu und vergleicht wie bisher jeden Eintrag mit dem Manifest. Er vertraut den Dateien des laufenden Slots nicht: Vor dem Überschreiben liest er alle benötigten und vergleicht ihre Prüfsummen, beim Kopieren noch einmal. Weicht etwas ab, bleibt der andere Slot unberührt, und die Seite verweist auf das vollständige Paket.
- Die Suche nimmt das kleine Paket, wenn es eines für die installierte Version gibt. Lehnt der Helfer es ab, lädt sie innerhalb einer Minute das vollständige.
- Ein Gerät, das kleine Pakete noch nicht kennt, lädt und versteht nur das vollständige.
- Der Freigabe-Workflow holt die letzte Version von der Veröffentlichungsseite, prüft ihre Signatur und bildet daraus das kleine Paket. Gelingt das nicht, erscheint nur das vollständige.

**Sicherheitsprüfung:** Die Signatur deckt wie bisher das Manifest und damit jedes Byte des neuen Slots. Eine verfälschte Datei im laufenden System kann deshalb nicht in den neuen Slot gelangen. Pfade außerhalb von `/usr`, Links und unbekannte Prüfsummen lehnt der Helfer ab.

## Entwurf

### Updatepaket

- Eine Datei je Version: signierte TUF-Metadaten und das Slot-Archiv (tar, gzip) mit einem Manifest je Eintrag: Pfad, Art, Rechte, Besitzer, SELinux-Label, Capabilities, SHA-256.
- Die Metadaten nennen Version, Quellcommit, Größe und SHA-256 des Archivs, Schema der Zustandsdatenbank, die älteste Version, von der aus das Update erlaubt ist, und die enthaltenen Engines.
- Eigene Vertrauenswurzel für die Appliance, getrennt vom Entwicklungskanal. Sie liegt im Image; der geprüfte Stand liegt root-eigen unter `/srv/ubos/system/update` und überlebt den Slotwechsel.
- **Ablauf der Signatur:** Der Entwicklungskanal läuft nach 48 Stunden (`timestamp`) und 7 Tagen ab. Für eine Datei, die jemand Wochen später hochlädt, passt das nicht. Vorschlag: 180 Tage für Pakete. Ältere Versionen als die installierte lehnt der Helfer ab, auch bei gültiger Signatur. Einzige Ausnahme ist der Rückweg von einem Dev-Stand, siehe [Update-Kanäle](2026-12-31-update-channels.md).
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
| Quelle antwortet falsch, endlos oder gar nicht | Größen- und Zeitgrenzen, Prüfsumme je Teil, wachsender Abstand; entscheidend bleibt die Signatur |
| Quelle lenkt den Server auf andere Rechner im Netz | Weiterleitung nur zum selben Host, `http` nur zu privaten Adressen; Quelle ändern nur Administratoren |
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

Vorgesehen in qemu, nur mit Testschlüsseln:

- Update mit neuem Kernel und angehobenem Schema, danach Sicherung und Wiederherstellung.
- Rückfall bei: Kernel startet nicht, Server startet nicht, Migration schlägt fehl, Gerät hängt.
- Strom weg in jedem Schritt des Journals.
- Ablehnung von: falscher Signatur, älterer Version, abgelaufenem Paket, verändertem Archiv, zu großem Archiv, geänderter restic- oder RustFS-Version.
- Neue restic-Version: bestehende Laufzeit startet weiter, Anheben, Rückfall vor dem Anheben.

Suche und Download, 28. Dezember 2026 (Laborimages, nachgestellte Veröffentlichungsseite mit sieben Teilen, SELinux an):

- Ein Gerät fand die neue Version, lud sie von selbst und meldete sie auf der Übersicht. Teil 3 kam zuerst verfälscht, Teil 5 brach ab; beide wurden neu geladen.
- Nach hartem Ausschalten mitten in Teil 5 ging es von selbst bei Teil 5 weiter.
- Helfer prüfte das zusammengesetzte Paket, danach Update per Klick und erfolgreicher Start.

Kleine Pakete, 28. Dezember 2026 (Laborimages, nur Testschlüssel, SELinux an):

- Ein Gerät mit 0.9.11 fand das kleine Paket für 0.9.12, lud 163 statt 624 MB, baute den anderen Slot und startete ihn: „Update erfolgreich“, mit angehobenem Zustandsschema.
- Zuvor lehnte ein Gerät ein passendes kleines Paket ab: `ProtectKernelModules` verbarg dem Helfer die Kernelmodule des laufenden Systems. Der andere Slot blieb unberührt, das Gerät lud innerhalb einer Minute von selbst das ganze Paket, und das Update lief durch. Der Dienst verbietet das Laden von Modulen seitdem auf anderem Weg.

Was davon ausgeführt ist, steht bei den einzelnen Schritten: [Helfer](2026-12-27-update-helper.md), [Seite](2026-12-27-update-page.md), [restic-Wechsel](2026-12-27-engine-succession.md). Offen bleibt echte Hardware, besonders Watchdog und Secure Boot.
