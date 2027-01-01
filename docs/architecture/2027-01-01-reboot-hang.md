# Der Neustart darf nicht hängen bleiben

## Kontext und Status

- 1. Januar 2027. Status: vorgeschlagen für die Version nach 0.9.3, wartet auf die Freigabe von Justus. Arbeitspakete #33 und #54.
- Die Test-VM auf Unraid (QXL-Grafik) war nach einem Neustart nicht mehr erreichbar. Laut Auswertung ihres Speicherabbilds wartet PID 1 im Neustart auf eine Sperre des Grafiktreibers: `kernel_restart` → `device_shutdown` → `drm_atomic_helper_shutdown` → `drm_modeset_lock`. Ein Kernelprozess für die Konsolenausgabe (`drm_fb_helper_damage_work`) steckt in qxl.
- Derselbe Aufrufweg von PID 1 ist in qemu nachgestellt. Dort wartet der Konsolenprozess in `qxl_ring_push`, auf der Test-VM in `qxl_fence_wait`. Beide warten auf den Host.
- Der Fehler ist für den Kernel bekannt, siehe [Debian](https://lists.debian.org/debian-kernel/2025/12/msg00106.html) und den [Patchvorschlag](https://lkml.iu.edu/2607.3/00892.html).

## Optionen und Entscheidung

1. Nichts ändern und nur die Grafikkarte der VM umstellen: schützt andere Installationen mit QXL nicht.
2. `RebootWatchdogSec`: in qemu mit 60 s geprüft, ohne Wirkung. Die VM hing nach 260 s noch. Der iTCO-Watchdog wird offenbar vor dem Beenden der Treiber angehalten.
3. `blacklist qxl` oder ein Kernelparameter in `grub.cfg`: Ein Update ersetzt `grub.cfg` nicht, vorhandene Geräte bekämen den Schutz nie.
4. **Gewählt:** zwei Teile, beide im Slot.
   - qxl wird über `/usr/lib/modprobe.d` nicht geladen. Die Konsole läuft über den Bildspeicher der Firmware (`simpledrm`). Die Datei liegt vor dem Bau des initramfs im Image.
   - Kurz vor dem Neustart, nach dem Aushängen der Dateisysteme, schaltet ein Aufruf in `system-shutdown` den Kernelabbruch bei blockierten Aufgaben ein. Hängt irgendein Treiber 2 Minuten, startet `panic=10` das Gerät neu.

Der Wächter gilt nur für den Neustart, nicht für das Ausschalten: Dort würde er das Gerät wieder einschalten. Im laufenden Betrieb ändert sich nichts. Der Neustart bei Blockaden im Betrieb ist ein [eigener Vorschlag](https://git.gozdzik.online/Justus/Ur-BackupOS/pulls/227).

Der Aufruf ist ein kurzes Shellskript ohne Fachlogik, weil systemd-shutdown an dieser Stelle nur Programme aus diesem Ordner startet.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Verfügbarkeit nach Neustart und Update.
2. Vertrauensgrenzen: Ein Host, der die Grafikkarte nicht bedient, hält den Gast nicht mehr auf. Keine neue Schnittstelle.
3. Angreifer und Fehler: Hängt beim Neustart etwas anderes als Grafik, greift der Wächter ebenso.
4. Rechte und Secrets: Der Aufruf läuft als root aus dem schreibgeschützten Teil des Slots, schreibt drei Kernelwerte und liest keine Daten.
5. Datenerhalt: Der Abbruch kommt erst, nachdem Dienste beendet und Dateisysteme ausgehängt sind. Ließ sich ein Dateisystem nicht aushängen, wirkt er wie ein Stromausfall.
6. Wiederherstellung: unverändert. Der Rückfall auf den alten Slot bringt auch dessen Verhalten zurück.
7. Gegenmaßnahmen und Alternativen: Die Sperre nimmt die bekannte Ursache weg, der Wächter begrenzt unbekannte.
8. Restrisiken: Den Neustart **in** die erste Version mit diesem Schutz führt noch das alte System aus. Mit QXL kann er ein letztes Mal hängen. Ohne UEFI-Bildspeicher gibt es ohne qxl kein Bild; das Image startet aber nur über UEFI.

## Nachweis und Freigabe

qemu 11.0.5, Q35, OVMF, `qxl-vga`, VNC, Kopie von 0.9.2 ohne Pool. Der Host wird unwillig gemacht, indem nur der Grafikfaden von QEMU angehalten wird, während der Gast viel auf die Konsole schreibt. Danach normaler Neustart.

| Stand | Ergebnis |
| --- | --- |
| 0.9.2 unverändert | hängt, nach 200 s abgebrochen; PID 1 mit demselben Aufrufweg wie auf der Test-VM |
| `RuntimeWatchdogSec=60`, `RebootWatchdogSec=60` | hängt, nach 260 s abgebrochen |
| Wächter, qxl aktiv | Kernelabbruch nach 122 s Blockade, danach wieder oben |
| qxl gesperrt | Gast startet sofort neu, 5 von 5; dreimal bis zum vollständigen Start verfolgt |
| beides, Neustart in den anderen Slot | startet sofort, neuer Slot ist oben |
| beides, Ausschalten | aus nach 1 s |

- Sobald der Gast zurücksetzt, läuft der Grafikfaden wieder. Sonst bliebe QEMU selbst stehen.
- Mit gesperrtem qxl zeigt der Bildschirm das Menü in 1280 × 800, die Tastatur der VM bedient es.
- Ohne angehaltenen Grafikfaden ließ sich der Hänger nicht auslösen: 10 erzwungene Neustarts mit Dauerausgabe liefen durch. Was den Host auf Unraid zum Stillstand brachte, ist offen.
- `TestImageRestartCannotHang` prüft Bauskript, Sperre und Wächter.

- Gebautes Laborimage aus #223, #226 und diesem Stand, Testschlüssel, nur in qemu:
  - Update von 0.9.2 mit dem kleinen Paket über die Weboberfläche mit QXL: erfolgreich.
  - Neustart über das Konsolenmenü: viermal mit QXL (34 s, 45 s mit angehaltenem Grafikfaden, 34 s, frisch aufgesetzt 27 s), zweimal mit VGA (27 s).
  - Ausschalten über ACPI mit beiden Karten: aus nach 1 s.

Offen: die Test-VM auf Unraid und echte Hardware.

Rückfall: vorheriger Slot. Backupformate, Schema und Schnittstellen sind nicht betroffen.
