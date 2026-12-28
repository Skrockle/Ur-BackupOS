# Übergang auf eine neue restic-Version

## Kontext und Status

- 27. Dezember 2026, Claude im Auftrag von Justus. Status: vorläufig entschieden, umgesetzt.
- Schritt 6 der [Systemupdates](2026-12-27-system-updates.md); dort stehen Optionen und Wahl (Option A). REQ-OPS-002, REQ-SELF-001; SEC-018, SEC-019, SEC-023; #33.
- Problem: Das Programm kannte genau eine restic-Version. Nach einem Update mit einer anderen wären alle Pläne gesperrt und alle vorhandenen Sicherungen unlesbar gewesen.

## Entscheidung

1. **Umgesetzt: alte Pläne laufen weiter.**
   - `nativeexec.Restics` nennt die aktuelle Engine und die der Version davor, je mit Version und Prüfsumme. Eine Laufzeit startet mit der Engine, die in ihrem Beleg steht. Steht sie nicht in der Liste, bleibt der Plan gesperrt. Alles übrige im Beleg wird unverändert verglichen, geschrieben wird nichts.
   - Engine und Launcher gehören zusammen, denn ein Launcher startet nur die Engine, mit der er gebaut wurde. Beide liegen seit der Einrichtung als private Kopie unter ihrer Prüfsumme im Dienstebereich und bleiben dort.
   - `nativeexec.ReadableRestics` nennt getrennt davon, wessen Sicherungen lesbar sind. Aus dieser Liste wird nie etwas gestrichen.
   - Einrichtung neuer Rechner und Prüfung fertiger Sicherungen verwenden immer die aktuelle Engine.
   - Die Version nennt signiert, welche älteren Engines sie weiterführt (`restic_from`). Der Update-Helfer lehnt sie vor dem Schreiben ab, wenn die installierte Engine oder die eines vorhandenen Plans fehlt.
2. **Umgesetzt: Pläne ziehen nach.**
   - Erst nach bestätigtem Update, und nur wenn kein Auftrag offen ist. Während der Probezeit ändert sich nichts.
   - Der laufende Server liest vorher jede Sicherungsliste mit alter und neuer Engine. Beide Ausgaben müssen Byte für Byte gleich sein, denn Belege früherer Wiederherstellungen sind an sie gebunden. Sonst bleibt der Plan bei seiner Version und der Server versucht es nach zehn Minuten wieder.
   - Danach stehen ein Eintrag im Protokoll und ein neuer Beleg `config.next` neben dem alten. Nur Engine und Launcher dürfen sich unterscheiden.
   - Der Server startet neu, wie nach einem neuen Plan. Vor dem Öffnen legt er den alten Beleg als `config-replaced-…` beiseite und setzt den neuen ein. Ein Abbruch dazwischen wird beim nächsten Start zu Ende geführt. Wird der neue Beleg abgelehnt, bleibt der alte gültig, und es folgt kein weiterer Neustart.
   - Die Plandatei bleibt unverändert. Ihr Launcher gilt nur noch, solange keine Laufzeit besteht.
   - Neu angelegte Wiederherstellungsverzeichnisse auf neuer Systemplatte bekommen Engine und Launcher der laufenden Version. Der Launcher aus der Konfigurationsdatei könnte die neue Engine nicht starten.
   - Pläne aus der Zeit vor #161 behalten ihre Regel für fremde Eigentümer. Auch sie steht in den Belegen früherer Wiederherstellungen; wer die neue Regel will, richtet den Rechner neu ein.
3. **Umgesetzt: restic 0.20.0** ist die aktuelle Version, 0.19.1 die davor ([Profil](../../deploy/backends/README.md)). Das Programm ist 73 MB groß; die Grenze für mitgelieferte Programme steigt deshalb von 64 auf 128 MiB.
4. **Umgesetzt: Rechner.**
   - Ein aktualisierter Agent startet restic und Launcher, mit denen der Rechner eingerichtet wurde, weiter. Vorher hätte er jede Sicherung verweigert.
   - Die Einrichtungsdatei nennt jetzt den Launcher der laufenden Serverversion statt den aus dem Plan. Sind auf dem Rechner die passenden Programme installiert, wechselt er beim erneuten Einspielen auf beide. Sind sie es nicht, behält er seine bisherigen und übernimmt nur Adressen und Zertifikat.
   - Kein Wechsel ohne neue Einrichtungsdatei: Ein Rechner mit neuerem restic als der Server würde Sicherungen schreiben, die der Server nicht bestätigt.

Ein Gerät ohne Teil 1 lehnt ein Update mit restic 0.20.0 ab. Es braucht zuerst eine Version mit Teil 1 und 2 und restic 0.19.1.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Sicherungen, Wiederherstellbarkeit nach einem Update, Integrität der ausgeführten Programme.
2. **Vertrauensgrenzen:** Die Listen stehen im signierten Programm. Beleg und Plan liegen beim Server; der Update-Helfer liest daraus nur Prüfsummen und folgt keinem Link nach außen.
3. **Angreifer und Fehler:** Ein geänderter Beleg kann nur zwischen geprüften Engines wählen; die übrigen Bindungen müssen trotzdem stimmen. Version und Prüfsumme müssen zusammenpassen. Eine fehlende private Kopie sperrt den Plan, es gibt keinen Ersatz durch eine andere Engine.
4. **Rechte und Secrets:** keine neuen.
5. **Datenerhalt:** Kein Beleg wird umgeschrieben oder gelöscht. Bis zur Bestätigung öffnet der alte Slot nach einem Rückfall dieselben Laufzeiten; danach gibt es keinen Rückfall mehr.
6. **Wiederherstellung:** Sicherungen früherer Versionen bleiben lesbar.
7. **Verworfen:** Belege beim Update umschreiben; Prüfung lockern.
8. **Restrisiko:** Eine Lücke in der alten Engine bleibt für alte Pläne wirksam, bis sie nachgezogen sind. Kann ein Plan nicht nachziehen, steht das nur im Dienstprotokoll.

## Nachweis und Freigabe

- Tests: Laufzeit behält ihre Engine, unbekannte und falsch gepaarte Engine gesperrt; Sicherungen älterer Versionen lesbar, fremde nicht; Annahme je nach installierter Engine und Engines der Pläne; Link statt Beleg übergangen.
- Tests zum Nachziehen: Einsetzen mit und ohne Abbruch, unvollständiger Beleg übergangen, jede andere Änderung und eine belegte Laufzeit abgelehnt; Warten auf die Bestätigung, Wiederholung nach Fehler, Neustart, kein Neustart bei abgelehntem Beleg.
- qemu mit SELinux, nur Testschlüssel: Gerät mit restic 0.19.1, Pool, Rechner und Sicherungen auf ein Paket mit restic 0.20.0 und neuerem Kernel aktualisiert. Nach der Bestätigung verglich der Server die Listen und zog den Plan nach; der alte Beleg liegt daneben. Danach fertig: Backup und Wiederherstellung mit altem Agenten, Backup mit neuem Agenten und alter Einrichtung, Wiederherstellung eines Punkts von vor dem Update, neuer Rechner mit restic 0.20.0.
- Nicht in qemu geprüft: ein verbundener Rechner wechselt sein restic. Die Oberfläche bietet für ihn keine neue Einrichtungsdatei an; er bleibt bei 0.19.1.
