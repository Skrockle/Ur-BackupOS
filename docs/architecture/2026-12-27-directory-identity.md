# Verzeichnisse nach einem Neustart wiedererkennen (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: umgesetzt.
- Betroffen: `internal/privatefs`, `internal/restorebinding`, `internal/restoretarget`, `internal/restic`, `internal/sourceprofile`. Ergänzt [Restorezielbox](2026-10-31-restore-target-box.md), [Quellunabhängige Runtime](2026-10-31-source-independent-runtime.md) und [Kaltstart mit fehlender Platte](2026-12-27-pool-degraded-start.md).
- Problem: Startete die Appliance ohne eine Datenplatte, blieb jeder Plan gesperrt („Schlüssel, Programme oder Wiederherstellung nicht nutzbar“). Dasselbe geschah mit allen Platten, wenn die Systemplatte einen anderen Namen bekam.

**Ursache:** Der Plan merkt sich seinen Wiederherstellungsordner als Prüfsumme aus Gerätenummer und Inode. Die Gerätenummer vergibt der Kernel in der Reihenfolge, in der er die Platten findet. Fehlt eine Platte, rückt die Systemplatte auf, und derselbe Ordner gilt als fremd.

**Warum der Nachweis zum Kaltstart es nicht zeigte:** Dort war kein Rechner eingerichtet; geprüft wurden Pool, Speicherseite und Übersicht, aber kein Plan. Außerdem hing die Systemplatte im Labor immer vor den Datenplatten und hieß deshalb mit und ohne fehlende Platte `vda`. Seitdem gehört zu jeder Abnahme mit geänderten Platten eine Sicherung und eine Wiederherstellung.

## Entscheidung

1. Gespeicherte Kennungen enthalten zusätzlich eine **stabile Kennung** aus Dateisystemkennung und Inode. Ist sie bekannt, entscheidet nur sie.
2. Die Kennung kommt je Dateisystem auf genau einem festen Weg, ohne Rechte:

| Dateisystem | Quelle | Grund |
| --- | --- | --- |
| XFS | UUID aus `XFS_IOC_FSGEOMETRY_V1` | `f_fsid` ist hier nur die Gerätenummer (geprüft: Gerät `fd02`, `f_fsid` `fd0200000000`) |
| ext4 | `f_fsid` | vom Kernel aus der UUID gebildet |
| btrfs | `f_fsid` | aus UUID und Subvolume gebildet. Die UUID allein reicht nicht: Ein Snapshot hat dieselbe UUID und dieselben Inodes |
| andere | keine | alte Regel mit Gerätenummer, sichtbar als Format 1 |

`FS_IOC_GETFSUUID` wird bewusst nicht verwendet: Ältere Kernel auf Rechnern kennen es nicht, und ein Wechsel des Wegs ergäbe für denselben Ordner einen anderen Wert. Es unterscheidet auch keine btrfs-Subvolumes.

3. Vergleiche innerhalb eines laufenden Vorgangs bleiben bei Gerät und Inode.

| Gespeicherte Stelle | Jetzt |
| --- | --- |
| Zielprofil (`restorebinding`) | Format 2 mit stabiler Kennung |
| Zielbox (`restoretarget`, `ready.json`) | Format 2 mit stabiler Kennung |
| Startbeleg und Abschluss einer Wiederherstellung | unverändert. Der Wert ist nur noch ein Name, der die Belege an ihre Zielbox bindet; den Ordner erkennt die Box |
| Quellprofil auf dem Rechner (`sourceprofile`) | stabile Kennung zusätzlich |
| Auftrag an den Launcher, `restore_destinations`, Hardlinkprüfung | nicht gespeichert, unverändert |

Kein neues Datenbankschema.

## Übergang

Andere Belege, das Runtimemanifest und die Datenbank halten Prüfsummen der alten Einträge. Die Einträge selbst dürfen sich deshalb nicht ändern. Die stabile Kennung kommt in eine eigene Datei im selben Verzeichnis (`directory-identity-….json`, Format 2), gebunden an die Prüfsumme des Eintrags:

- Alte Kennung stimmt noch: Die Datei wird beim nächsten Öffnen angelegt. Ab dann entscheidet nur sie.
- Alte Kennung stimmt nicht: nichts wird geschrieben oder geraten. Der Plan bleibt gesperrt mit „Wiederherstellungsordner nicht wiedererkannt“. Startet die Appliance wieder mit der ursprünglichen Reihenfolge, wird der Eintrag ergänzt.
- Die Datei ist beschädigt, verlinkt, für andere lesbar oder gehört zu einem anderen Eintrag: Ablehnung, kein Rückfall auf die alte Kennung.
- Lässt sie sich nicht schreiben, gilt weiter die alte Kennung; der nächste Start versucht es erneut.

