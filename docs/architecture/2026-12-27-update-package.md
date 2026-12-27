# Slot-Archiv und signiertes Updatepaket (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Schritte 1 und 2 des Entwurfs für Updates über zwei Systemslots.
- REQ-OPS-001, REQ-OPS-002; SEC-018.
- Auf dem Gerät nimmt der [Update-Helfer](2026-12-27-update-helper.md) Pakete an. Hochgeladen werden sie über die [Seite „Updates“](2026-12-27-update-page.md).

## Entscheidung

- **Kernel je Slot:** Kernel und Startdateisystem heißen in jedem Slot fest `/boot/vmlinuz` und `/boot/initramfs.img`. grub.cfg gilt für beide Slots und nennt keine Version mehr. Geräte mit älterem Image werden neu installiert.
- **Slot-Archiv** (`internal/slotimage`): tar mit gzip. Zuerst das Manifest, dann jeder Dateiinhalt genau einmal unter seiner SHA-256. Das Manifest nennt je Eintrag Pfad, Art, Rechte, Besitzer, Zeit, SELinux-Label, Capabilities, Größe und Prüfsumme. Erlaubt sind nur Verzeichnisse, Dateien und Links; Eltern stehen vor Kindern und sind immer Verzeichnisse. `etc/fstab` und `etc/machine-id` gehören dem Slot und fehlen im Archiv.
- **Paket** (`internal/sysupdate`): tar mit Schlüsselkette, TUF-Metadaten und Slot-Archiv in fester Reihenfolge. Ein fremdes Paket scheitert so vor dem großen Teil. Signiert sind Version, Quellcommit, älteste zulässige Ausgangsversion, Zustandsschema, Prüfsummen von restic und RustFS sowie der Digest des Slot-Manifests.
- **Schlüssel:** Hauptschlüssel und Freigabeschlüssel, beide Ed25519. Der Hauptschlüssel ersetzt nur den Freigabeschlüssel. Neue Wurzeln brauchen die Unterschrift der vorherigen; Lücken in der Kette werden abgelehnt. Justus hat entschieden, dass die CI unterschreibt; Format und Prüfung hängen nicht vom Ort ab.
- **Laufzeiten:** Paket 180 Tage, Wurzel fünf Jahre. Danach wird abgelehnt.
- **Annahme** (`Release.Accept`): nur neuere Versionen, nur ab der genannten Ausgangsversion, kein älteres Zustandsschema. Die restic-Versionen des Geräts und seiner Pläne müssen in der signierten Liste stehen ([Übergang](2026-12-27-engine-succession.md)). Eine andere RustFS-Version wird vorerst abgelehnt.
- **Werkzeug** `urbackupos-sysrelease`, läuft nie auf dem Gerät: `init`, `replace-release-key`, `pack`, `sign`. Private Schlüssel liegen mit Passwort verschlüsselt (age, scrypt). `pack` verlangt denselben Quellcommit wie der Slot und lehnt einen Slot mit SSH-Schlüssel ab. `sign` läuft auch unter Windows und macOS.
- `deploy/appliance/release.json` nennt Versionsnummer und Namen. Beide werden für jedes Release erhöht.

## Ablauf eines Releases

1. `build-image.sh` mit `UBOS_IMAGE_SLOT_OUT` und `UBOS_IMAGE_SLOT_TOOL` baut Image und Slot-Archiv.
2. `urbackupos-sysrelease sign --keys … --release … --out …` unterschreibt auf dem Rechner mit dem Freigabeschlüssel.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Integrität des Systems, private Schlüssel. Gesicherte Daten sind nicht betroffen.
2. **Vertrauensgrenzen:** Paket und Transport gelten als feindlich. Vertraut wird nur der Wurzel im Image.
3. **Angreifer und Fehler:** Fremde, veränderte, abgeschnittene, abgelaufene und ältere Pakete werden abgelehnt. Pakete eines ersetzten Freigabeschlüssels ebenfalls, sobald das Gerät die neue Wurzel kennt. Ein Eintrag unter einem Link oder mit `..` macht das ganze Manifest ungültig.
4. **Rechte und Secrets:** Im Repository und im Image liegen keine privaten Schlüssel. **Es gibt noch keine echten Schlüssel.** `deploy/updates/appliance-root.json` fehlt deshalb; ohne diese Datei vertraut das System niemandem. Testschlüssel kommen nur nachträglich in eine qemu-Kopie, kein Bauschritt kennt sie.
5. **Datenerhalt:** Es wird nur in ein leeres Verzeichnis geschrieben. Nach einem Fehler ist der Slot unbrauchbar und wird vom Besitzer geleert.
6. **Wiederherstellung:** Unverändert; Rettungsbündel und Restore hängen nicht am Slot.
7. **Verworfen:** Image blockweise kopieren (gleiche UUID in beiden Slots), eigenes Signaturformat, getrennte Onlineschlüssel (es gibt keinen Dienst, der allein unterschreibt).
8. **Restrisiken:** Wer den Freigabeschlüssel besitzt, kontrolliert alle Geräte. Verlust des Hauptschlüssels heißt Neuinstallation der Geräte, sobald auch der Freigabeschlüssel ersetzt werden muss.

## Nachweis und Freigabe

- Go-Tests: Hin- und Rückweg mit Rechten, setuid, Links und doppeltem Inhalt; wiederholbares Archiv; jede Art von Änderung am geschriebenen Slot; falscher Digest, zu groß, abgeschnitten, verändert, zusätzliche Einträge; Manifestregeln; fremder Schlüssel, Ablauf, Schlüsselwechsel, Lücke in der Kette; Annahmeregeln; Werkzeug mit falschem Passwort.
- 27. Dezember 2026 auf der Build-VM: Image und Slot-Archiv gebaut (1681 MiB entpackt, 567 MiB gepackt). Das Image startet in qemu Slot A über `/boot/vmlinuz`, SELinux erzwingend, Server aktiv.
- Schreiben von Slot B, Start daraus und Rückfall: siehe [Update-Helfer](2026-12-27-update-helper.md).
