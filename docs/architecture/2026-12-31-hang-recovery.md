# Hänger lösen sich selbst

## Kontext und Status

- 31. Dezember 2026. Status: vorgeschlagen, nicht freigegeben. Arbeitspakete #33 und #54.
- Auslöser: Die Test-VM blieb nach dem Start stehen, Netz und Konsole waren tot. Das Speicherabbild zeigt Aufgaben, die über 1200 s im Kernel blockiert waren. Der Hänger sitzt im Neustart und hat einen eigenen [Vorschlag](https://git.gozdzik.online/Justus/Ur-BackupOS/src/branch/claude/reboot-hang/docs/architecture/2027-01-01-reboot-hang.md). Hier geht es um Blockaden im laufenden Betrieb. Der Zustand endete erst durch hartes Zurücksetzen von Hand.
- Bisher: `panic=10` startet nach einem Kernelabbruch neu. Ein Hänger ohne Abbruch löst nichts aus. Der Watchdog der VM ist vorhanden (iTCO), systemd nutzt ihn im Betrieb aber nicht.

## Optionen und Entscheidung

1. Nichts ändern: Das Gerät bleibt stehen, bis jemand eingreift. In dieser Zeit läuft keine Sicherung.
2. **Vorgeschlagen:** zwei Stufen.
   - `RuntimeWatchdogSec=60`: Antwortet systemd 60 s nicht, setzt der Hardware-Watchdog das Gerät zurück. Ohne Watchdog bleibt die Einstellung ohne Wirkung.
   - `hung_task_panic` nach 300 s, geprüft alle 60 s: Bleibt eine Aufgabe so lange im Kernel blockiert, bricht er ab und startet neu.
3. Zusätzlich `softlockup_panic`: verworfen. Auf einem überlasteten VM-Host kann ein Kern ohne eigenen Fehler lange stehen.
4. Vorgabe von 120 s für blockierte Aufgaben: verworfen, zu knapp für langsame oder anlaufende Platten.
5. Kernelmeldung über UEFI-Variablen retten (`efi_pstore`): in qemu möglich, aber erst nach eigener Prüfung. Auf echter Hardware schreibt das in den Speicher der Firmware, und das Aufräumen dort ist nicht belegt.

Kernelmeldungen gehen schon heute auf Bildschirm und serielle Konsole. In Unraid bleiben sie nur erhalten, wenn die serielle Konsole in eine Datei schreibt. Das ist eine Einstellung der VM, nicht des Images.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Verfügbarkeit und laufende Sicherungen.
2. Vertrauensgrenzen: keine neue Schnittstelle und keine neuen Rechte.
3. Angreifer und Fehler: Wer eine Aufgabe 5 Minuten im Kernel blockieren kann, löst einen Neustart aus. Das gilt auch für eine Platte, die so lange nicht antwortet. Bleibt der Fehler bestehen, startet das Gerät immer wieder neu.
4. Rechte und Secrets: nicht betroffen.
5. Datenerhalt: Der Neustart wirkt wie ein Stromausfall. Eine laufende Sicherung bricht ab und gilt nicht als erfolgreich. Bestätigte Sicherungen liegen vorher auf der Platte.
6. Wiederherstellung: Hängt ein neuer Slot in der Probezeit, führt der Neustart zurück auf den alten.
7. Gegenmaßnahmen: lange Grenze, keine Auslösung durch Last allein, kein Zurücksetzen durch eine pausierte VM.
8. Restrisiken: Ein hängender Neustart wird vom Watchdog nicht abgebrochen, das ist in qemu geprüft. Ein langer Plattenaussetzer unterbricht Sicherungen, die sich sonst erholt hätten. Eine Neustartschleife ist möglich. Stehen Zeitgeber und alle Kerne still, hilft nur der Hardware-Watchdog.

## Nachweis und Freigabe

qemu, 31. Dezember, Kopie von 0.9.2 ohne Pool, Watchdog iTCO mit `reset`:

| Probe | Ergebnis |
| --- | --- |
| Dateisystem eingefroren, eine Aufgabe schreibt, Grenze 300 s | Abbruch nach 307 s Blockade, danach Neustart ohne Eingriff |
| Alle vier Kerne durch Echtzeitschleifen belegt | nach 143 s wieder oben |
| Dasselbe mit den kleinen Zeitanteilen, die der Kernel normal zurückhält (Slot mit 0.9.1, zwei Kerne) | kein Zurücksetzen, systemd läuft weiter |
| VM 200 s pausiert und fortgesetzt | kein Neustart |

Offen, vor einer Freigabe nötig:

- Neustart während einer laufenden Sicherung mit Pool.
- Watchdog der Test-VM auf Unraid und echte Hardware.
- Verhalten bei einer Platte, die dauerhaft nicht antwortet.
- Vollständig gebautes Image.
- Entscheidung, ob nach mehreren Neustarts in Folge Schluss sein soll.

Rückfall: vorheriger Slot. Backupformate, Schema und Schnittstellen sind nicht betroffen.
