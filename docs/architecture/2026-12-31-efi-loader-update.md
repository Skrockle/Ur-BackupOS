# shim und GRUB auf installierten Geräten erneuern

31. Dezember 2026. Issues #33, #54; SEC-018. Status: vorgeschlagen. Baut auf den [Systemupdates](2026-12-27-system-updates.md) und der [täglichen Rocky-Suche](2026-12-31-rocky-update-watch.md) auf.

## Problem

Ein Update schreibt den anderen Slot. shim und GRUB liegen auf der EFI-Partition, die beide Slots gemeinsam nutzen. Dort ändert ein Update nichts, eine Lücke in GRUB bleibt also auf installierten Geräten offen, zuletzt RLSA-2026:119878.

Einfach überschreiben geht nicht: Startet der neue GRUB nicht, startet das Gerät gar nicht mehr. Der Ordner `EFI/BOOT` hilft dabei nicht, denn sein shim leitet über `fbx64.efi` auf dieselben Dateien in `EFI/rocky` weiter.

## Entscheidung

1. Der Bau legt `shimx64.efi` und `grubx64.efi` unverändert, mit ihren Secure-Boot-Signaturen, nach `/usr/lib/urbackupos/efi` in den Slot. Damit deckt die Signatur des Updatepakets sie ab.
2. Der Helfer handelt erst, wenn kein Slotwechsel offen ist und die laufende Version bestätigt wurde.
3. Er schreibt die Dateien in einen eigenen Ordner, abwechselnd `EFI/ubos-a` und `EFI/ubos-b`, nie in den gerade benutzten. Jede Datei wird neben dem Ziel geschrieben, synchronisiert, umbenannt, noch einmal synchronisiert und zurückgelesen. Das zweite Synchronisieren ist auf FAT nötig: Dort steht die Dateigröße im Verzeichniseintrag, und den legt das Umbenennen mit Größe 0 neu an.
4. Er legt einen UEFI-Starteintrag für diesen Ordner an. Den Gerätepfad übernimmt er aus dem Eintrag, mit dem das Gerät gerade gestartet ist. In die Startreihenfolge kommt der Eintrag noch nicht.
5. Er setzt `BootNext`. Beim nächsten ohnehin fälligen Neustart probiert die Firmware den neuen Startlader genau einmal. Einen eigenen Neustart löst der Helfer nicht aus.
6. Ist das Gerät über den neuen Eintrag hochgekommen und der Server läuft, kommt er an die erste Stelle der Startreihenfolge. Dass der Start über den neuen Eintrag kam, hält der Helfer schon früh beim Start fest. Fällt danach der Strom aus, bevor der Server läuft, gilt der Versuch deshalb nicht als gescheitert. Die bisherigen Einträge folgen in ihrer alten Reihenfolge.
7. Ist das Gerät stattdessen über den alten Eintrag gestartet, gilt dieser Stand als gescheitert. Der Helfer versucht dieselben Dateien nicht noch einmal und meldet es. Stimmen die Dateien im neuen Ordner nicht mehr mit ihrer Prüfsumme überein, lag es nicht am Startlader; dann schreibt er sie neu und probiert noch einmal.

Den Stand des Versuchs hält der Helfer in `/srv/ubos/system/update/loader.json` fest (`writing`, `tried`, `arrived`, `confirmed`, `refused`), lesbar nur für root. Die Updateseite zeigt daraus eine Zeile „Startlader“ und bei einem Problem einen Hinweis mit Grund. Der Dienst `urbackupos-sysupdate-loader` darf scheitern, ohne den Start oder die Slotbestätigung zu berühren.

`EFI/rocky` und `EFI/BOOT` ändert der Helfer nie. Dort liegen auch `grub.cfg` und `grubenv`; der signierte Rocky-GRUB sucht sie fest unter `/EFI/rocky`, gleich aus welchem Ordner er startet.

## Wann nichts geändert wird

In diesen Fällen bleibt alles, wie es ist, und die Updateseite nennt den Grund:

| Fall | Verhalten |
| --- | --- |
| Kein UEFI, oder UEFI-Variablen fehlen oder sind nicht beschreibbar | nichts ändern, melden |
| Erster Start an einem anderen Rechner (Stick oder Platte umgesteckt), über `EFI/BOOT` ohne eigenen Eintrag | nichts ändern, melden; es startet der alte GRUB aus `EFI/rocky` |
| Starteintrag zeigt auf eine andere Partition als die eigene EFI-Partition | nichts ändern, melden |
| Zu wenig Platz auf der EFI-Partition oder in den UEFI-Variablen | nichts ändern, melden |
| Gerät mit 0.9.x | das Update auf die neue Version läuft wie bisher; erst deren Helfer prüft den Startlader |

An einem anderen Rechner legt schon heute `fbx64.efi` von shim beim ersten Start einen Eintrag „Rocky“ an. Ab dem zweiten Start läuft es dort deshalb wie auf jedem Gerät. Liegen die passenden Dateien schon im Ordner, schreibt der Helfer sie nicht neu, denn der erste Rechner startet weiter damit.

