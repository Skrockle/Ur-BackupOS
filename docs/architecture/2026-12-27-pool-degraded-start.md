# AP19/AP36: Start der Speicher-Engine mit fehlenden Platten (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: **vorgeschlagen**, umgesetzt auf `claude/pool-degraded-start` und im qemu-Labor geprüft. Nicht gemergt, weil der Vorschlag festgeschriebene Regeln ändert (siehe unten). Die Entscheidung liegt bei Justus.
- Problem: Der Pool übersteht im Betrieb den Ausfall von zwei Platten. Startet die Appliance danach neu, bleibt `rustfs.service` aus, bis alle acht Slots eingehängt sind. Eine ausgefallene Platte legt so nach dem nächsten Stromausfall Sicherung und Wiederherstellung still.
- Betroffen: `storageprov.StartPool`/`CheckSlots`/`HostSlots` (neu), `urbackupos-storage pool-open`, `pool-ready` (neu) und `rustfs-run`, Units `rustfs.service` und `urbackupos-pool-open.service`.

## Warum die Bedingungen nicht einfach entfallen dürfen

Geprüft im Quelltext von RustFS 1.0.7 (gepatchter Stand AP36) und im Labor:

- Das Öffnen einer lokalen Platte schreibt zuerst eine Probe und legt die Verzeichnisse für die Belegung an. Erst danach liest es `format.json`. Ein leeres, nicht eingehängtes Slotverzeichnis bekäme also Daten auf der Systemplatte.
- Die Prüfung auf getrennte Laufwerke lehnt nur zwei Pfade auf demselben Gerät ab. Ein einzelnes leeres Verzeichnis auf der Systemplatte fällt nicht auf.
- Ein nicht vorhandenes Verzeichnis ist beim Start ein endgültiger Fehler. Geduldet wird nur „Zugriff verweigert“.

## Optionen und Entscheidungsvorschlag

1. Wie bisher nur mit acht Platten starten. Sicher, aber eine defekte Platte hält nach einem Neustart alles an.
2. Bedingungen streichen. Verworfen: schreibt auf die Systemplatte.
3. **Geschützter Platzhalter je fehlender Platte** (vorgeschlagen).

Ablauf von `pool-open`:

- Alle vorhandenen Platten öffnen wie bisher. Fehlt eine, bis zu 60 Sekunden lang erneut suchen.
- Danach bei höchstens zwei fehlenden Platten auf jeden leeren Platz ein leeres `tmpfs` einhängen: ein einziger Inode, keine Rechte, unveränderlich (`FS_IMMUTABLE_FL`). Dort kann auch root nichts anlegen.
- Prüfen, dass jeder der acht Plätze eine eingehängte Platte oder ein solcher Platzhalter ist, dann `rustfs.service` starten.
- Weiter alle 30 Sekunden nach der Platte suchen. Eine zurückgekehrte Platte wird **über** den Platzhalter gehängt. Der Platzhalter wird nie ausgehängt, das Verzeichnis der Systemplatte liegt also nie offen. RustFS übernimmt die Platte ohne Neustart und baut fehlende Teile nach.

Als fehlend gilt nur eine Platte, deren Datenträger nicht da ist. Fehlender Schlüssel, gescheitertes Entsperren oder Einhängen, doppelte oder anderswo geöffnete Platte: Der Pool startet weiterhin nicht.

`rustfs.service` prüft die Plätze zweimal selbst: als `ExecCondition` (`pool-ready`; der Dienst wird übersprungen, nicht als Fehler gemeldet) und unmittelbar vor `exec` in `rustfs-run`. Beide verlangen mindestens sechs verschiedene eingehängte Platten.

## Geänderte festgeschriebene Regeln