Rückfall auf eine ältere Version: Ergänzte alte Pläne laufen dort wie vorher. Neu angelegte Pläne, Zielboxen und Quellprofile lehnt sie ab, bis wieder die neue Version läuft.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Zuordnung von Plan, Wiederherstellungsordner und Zielbox; Quelle eines Rechners.
2. Vertrauensgrenzen: Die Kennung kommt vom Kernel über das geöffnete Verzeichnis, nie aus Netzwerkdaten. Sie erkennt etwas wieder, sie gibt nichts frei. Pfad, Eigentümer, Rechte und Verweise werden wie bisher zusätzlich geprüft.
3. Angreifer/Fehler: Ersetzter Ordner, Verweis, anderes Dateisystem mit gleichem Inode und fehlender Ordner werden abgelehnt. Vorher hätte ein anderes Dateisystem mit derselben Gerätenummer und demselben Inode als dasselbe gegolten; das ist jetzt ausgeschlossen.
4. **Kopie mit gleicher UUID:** Eine blockweise Kopie der Systemplatte ist am Dateisystem nicht vom Original zu unterscheiden und gilt als dasselbe. Beim Umzug auf eine neue Platte ist das erwünscht. Auch alle Appliances aus demselben Image haben dieselbe UUID. Hängen Original und Kopie zugleich an, entscheidet weiter, was am festen Pfad eingehängt ist. Ausgeführt wird deswegen nichts zusätzlich: Belege, Journal und Datenbank müssen zusammenpassen, und eine Wiederherstellung schreibt nur in eine neue Box. XFS hängt dieselbe UUID nicht zweimal ein; btrfs vergibt einer zweiten Kopie eine vorläufige andere Kennung, die nicht passt.
5. Rechte und Secrets: keine neuen.
6. Datenerhalt: Es wird nichts gelöscht oder überschrieben.
7. Alternativen: feste Plattennamen über udev verworfen, die Gerätenummer bleibt trotzdem veränderlich. Einträge umschreiben verworfen, weil es Manifest, Datenbank und Abschlussbelege bricht. Prüfung weglassen verworfen.
8. Restrisiken: Ein gelöschter und mit demselben Inode neu angelegter Ordner wird wie bisher nicht erkannt. Neue UUID (`xfs_admin -U`, `tune2fs -U`) sperrt den Plan. Auf Dateisystemen ohne Kennung und auf macOS bleibt die alte Schwäche.

## Nachweis und Freigabe

- Vorher rot: `TestRestoreRootSurvivesAnotherDeviceNumber`.
- `TestOldRestoreProfileIsCompletedOnlyWhileItMatches`, `TestAnotherRestoreRootIsRefused`, `TestBoxSurvivesAnotherDeviceNumber`, `TestSourceRootSurvivesAnotherDeviceNumber`, `TestDirectoryPinUsesTheFileSystemAndTheInode`, `TestFileSystemWithoutIdentifierKeepsTheOldRule`, Sperrgrund in `agent_plans_test.go`.
- `TestRebuiltPlanKnowsItsNewRestoreFolder`: Ein nach dem Zurückspielen der Konfiguration neu aufgebauter Plan kennt seinen Ordner ebenfalls dauerhaft. `TestComputerSetupVomFormularBisZumRestore` läuft bis zur Wiederherstellung auf einer neuen Systemplatte durch.
- Image in qemu, acht Datenplatten, zwei echte Rechner: einer mit einem Plan aus der Version davor, einer mit einem neuen Plan. Mit der alten Version waren die Pläne ohne Platte 3 und mit der Systemplatte als `vda` gesperrt. Mit der neuen lief nach jedem Kaltstart je Rechner eine Sicherung und eine Wiederherstellung, und Inhalte, Rechte, Zeiten und Verweise stimmten mit der Quelle überein:

| Anordnung | Systemplatte |
| --- | --- |
| ohne Platte 3 | `vdh` |
| ohne Platten 3 und 6 | `vdg` |
| Systemplatte zuerst | `vda` |
| Systemplatte zuerst, ohne Platte 5 | `vda` |
| Datenplatten in umgekehrter Reihenfolge | `vdi` |
| Ausgangslage | `vdi` |

- Übergang: Beim ersten Start mit der neuen Version in falscher Reihenfolge blieb der alte Plan gesperrt, geschrieben wurde nichts. Nach einem Start in der ursprünglichen Reihenfolge war er ergänzt und lief danach in jeder Anordnung.
- Strom weg während einer Wiederherstellung, Start ohne eine Platte: Vor dem ersten Schreiben wurde sie von selbst wiederholt. Mitten im Schreiben blieb sie bei „Abgleich erforderlich“, und nach dem [Routervertrag](2026-10-30-adapter-routing.md) standen alle Pläne, weil der Beleg für das Prozessende fehlt. In unveränderter Reihenfolge geschah genau dasselbe. Nach `restore-abandon` liefen beide Pläne wieder, auch ohne die Platte.
- Keine Betriebsfreigabe.