Ein bekannter Grund lässt den Dienst nicht scheitern, sonst gälte das Gerät dauerhaft als gestört. Er steht im Protokoll und auf der Updateseite.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Startfähigkeit des Geräts, Integrität der Startkette. Backupdaten, Schlüssel und Zustand sind nicht berührt.
2. **Vertrauensgrenzen:** Die Dateien kommen nur aus dem laufenden, signierten und geprüften Slot. Der Server kann den Vorgang weder auslösen noch Pfade oder Dateien nennen. Secure Boot prüft shim und GRUB zusätzlich.
3. **Fehler und Angreifer:**
   - *Stromausfall beim Schreiben:* betrifft nur den unbenutzten Ordner. Der nächste Start vergleicht die Prüfsummen und schreibt neu.
   - *Stromausfall zwischen Eintrag und `BootNext`:* der Eintrag steht nicht in der Startreihenfolge und wird wiederverwendet.
   - *Neuer GRUB defekt:* `BootNext` gilt einmal. Danach startet der alte. Hängt der neue, ohne neu zu starten, muss jemand das Gerät einmal aus- und einschalten. In qemu war das bei einem verfälschten GRUB so: Mit Secure Boot wartet shim auf eine Taste, ohne stürzt GRUB ab. Ein abgeschnittener GRUB fiel von selbst zurück. Beides setzt voraus, dass die Datei trotz gültiger Paketsignatur defekt ist.
   - *Stromausfall im Probestart, bevor der Helfer läuft:* der neue Startlader gilt als gescheitert, obwohl er geht. Das Gerät startet mit dem alten weiter, der nächste neue Stand wird wieder probiert.
   - *Stromausfall beim Ändern der Startreihenfolge:* UEFI verlangt, dass die Firmware eine Variable ganz oder gar nicht schreibt; beide Reihenfolgen starten.
   - *Firmware ignoriert `BootNext`:* das Gerät startet mit dem alten Eintrag weiter, der Stand gilt als gescheitert.
4. **Rechte:** Der Helfer darf zusätzlich `/sys/firmware/efi/efivars` schreiben. Er ändert dort nur `BootNext`, `BootOrder` und seine eigenen zwei Einträge. Fremde Einträge bleiben samt Reihenfolge erhalten.
5. **Datenerhalt:** Der alte Startlader bleibt immer vollständig liegen und eingetragen.
6. **Wiederherstellung:** unverändert. Ein frisches Image bringt immer den aktuellen Startlader mit.
7. **Verworfen:** Dateien in `EFI/rocky` ersetzen (kein Rückweg); zweiter Weg über `EFI/BOOT` (führt auf dieselben Dateien); Auswahl per `grubenv` (greift erst, wenn GRUB schon läuft); sofortiger eigener Neustart (unterbricht den Betrieb ohne Not).
8. **Restrisiken:** Der alte, verwundbare GRUB bleibt mit gültiger Signatur auf der EFI-Partition. Wer sie beschreiben oder die Startreihenfolge ändern kann, kann ihn weiter starten; dagegen hilft nur eine Sperrliste (SBAT oder dbx). Hebt ein neues shim die SBAT-Stufe an, startet der alte GRUB nicht mehr und fällt als Rückweg weg. Manche Firmware löscht oder ordnet Einträge eigenmächtig um; dann startet wieder der alte.

## Nachweis

Laborhost, qemu/KVM mit OVMF, SELinux erzwingend, nur Testschlüssel. Ausgangslage: ein Gerät mit altem GRUB (2.12-56.el10_3) auf der EFI-Partition, im Slot liegt der neue (2.12-56.el10_3.1).

- **Erneuern, mit und ohne Secure Boot:** erster Start mit gemerktem Eintrag „wartet“, nächster Start über den neuen GRUB, danach steht er vorne. Weitere Starts bleiben dabei. Der alte Eintrag folgt an zweiter Stelle.
- **Stromausfall, mit Secure Boot, an zwölf Stellen:** nach dem Eintrag, nach dem Beleg, je Datei vor und nach dem Umbenennen, vor und nach `BootNext`, nach dem zweiten Beleg, im Probestart vor und nach dem frühen Beleg, nach der Startreihenfolge. Ein Helfer mit Haltepunkten blieb dort stehen, dann wurde qemu hart beendet. Das Gerät startete jedes Mal. In elf Fällen war der neue Startlader spätestens zwei Starts später bestätigt, im zwölften gilt er wie oben beschrieben als gescheitert.
- **Dabei gefunden:** `grubx64.efi` war nach einem Stromausfall leer, obwohl vor dem Umbenennen synchronisiert wurde. Seitdem gibt es das zweite Synchronisieren und die Prüfung der Dateien vor dem Urteil „gescheitert“.
- **Defekter GRUB, verfälscht und abgeschnitten, je mit und ohne Secure Boot:** danach startet der alte, die Seite meldet es, kein zweiter Versuch.
- **UEFI-Variablen schreibgeschützt oder nicht vorhanden:** nichts geändert, Grund gemeldet. Sind sie wieder da, wird normal erneuert.
- **EFI-Partition voll:** nichts geändert, Grund gemeldet.
- **Umgesteckt an einen Rechner mit leeren UEFI-Variablen und zurück:** startet an beiden.
- **Update von 0.9.1 mit dem vollständigen Paket über die Updateseite** (Stand des Quelltexts von 0.9.1 mit Testschlüsseln): „Update erfolgreich“, Slot B, die Seite zeigt „Startlader: Wird beim nächsten Neustart erneuert“. Nach dem Neustart zeigt sie „Aktuell“, ein Backup lief. `EFI/rocky` und `EFI/BOOT` waren danach unverändert.

**Nicht geprüft:** echte Firmware. Das betrifft vor allem, ob `BootNext` beachtet wird, ob Einträge erhalten bleiben und wie sich ein defekter GRUB dort verhält. Ebenfalls offen: ein neues shim (der Rocky-Stand hat noch dieselbe Fassung) und ein neues shim mit höherer SBAT-Stufe.