- `AGENTS.md`, Schutzregeln: „Fehlende Schlüssel, unklare Sperren, **fehlender Mount** oder unbekannter Jobzustand führen zu Blockierung/Abgleich, niemals zur stillen Abschwächung des Schutzes.“ Der Vorschlag nimmt genau einen Fall aus: höchstens zwei fehlende Platten bei geschützten Plätzen. `AGENTS.md` ist auf dem Branch noch unverändert.
- [Pool im Image](2026-12-20-pool-create-rustfs.md): `ConditionPathIsMountPoint` für alle acht Slots und „Weniger als acht Slots eingehängt → RustFS startet nicht“.
- [Pooldatei](2026-12-20-pool-file-ab.md): „RustFS startet weiterhin nur mit allen acht Slots“; der Betrieb mit fehlender Platte war dort als offener Punkt vermerkt.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Backupdaten, Systemplatte, Verfügbarkeit von Sicherung und Wiederherstellung.
2. Vertrauensgrenzen: unverändert. Nur root-eigene Dienste hängen ein; der Serverbenutzer kann weder Platzhalter setzen noch den Start erzwingen.
3. Angreifer/Fehler: Platte abgezogen → Betrieb mit verringerter Redundanz. Drei Platten fehlen → kein Start. Absturz zwischen Einhängen und Schutzmerkmal → schon ohne Merkmal lässt der eine Inode keine Datei zu, die Prüfung verweigert, der nächste Lauf ergänzt das Merkmal. Bloßes Verzeichnis, beschreibbares `tmpfs` oder zweimal dieselbe Platte → kein Start.
4. Rechte und Secrets: keine neuen.
5. Datenerhalt: Im Startpfad wird nichts formatiert, geschlossen oder ausgehängt.
6. Wiederherstellung: Zurückgekehrte Platten werden automatisch nachgezogen. Der Ersatz durch eine neue Platte bleibt ein eigener Schritt.
7. Gegenmaßnahmen und Alternativen: siehe Optionen.
8. Restrisiken:
   - Was bei fehlenden Platten geschrieben wird, liegt nur auf den übrigen. Bei sechs Platten gibt es für neue Daten keine Reserve, bis die Platten zurück und nachgezogen sind.
   - Im Labor beobachtet: Mit sieben Platten geschriebene Daten waren nicht lesbar, als s4 zurück, aber noch nicht nachgezogen war und zugleich zwei andere Platten fehlten. RustFS meldete einen Fehler statt falscher Daten. Nach Rückkehr der Platten waren alle Daten gleich.
   - RustFS schreibt laufend Fehlerzeilen über die Platzhalter, `pool-open` alle 30 Sekunden eine Meldung.
   - Die Weboberfläche nennt eine fehlende Platte auf der Appliance bisher nirgends. Ohne Warnung fällt der Betrieb ohne Reserve nicht auf. Sie sollte vor oder mit diesem Start kommen.
   - Neue Rechner lassen sich erst wieder einrichten, wenn alle Platten da sind. RustFS lehnt neue Buckets schon bei einer fehlenden Platte ab ([Speicher-Helfer](2026-12-27-pool-source-helper.md)).
   - Keine Betriebsfreigabe.

## Nachweis und Freigabe

- `internal/storageprov/degraded_test.go`: sieben und sechs Platten starten mit Platzhaltern, fünf nicht und ohne Platzhalter; Rückkehr ohne Aushängen; verspätete Platte wird abgewartet; fehlender Schlüssel, gescheitertes Entsperren oder Einhängen und anderswo geöffnete Platte bleiben gesperrt; ungeeignete Plätze werden abgelehnt.
- `cmd/urbackupos-storage/main_test.go`: `rustfs-run` und `pool-ready` verweigern bloße Verzeichnisse.
- Labor (qemu, Appliance-Image mit SELinux im Modus Enforcing, acht Platten zu 20 GB, Programm und Units dieses Branches, jeweils Kaltstart):

| Platten beim Start | Ergebnis |
| --- | --- |
| 8 | Start nach 56 s ohne Platzhalter |
| 7 (s4 fehlt) | Start nach 71 s; alte Daten gleich, neue geschrieben und gleich |
| 6 (s2, s5 fehlen) | Start nach 73 s; Daten mit vollständiger Reserve gleich, neue geschrieben und gleich; Ausnahme siehe Restrisiken |
| 6, dann s2 und s5 im Betrieb zurück | nach 40 s eingehängt, derselbe RustFS-Prozess, alle Daten gleich, Teile auf s2 und s5 nachgebaut |
| 5 (s1, s2, s5 fehlen) | kein Start, keine Platzhalter; nach Rückkehr von s1 Start mit sechs Platten, alle Daten gleich |

- Eingerichteter Rechner nach einem Kaltstart mit sechs Platten (s1, s4 fehlen): Sicherung abgeschlossen. Die Wiederherstellung brachte alle Dateien gleich zurück (622 Vergleichszeilen: Inhalt, Rechte, Zeiten, Links). Ihr Auftrag blieb auf „Abgleich erforderlich“, weil die Dateien einem anderen Benutzer als dem Dienst gehören; diese bekannte Grenze hat nichts mit den Platten zu tun ([Rechner einrichten](2026-12-27-computer-setup.md)).
- Bei sechs Platten zusätzlich die Systemplatte ohne Einhängungen betrachtet: alle acht Slotverzeichnisse leer. Schreibversuch als root auf den Platzhalter: verweigert. Keine SELinux-Ablehnung.
