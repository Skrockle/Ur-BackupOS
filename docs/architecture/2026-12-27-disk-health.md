# Zustand der Platten: SMART und Temperatur (#33, #54)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden.
- REQ-OPS-001, REQ-OPS-002; SEC-018.
- Problem: Die Oberfläche sah eine Platte erst, wenn sie fehlte. Was Platten vorher selbst melden, war nicht zu sehen.

## Optionen und Entscheidung

1. SMART in Go selbst sprechen. Das wäre eine zweite Umsetzung für ATA, SAS und NVMe samt Sonderfällen je Hersteller. Verworfen.
2. `smartd` als dauernder Dienst. Er meldet per Mail am System vorbei und bräuchte eine zweite Konfiguration. Verworfen; der Dienst ist im Image gesperrt, weil Rocky ihn sonst beim ersten Start einschaltet.
3. **Gewählt:** `smartctl` aus Rocky BaseOS (smartmontools 7.4-9.el10), aufgerufen von einem eigenen Root-Helfer `urbackupos-disks`, eine Minute nach dem Start und dann alle 30 Minuten.

- **Herkunft:** `smartmontools` und das vom Paket verlangte `smartmontools-selinux` kommen aus dem signierten Paketverzeichnis von Rocky BaseOS. Sie stehen mit SHA-256 in der Paketliste des Images. Die übrigen Pakete behalten ihre Fassung.
- **Nur lesen:** Der Helfer nimmt keine Anfrage und kein Argument an. Er ruft `smartctl` mit festen Argumenten auf: Kennung, Urteil und Werte. Er startet keinen Selbsttest und schaltet nichts ein.
- **Ruhende Platten** werden nicht geweckt. Ihre letzten Werte bleiben mit Zeitpunkt stehen.
- **Anzeige:** Speicher zeigt je Platte Zustand, Modell, Temperatur, defekte Sektoren (ersetzt und unlesbar), Betriebsstunden und Verschleiß. Was eine Platte nicht meldet, bleibt ein Strich.
- **Zustand:** „Ausfall erwartet“ ist das Urteil der Platte selbst. „Auffällig“ heißt: ersetzte oder unlesbare Sektoren, oder die vorgesehene Lebensdauer ist verbraucht. Eine Temperaturgrenze gibt es nicht, weil sie je Modell verschieden ist.
- **Meldung:** offener Punkt auf der Übersicht und Benachrichtigung „Platte auffällig“, einmal je Platte und Zustand.
- Werte älter als zwei Stunden gelten nicht mehr. Fehlende Werte sind weder Alarm noch Entwarnung.
- Das [Diagnosepaket](2026-12-27-diagnostics-package.md) nennt die Werte je Platz, ohne Modell und Seriennummer.

## Sicherheitsbewertung

1. **Schutzgüter:** Verfügbarkeit und Inhalt der Datenplatten und der Systemplatte.
2. **Vertrauensgrenzen:** Platte zu Helfer, Helfer zu Server. Der Server liest nur eine kleine Datei in `/run`, die root gehört. Es gibt keinen Weg vom Browser oder Server zum Helfer.
3. **Angreifer und Fehler:** Eine Platte kann beliebigen Text als Modell melden. Er wird auf druckbare Zeichen und 64 Stellen begrenzt und als Text angezeigt. Eine Antwort über 1 MiB, unlesbares JSON oder eine hängende Platte nach 30 Sekunden zählt als „keine Werte“.
4. **Rechte und Secrets:** Der Helfer läuft als root mit zwei Rechten: `CAP_SYS_RAWIO` für ATA und SAS, `CAP_SYS_ADMIN` für NVMe. Er sieht nur Plattengeräte und kann sie nur lesend öffnen. Die Schlüssel unter `/srv/ubos`, der Pool und das Netz sind für ihn gesperrt.
5. **Datenerhalt:** Der Helfer schreibt nur seine Statusdatei. Die beiden Rechte erlauben im Prinzip auch schreibende Befehle an eine Platte; davor schützen die festen Argumente, nicht der Kernel.
6. **Wiederherstellung:** nicht betroffen. Ohne Helfer fehlen nur die Werte.
7. **Verworfene Alternativen:** siehe oben; dazu eine Anfrage des Servers für neue Werte, weil sie einen weiteren Weg zu einem Root-Programm öffnet.
8. **Restrisiken:** Platten fallen auch ohne Vorwarnung aus. „In Ordnung“ ist die Aussage der Platte, keine Prüfung der Daten. USB-Gehäuse und RAID-Adapter reichen SMART oft nicht durch. Den Verschleiß von SATA-SSDs nennt smartmontools 7.4 nicht einheitlich, dort steht ein Strich.

## Nachweis

- Tests: Antworten von ATA, SAS und NVMe, ausfallende, abgenutzte und stumme Platten, unsinnige Werte, ruhende Platte, veralteter Status, Rechte, einmalige Meldung je Zustand.
- Browserprobe: 360 bis 1440 px, vier Farben, hell und dunkel.
- qemu: Systemplatte und zwei Datenplatten an SATA zeigten Urteil, Temperatur, Betriebsstunden und Sektoren, eine Platte an SCSI „Keine SMART-Werte“. Der zweite Lauf kam nach 30 Minuten von selbst. Der Leser kam mit seinen eingeschränkten Rechten aus, `smartd` war gesperrt. Nicht in qemu geprüft: NVMe und SAS, eine ruhende und eine ausfallende Platte.
- Offen: Prüfung mit echten Platten. qemu ahmt nur wenige Werte nach.
