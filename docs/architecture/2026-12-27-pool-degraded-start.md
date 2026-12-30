# AP19/AP36: Start der Speicher-Engine mit fehlenden Platten (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: **entschieden und umgesetzt**. Justus hat am 27. Dezember 2026 auf die Frage „Soll der Speicher auch mit sechs oder sieben Platten starten?“ „Ja, mit Warnung im Web“ gewählt. Der Start kommt deshalb erst zusammen mit der Warnung auf Übersicht und Speicherseite.
- Problem: Der Pool übersteht im Betrieb den Ausfall von zwei Platten. Startet die Appliance danach neu, bleibt `rustfs.service` aus, bis alle acht Slots eingehängt sind. Eine ausgefallene Platte legt so nach dem nächsten Stromausfall Sicherung und Wiederherstellung still.
- Betroffen: `storageprov.StartPool`/`CheckSlots`/`HostSlots` (neu), `urbackupos-storage pool-open`, `pool-ready` (neu) und `rustfs-run`, Units `rustfs.service` und `urbackupos-pool-open.service`.

## Warum die Bedingungen nicht einfach entfallen dürfen

Geprüft im Quelltext von RustFS 1.0.7 (gepatchter Stand AP36) und im Labor:

- Das Öffnen einer lokalen Platte schreibt zuerst eine Probe und legt die Verzeichnisse für die Belegung an. Erst danach liest es `format.json`. Ein leeres, nicht eingehängtes Slotverzeichnis bekäme also Daten auf der Systemplatte.
- Die Prüfung auf getrennte Laufwerke lehnt nur zwei Pfade auf demselben Gerät ab. Ein einzelnes leeres Verzeichnis auf der Systemplatte fällt nicht auf.
- Ein nicht vorhandenes Verzeichnis ist beim Start ein endgültiger Fehler. Geduldet wird nur „Zugriff verweigert“.

## Optionen und Entscheidung

1. Wie bisher nur mit acht Platten starten. Sicher, aber eine defekte Platte hält nach einem Neustart alles an.
2. Bedingungen streichen. Verworfen: schreibt auf die Systemplatte.
3. **Geschützter Platzhalter je fehlender Platte** (gewählt).

Ablauf von `pool-open`:

- Alle vorhandenen Platten öffnen wie bisher. Fehlt eine, bis zu 60 Sekunden lang erneut suchen.
- Danach bei höchstens zwei fehlenden Platten auf jeden leeren Platz ein leeres `tmpfs` einhängen: ein einziger Inode, keine Rechte, unveränderlich (`FS_IMMUTABLE_FL`). Dort kann auch root nichts anlegen.
- Prüfen, dass jeder der acht Plätze eine eingehängte Platte oder ein solcher Platzhalter ist, dann `rustfs.service` starten.
- Weiter alle 30 Sekunden nach der Platte suchen. Eine zurückgekehrte Platte wird **über** den Platzhalter gehängt. Der Platzhalter wird nie ausgehängt, das Verzeichnis der Systemplatte liegt also nie offen. RustFS übernimmt die Platte ohne Neustart und baut fehlende Teile nach.

Als fehlend gilt nur eine Platte, deren Datenträger nicht da ist. Fehlender Schlüssel, gescheitertes Entsperren oder Einhängen, doppelte oder anderswo geöffnete Platte: Der Pool startet weiterhin nicht.

Für die Warnung schreibt `pool-open` vor dem Öffnen der ersten Platte die öffentliche Platzliste `/run/urbackupos-pool/slots.json`: Platz, Seriennummer und Volume-UUID, keine Schlüssel und keine Pfade. Nur root kann sie schreiben, der Serverbenutzer liest sie. Nach dem Neuaufsetzen des Pools schreibt der Pool-Helfer sie neu. Scheitert das Schreiben, bleibt keine alte Liste liegen; der Start des Speichers hängt nicht davon ab.

`rustfs.service` prüft die Plätze zweimal selbst: als `ExecCondition` (`pool-ready`; der Dienst wird übersprungen, nicht als Fehler gemeldet) und unmittelbar vor `exec` in `rustfs-run`. Beide verlangen mindestens sechs verschiedene eingehängte Platten.

## Geänderte festgeschriebene Regeln

- `AGENTS.md`, Schutzregeln: „Fehlende Schlüssel, unklare Sperren, **fehlender Mount** oder unbekannter Jobzustand führen zu Blockierung/Abgleich, niemals zur stillen Abschwächung des Schutzes.“ Ausgenommen ist genau ein Fall: höchstens zwei fehlende Platten bei geschützten Plätzen und Warnung im Web. Ausdrücklich ergänzt: nie auf das Mountverzeichnis einer fehlenden Platte schreiben.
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
   - Die Warnung zeigt fehlende Platten. Ob eine zurückgekehrte Platte schon nachgezogen ist, zeigt sie nicht.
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
- Anzeige im selben Labor mit dem echten Serverdienst (Benutzer `urbackupos`, Sandbox der Unit, SELinux Enforcing), Kaltstart je Zeile, Übersicht und Speicherseite:

| Platten beim Start | Platzliste und Anzeige |
| --- | --- |
| 8 | „Alle Platten in Benutzung“, kein Hinweis auf der Übersicht |
| 7 (s4 fehlt) | „Eine Platte fehlt“, Platz s4 mit Seriennummer |
| 6 (s2, s5 fehlen) | „Keine Reserve mehr, ein weiterer Ausfall stoppt den Speicher“, Plätze s2 und s5 |
| 5 (s1, s2, s5 fehlen) | „Speicher gestoppt“, 5 von 8 Platten, Plätze s1, s2 und s5 |

- `/run/urbackupos-pool` gehört root (0755), `slots.json` ebenso (0644). Der Dienstbenutzer liest sie in der Sandbox des Servers, Schreiben wird abgelehnt. Keine SELinux-Ablehnung an Liste oder Platten.
- Erst dieser Lauf zeigte: `DevicePolicy=closed` der Server-Unit verbarg geöffnete Platten, die Seite nannte einen laufenden Speicher „gestoppt“. Behoben mit `DeviceAllow=block-device-mapper m` (#164). Gegenprobe in derselben Sandbox, als Dienstbenutzer und als root: `/dev/dm-0` lesen und zum Schreiben öffnen abgelehnt, auch über einen selbst angelegten Geräteknoten.

Die Pläne der Rechner überstehen eine geänderte Plattenreihenfolge seit [Verzeichnisse wiedererkennen](2026-12-27-directory-identity.md).

Geändert am 30. Dezember 2026: Größe, Parität und nötige Platten folgen der [gespeicherten Aufteilung](2026-12-30-pool-geometry.md); die Zahlen hier gelten für den Achterpool.
