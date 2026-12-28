# Update-Helfer: zweiten Slot schreiben, wechseln, zurückfallen (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Schritte 3 und 4 der Updates über zwei Systemslots.
- REQ-OPS-002, REQ-SELF-001; SEC-018, SEC-019, SEC-023.
- Baut auf der [Zustandsmaschine](2026-12-05-ab-update-rollback.md) und dem [Updatepaket](2026-12-27-update-package.md) auf. Anfragen stellt die [Seite „Updates“](2026-12-27-update-page.md).
- Solange `deploy/updates/appliance-root.json` fehlt, lehnt der Helfer jedes Paket ab.

## Entscheidung

`urbackupos-sysupdate` läuft als root und kennt drei Aufrufe:

| Aufruf | Wann | Aufgabe |
| --- | --- | --- |
| `handle` | Anfrage der Konsole | `check` prüft das Paket, `prepare` schreibt den anderen Slot, `start` wechselt |
| `boot` | bei jedem Start vor dem Server | neue Version: Verzeichnisse und Zustandsschema anheben; alte Version: gescheiterten Versuch abschließen |
| `settle` | bei jedem Start nach dem Server | neue Version prüfen und behalten oder zurückkehren |

- **Anfrage:** Aktion, Benutzer, Systemstart, Zeit. Keine Pfade, Geräte oder Adressen. Eine Anfrage gilt eine Minute und nur im laufenden Systemstart. Sie liegt unter `/var/lib/urbackupos-sysupdate`, weil SELinux systemd dort das Beobachten erlaubt, im Dienstebereich nicht. Paket und Stand liegen unter `/srv/ubos/update` und überleben den Wechsel.
- **Slot finden:** Vom Gerät des laufenden Systems aus über `/sys` zur Nachbarpartition `slotA` oder `slotB` auf **derselben** Platte. Ein gleicher Name auf einer anderen Platte zählt nicht. Das Gerät wird exklusiv geöffnet; das scheitert, solange es irgendwo eingehängt ist.
- **Schreiben:** Erst das ganze Paket prüfen, dann formatieren. Ein beschädigtes Paket kostet die alte Version im anderen Slot nicht. Das neue Dateisystem behält die UUID aus grub.cfg. Beim Schreiben wird das Paket erneut geprüft, danach der Slot frisch und nur lesend eingehängt und vollständig verglichen. Vor dem Wechsel noch einmal.
- **Eigene Dateien:** `fstab` kommt aus dem laufenden Slot mit der anderen UUID, `machine-id` unverändert. Im Image ist sie leer; systemd erzeugt sie beim ersten Start, damit jedes Gerät seine eigene hat. In qemu: zwei Kopien bekamen verschiedene Kennungen, sie blieb über einen Neustart gleich, und nach einem Update tragen beide Slots dieselbe.
- **Zustand:** Alles, was die Zustandsdatenbank öffnet, läuft als Benutzer `urbackupos`, nie als root. Vor dem Wechsel: Server stoppen, prüfen, dass nichts mehr läuft, sichern, Sicherung prüfen.
- **Gesund:** Der Server läuft zweimal im Abstand von 20 Sekunden ohne Neustart dazwischen, die Oberfläche antwortet über geprüftes TLS, Version und Commit stimmen, und RustFS läuft, wenn es vorher lief. Bis zu 30 Versuche.
- **Rückfall:** Kranke Version → Neustart in den alten Slot, dort Zustand zurückspielen, Aufträge freigeben. Bricht `settle` ab oder überschreitet 15 Minuten, startet systemd neu; GRUB hat den einen Versuch verbraucht und nimmt den alten Slot.
- **Neustart und Ausschalten** warten, solange der Helfer arbeitet.
- **Native Inventur:** Der Server nimmt sie bei jedem Start selbst vor dem ersten Auftrag, und ein Update bewegt kein Repository. Der Abgleich der Zustandsmaschine hat hier deshalb nichts weiter zu tun.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** laufendes System, Zustandsdatenbank, Schlüssel im Dienstebereich. Gesicherte Daten öffnet der Helfer nicht.
2. **Vertrauensgrenzen:** Der Server und alles in seinen Verzeichnissen gilt als feindlich. Vertrauenswurzel, vorbereiteter Stand und Journal liegen root-eigen unter `/srv/ubos/system/update`.
3. **Angreifer und Fehler:** Ein übernommener Server kann nur echte, neuere Pakete auslösen, also die Verfügbarkeit stören. Links statt Dateien werden abgelehnt. Paket während des Schreibens getauscht → Slot gilt nicht als vorbereitet. Abbruch in jedem Schritt → das Journal entscheidet beim nächsten Start.
4. **Rechte:** root für Einhängen, Formatieren und GRUB. Kein Netz außer bei `settle`, das die eigene Oberfläche abfragt. Keine privaten Schlüssel auf dem Gerät.
5. **Datenerhalt:** Der bestätigte Slot wird nie beschrieben. Die Zustandssicherung bleibt bis zum nächsten Update liegen; beim Rückfall bleibt auch die ersetzte Datenbank erhalten.
6. **Wiederherstellung:** Rettungsbündel und Restore hängen nicht am Slot.
7. **Verworfen:** Prüfung nur im Server; Slot über `/dev/disk/by-partlabel` (trifft auch eine fremde Platte); Zustand als root öffnen.
8. **Restrisiken:** Ein Kernel, der ohne Absturz hängt, braucht einen Hardware-Watchdog oder einen Menschen. Während der Probe ist die Oberfläche nur lesbar, weil Änderungen beim Rückfall verloren gingen. Neue Einstellungen in `server.json` hebt ein Update noch nicht an.

## Nachweis und Freigabe

Go-Tests mit Attrappen: Ablauf bis zur Bestätigung, kranke Version, nicht gestartete Version, verweigerter Neustart, alte Anfrage, Link statt Paket, fremder Schlüssel, andere restic- und RustFS-Version, beschädigtes Paket. Slotsuche mit doppelter, fehlender und umgelenkter Partition.

27. Dezember 2026 in qemu auf der Build-VM, Image Version 1, Paket Version 2, SELinux erzwingend, nur Testschlüssel (nachträglich in die Kopie gelegt):

| Fall | Ergebnis |
| --- | --- |
| Update | Slot B startet, wird Standard und bleibt es nach einem harten Neustart |
| Neue Version krank (RustFS lief vorher, danach nicht) | nach den Versuchen zurück in Slot A, Zustand zurückgespielt, Aufträge frei |
| Strom weg während der Probe | zurück in Slot A, Zustand zurückgespielt, Aufträge frei |
| Kernel im neuen Slot fehlt | GRUB nimmt sofort Slot A, Zustand zurückgespielt, Aufträge frei |

Prüfen dauerte rund 15 Sekunden, Schreiben rund 90 Sekunden.

Ein Update auf einen anderen Kernel samt Rückfall ist beim [Paketsatz](2026-11-30-appliance-bundle-manifest.md) nachgewiesen.

Offen: echte Schemaanhebung, voller Datenpool, Stromausfall beim Schreiben, echte Hardware.
