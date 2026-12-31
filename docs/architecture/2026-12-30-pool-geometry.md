# Pools ab drei Platten in frei wählbarer Aufteilung (#33, #17)

## Kontext und Status

- 30. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: **vorläufig entschieden**, umgesetzt: Speicherlogik, Pool-Helfer und Poolseite.
- Auftrag von Justus vom 30. Dezember 2026: Pools ab drei Platten in allen sinnvollen Größen und Schutzstufen, ohne willkürliche Obergrenze. Einbau nach 0.9.1 und vor v1.
- Problem: Acht Platten, sechs nötige Platten und `EC:2` stehen fest im Programm und in `rustfs.service`.
- REQ-STOR-001, REQ-STOR-002, REQ-STOR-003; SEC-020.
- Betroffen: `internal/storageprov`, `urbackupos-storage`, `rustfs.service`, `urbackupos-pool-open.service`, `urbackupos-pool.service`, `cmd/urbackupos-pool`, Poolseite und Speicheranzeige in `internal/server`, Schlüsselnamen in `internal/configbackup`.

## Vorgaben der Speicher-Engine

- Eine Gruppe (Erasure Set) hat höchstens 16 Platten. Mehr Platten bilden mehrere gleich breite Gruppen. Geht die Zahl nicht auf, startet RustFS nicht.
- Jedes Objekt liegt in genau einer Gruppe. **Ausfälle zählen deshalb je Gruppe, nie für den ganzen Pool.**
- Die Gruppen entstehen in der Reihenfolge der Pfade: `s0` bis `s(B-1)` ist Gruppe 1, die nächsten B Plätze Gruppe 2.
- Breite und Parität liegen nach dem ersten Start fest.
- Lesen und Schreiben brauchen je Gruppe Breite minus Parität. Ist die Parität genau die Hälfte, braucht die Engine zum Schreiben und zum Starten eine Platte mehr.

## Optionen und Entscheidung

1. Feste Liste geprüfter Größen (etwa 4, 8, 12, 16). Einfach, aber wieder willkürlich. Verworfen.
2. Breite und Parität der Engine überlassen. Ihr Standard wäre bei acht Platten `EC:4`, und die Wahl stünde nirgends nachprüfbar. Verworfen.
3. **Aufteilung mit dem Pool speichern** und alles andere daraus ableiten (gewählt).

### Datenmodell

| Angabe | Bedeutung | Grenzen |
| --- | --- | --- |
| `width` | Platten je Gruppe | 3 bis 16 |
| `parity` | Platten je Gruppe, die ohne Datenverlust ausfallen dürfen | 1 bis zur Hälfte der Breite |
| `groups` | Anzahl der Gruppen | mindestens 1 |
| `reserve` | Seriennummern der Reserveplatten | außerhalb der Gruppen |

Eine Reserveplatte wird nur vermerkt. Sie bekommt keinen Platz, wird nicht beschrieben und springt nicht von selbst ein. Sie muss leer und mindestens so groß wie die kleinste Platte des Pools sein, sonst könnte sie keine ersetzen.

### Speicherung

- Der Achterpool mit `EC:2` ohne Reserve behält `urbackupos-pool-v1` **Byte für Byte**. Pools ohne Angabe gelten als acht breit mit `EC:2`. Nach einem Rückfall auf die vorige Version öffnet diese den Pool weiterhin.
- Jede andere Aufteilung steht in `urbackupos-pool-v2`. Eine ältere Version lehnt dieses Format ab, statt den Pool falsch zu starten.
- Anzahl und Namen der Plätze müssen zur Aufteilung passen. Unbekanntes Format, fehlende oder widersprüchliche Aufteilung: kein Platz wird geöffnet, die Engine bleibt aus, das Neuaufsetzen wird abgelehnt.
- Die öffentliche Platzliste folgt derselben Regel (`urbackupos-pool-slots-v1` und `-v2`).
- Das Rettungsbündel enthält die Aufteilung (Format 2, beim Achterpool unverändert Format 1). `bundle-extract` schreibt aus einem vollständigen Bündel zusätzlich `pool.json`.
- Die Freigabe zum Anlegen deckt Platten, Aufteilung und Reserveplatten ab. Beim Achterpool bleibt ihr Prüfwert gleich.
- Neuaufsetzen übernimmt die gespeicherte Aufteilung und lässt Reserveplatten unberührt.
- Mit `crypttab`/`fstab` (Labor .173) geht nur der Achterpool, weil dort kein Platz für die Aufteilung ist.

### Auswahl: Gruppenbreite und EC-Level

Vorgabe von Justus (30. Dezember 2026): keine benannten Stufen, sondern das EC-Level selbst wählen und den nutzbaren Speicher sofort sehen. `storageprov.Levels` liefert zu den Größen der gewählten Platten alle Möglichkeiten; es gibt keine zweite Formel, auch nicht im Browser.

**Gruppenbreite.** Bis 16 Platten entsteht eine Gruppe. Darüber stehen Breiten von 8 bis 16 zur Wahl, die weniger als acht Platten übrig lassen. Ergeben mehrere Breiten gleich viele Gruppen, bleibt nur die größte. Automatisch gewählt wird die Breite mit den wenigsten übrigen Platten, bei Gleichstand die größere.

**EC-Level.** Angeboten wird jedes von `EC:1` bis zur Hälfte der Breite, mit nutzbarem Speicher, Anteil, Gruppen, Reserveplatten und dem Rest größerer Platten, der ungenutzt bleibt.

| Breite | Vorausgewählt |
| --- | --- |
| 3 | `EC:1` (nichts anderes möglich) |
| 4 bis 9 | `EC:2` |
| 10 bis 13 | `EC:3` |
| 14 bis 16 | `EC:4` |

| Platten | Automatische Aufteilung | Weitere Breiten |
| --- | --- | --- |
| 8 | 1 × 8 | – |
| 17 | 1 × 16, 1 Reserve | 8 |
| 24 | 2 × 12 | 8 |
| 60 | 4 × 15 | 12, 10, 8 |
| 120 | 8 × 15 | 13, 12, 10, 9, 8 |

- `EC:1` mit mehreren Gruppen ist wählbar, aber nie vorausgewählt und trägt eine Warnung.
- Eine Parität von genau der Hälfte trägt ebenfalls eine Warnung: Zum Schreiben und Starten braucht die Gruppe eine Platte mehr als zum Lesen.
- Übrige Platten werden Reserve. Bei gemischten Größen sind das die größten, damit jede von ihnen jede Platte des Pools ersetzen kann.

### Schritt in der Weboberfläche

Solange es keinen Pool gibt, zeigt die Poolseite Platten, EC-Level, nutzbaren Speicher und den Plan. Die Auswahl liest und plant nur. Unter dem Plan steht das Anlegen mit Bestätigungswort. Ändert sich die Auswahl, verschwinden Plan und Anlegen.

Für die sofortige Anzeige fragt das Skript `POST /admin/storage/pool/layout`. Die Adresse liefert nur den Teil mit den Zahlen und ist keine eigene Seite. `connect-src 'self'` gilt seit den [mitlaufenden Seiten](2026-12-30-live-view-pool-progress.md) überall. Verworfen: die Formel im Browser (zweite Berechnung neben Go). Fremde Ziele bleiben ausgeschlossen, die Antwort ist serverseitig maskiertes HTML, und die Anfrage durchläuft dieselbe Rechte-, Sitzungs- und CSRF-Prüfung wie ein Formular. Jede Anfrage liest die Plattenliste einmal mit `lsblk`.

### Anlegen und Neuaufsetzen

- Das Formular schickt Seriennummern, Gruppenbreite und EC-Level. Der Server plant neu und verlangt denselben Prüfwert; er deckt Platten, Plätze, Breite, Parität, Gruppen und Reserve ab. Die Plätze folgen der Reihenfolge der Platten im System, nicht der im Formular.
- Der Auftrag an den Helfer nennt `layout` und `reserve`. Beim Achterpool mit `EC:2` fehlen beide, der Auftrag bleibt wie bisher. Der Helfer nimmt nur Aufträge, bei denen die Zahl der Plätze zur Aufteilung passt, plant selbst noch einmal und vergleicht den Prüfwert.
- Neuaufsetzen nennt keine Aufteilung. Der Helfer liest sie aus der Pooldatei, der Prüfwert bindet sie. Lässt sich die öffentliche Platzliste nicht lesen, bietet die Seite kein Neuaufsetzen an.
- Der Helfer schreibt die Platzliste, **bevor** er das Ergebnis meldet. Sonst zeigte die Seite einen fertigen Pool kurz mit der alten Aufteilung.
- Zeit: Der Dienst darf 2 h laufen. Die Seite wertet 30 min ohne neue Meldung als Abbruch. Jede Platte bringt eine Meldung, und kein einzelner Befehl darf länger als 20 min dauern.

### Start und Zustand

- Die Engine startet, wenn **jede** Gruppe genug Platten hat und jeder leere Platz einen [geschützten Platzhalter](2026-12-27-pool-degraded-start.md) trägt. Eine einzige zu kleine Gruppe hält den ganzen Pool an, auch wenn insgesamt genug Platten da sind.
- `rustfs-run` liest Breite, Parität und Pfade aus `pool.json`. Geerbte Werte dieser Einstellungen werden verworfen, Verzeichnisse auf der Befehlszeile abgelehnt.
- Für die Anzeige zählt die Gruppe mit der kleinsten Reserve: vollständig, eingeschränkt, keine Reserve, gestoppt. Bei mehreren Gruppen zeigt die Poolseite je Gruppe die Platten und den freien Platz, danach die Reserveplatten.

### Kapazität

Nutzbar ist: kleinste Platte des Pools × (Breite − Parität) × Gruppen. Die Engine verteilt Objekte gleichmäßig, deshalb bremst die kleinste Platte auch die anderen Gruppen. Dateisystem und Verwaltungsdaten gehen noch ab. Der freie Platz folgt ebenso der Platte mit dem wenigsten freien Platz.

### Grenzen

| Stelle | Vorher | Jetzt |
| --- | --- | --- |
| Platznamen | `s0` bis `s99` | `s0` bis `s1023` |
| Platten je Pool im Programm | 8 (Plan 32, Pooldatei 64) | 1024, nur als Schutz vor übergroßen Eingaben |
| Pooldatei und Platzliste | 16 KiB | 512 KiB |
| Rettungsbündel | 256 MiB, rund 15 Platten | 17 MiB je Platte, fortlaufend geschrieben |
| Konfigurationssicherung | 256 MiB je Datei, 1 GiB gesamt | Rettungsbündel 5 GiB, 6 GiB gesamt |
| Wartezeit beim Öffnen | 15 min | 2 h |
| Auftrag an den Pool-Helfer | 4 KiB, acht Platten | 128 KiB, Platten nach Aufteilung |
| Laufzeit des Pool-Helfers | 30 min | 2 h |
| Plätze in der Speicheranzeige | 25 | 1024 |

### Schlüsselverfahren neuer Platten

Technisch von Claude entschieden, **von Justus noch nicht freigegeben**. Gilt für jede neu formatierte Platte: beim Anlegen, Neuaufsetzen und Ersetzen. Bestehende Platten bleiben unverändert.

Jeder Schlüssel besteht aus 64 Bytes aus `crypto/rand`. Ein langsames Verfahren wie Argon2 schützt erratbare Passwörter; bei 512 zufälligen Bits bringt es nichts. Neu ist deshalb PBKDF2 mit fest 1000 Durchläufen, dem Mindestwert von `cryptsetup`, und ein Schlüsselbereich von 4 statt 16 MiB. Verschlüsselung der Daten und Datenbeginn bei 16 MiB bleiben gleich.

Gemessen auf dieser VM an Loop-Dateien (cryptsetup 2.8.6 mit Bibliothek 2.8.1):

| | Vorher | Neu |
| --- | --- | --- |
| Formatieren | 5,9 bis 8,3 s | 0,08 s |
| Öffnen | 1,9 bis 2,2 s | 0,05 s |
| Kopf je Platte im Rettungsbündel | 16 MiB | 4,03 MiB |
| 120 Platten, hochgerechnet: Öffnen | rund 4 min (im Labor mit Appliance und 2 vCPU bis 12 min) | 6 s, dazu das Einhängen |
| 120 Platten, hochgerechnet: Rettungsbündel | 1,9 GiB | 484 MiB |

- 1 MiB lässt nur vier und 2 MiB acht Schlüsselplätze, beides mit Warnung von `cryptsetup`. Mit 4 MiB gibt es keine Warnung und mehr als acht Plätze.
- Die Rotation erkennt am benutzten Schlüsselplatz, welches Verfahren die Platte hat, und bleibt dabei. Lässt es sich nicht feststellen, ändert sie nichts.
- Neuverschlüsselung im laufenden Betrieb (`cryptsetup reencrypt`) lief mit 4 MiB durch, die Daten waren danach gleich und das Verfahren blieb PBKDF2.
- Wird später ein Passwort als weiterer Schlüssel eingeführt, muss dieser Platz Argon2 verwenden.

### Konfigurationssicherung

Die Grenze von 256 MiB je Datei wäre mit dem neuen Kopf ab etwa 63 Platten gerissen, mit dem alten ab 16. Für das Rettungsbündel gilt jetzt eine eigene Grenze von 5 GiB, insgesamt 6 GiB. Das reicht für 1024 Platten. Beim Hochladen begrenzt weiterhin der freie Platz. Kopien in den Pool enthalten das Bündel nicht. Eine ältere Version lehnt größere Dateien ab.

### Spätere Erweiterung

- Nur um ganze Gruppen gleicher Breite und mit gleicher Parität (REQ-STOR-003). Wer 15 breit anlegt, erweitert in Schritten von 15 Platten.
- RustFS nimmt neue Gruppen als weiteren Pool auf der Befehlszeile an. Dafür verlangt es in **allen** Angaben die Schreibweise mit Bereichen (`s{0...7}`). Ob ein mit Einzelpfaden angelegter Pool damit unverändert weiterläuft, ist vor dem Bau der Erweiterung zu prüfen.
- Ein späteres Format der Pooldatei muss die erste Aufteilung und jede Erweiterung getrennt festhalten.

## Geänderte festgeschriebene Regeln

- `AGENTS.md`: Statt „höchstens zwei fehlende Platten“ gilt die Grenze der gespeicherten Aufteilung je Gruppe. Beim Achterpool sind das weiterhin zwei.
- REQ-STOR-001 verlangt, zwei beliebige Ausfälle zu überstehen. Mit `EC:1` übersteht eine Gruppe nur einen. Drei Platten lassen nichts anderes zu, sonst ist `EC:1` wählbar, aber nie vorausgewählt. Die Oberfläche nennt je EC-Level die erlaubten Ausfälle und warnt bei `EC:1` mit mehreren Gruppen.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Backupdaten, Schlüssel der Platten, Systemplatte, Verfügbarkeit des Speichers.
2. Vertrauensgrenzen: unverändert. Nur root schreibt die Pooldatei. Der Serverbenutzer kann eine Aufteilung vorschlagen, der Helfer prüft sie und die Freigabe selbst.
3. Angreifer und Fehler: Veränderte Pooldatei (nur root) → Widerspruch blockiert. Geändert, aber in sich stimmig: Eine andere Breite lehnt RustFS anhand der Kennungen auf den Platten ab. Eine andere Parität fiele nicht auf und gälte für neue Objekte. Vertauschte Reihenfolge der Plätze ist ausgeschlossen, weil sie aus den Namen folgt.
4. Rechte und Secrets: keine neuen. Das schnelle Schlüsselverfahren stützt sich allein auf die Zufälligkeit der 64 Bytes; wer einen Plattenkopf hat, müsste 512 Bits raten. Die Platzliste nennt zusätzlich Aufteilung und Seriennummern der Reserveplatten.
5. Datenerhalt: Der Startpfad formatiert, schließt und löscht nichts. Anlegen überschreibt nie alte Daten. Reserveplatten werden nicht beschrieben.
6. Wiederherstellung: Das Rettungsbündel nennt die Aufteilung und liefert die Pooldatei zurück. Damit ist ein Teil der offenen Lücke aus der [Pooldatei](2026-12-20-pool-file-ab.md) geschlossen; das Zurückspielen bleibt Handarbeit.
7. Gegenmaßnahmen und Alternativen: siehe Optionen.
8. Restrisiken:
   - Je mehr Gruppen, desto wahrscheinlicher trifft es irgendwann eine zu oft. Fällt eine Gruppe aus, sind die Objekte dieser Gruppe verloren und damit praktisch alle Sicherungen betroffen.
   - Plätze werden nicht nach Gehäuse oder Controller verteilt. Ein Ausfall eines Controllers kann eine ganze Gruppe treffen.
   - Der Ersatz einer Platte schreibt die Pooldatei noch nicht neu. Reserveplatten helfen erst, wenn dieser Schritt gebaut ist.
   - Fehlt die Platzliste, nimmt die Anzeige den Achterpool an. Ein kleinerer Pool erschiene dann fälschlich als gestoppt.
   - Keine Betriebsfreigabe.

## Nachweis und Freigabe

- `internal/storageprov/layout_test.go`: Breiten und EC-Level für 3 bis 1024 Platten, gemischte Größen; Anlegen, Pooldatei, Rettungsbündel, Neuaufsetzen und Start für 3, 4, 8, 12, 17, 24, 60 und 120 Platten mit jedem EC-Level; Ausfälle bis zur Grenze in allen Gruppen, in einer Gruppe und eine Platte darüber; unveränderte Pooldatei des Achterpools; widersprüchliche Aufteilungen; Freigabe an Aufteilung und Reserve gebunden.
- `internal/server/browser_pool_shape_test.go`: Übergabe an den Helfer für 3, 4, 8, 17, 24 und 120 Platten, andere Breite oder anderes EC-Level mit fremdem Prüfwert abgelehnt, Anzeige, Reserve und Neuaufsetzen für Pools mit 3 und 2 × 12 Platten, Speicheranzeige mit 120 Platten. `cmd/urbackupos-pool/main_test.go`: Aufteilung passt nicht zu den Platten, Neuaufsetzen mit Aufteilung.
- `internal/server/browser_pool_layout_test.go`: Zahlen je EC-Level, Plan, gemischte Größen, nicht freie Platten, Rechte, 1024 Seriennummern mit je 64 Zeichen. `tools/browser-pool-layout-check.cjs` (Chromium, erfundene Platten): 3, 8, 24 und 120 Platten breit und schmal, Tastatur, Suche, Fehlerfall, Englisch, ohne JavaScript, automatische WCAG-Prüfung.
- `cmd/urbackupos-storage/main_test.go`: Werte aus der Pooldatei statt geerbter Werte, unbekannte Aufteilung und Verzeichnisse auf der Befehlszeile verweigern den Start.
- Echte Engine (RustFS 1.0.7, eigener Debug-Build mit AP36, Testordner statt Platten, Prüfung auf getrennte Laufwerke dafür ausgeschaltet), gestartet mit den Werten und Pfaden aus `Layout`: mit dem vorausgewählten EC-Level für 3, 4, 8, 17, 24, 60 und 120 Platten. Die Engine meldete jedes Mal die erwartete Zahl der Gruppen, Breite und Parität. Danach Neustart mit so vielen nicht beschreibbaren Ordnern in Gruppe 1, wie die Startregel zulässt: vorhandene 3 MB waren gleich lesbar, Schreiben gelang. Das prüft nicht `rustfs-run`, Platzhalter oder LUKS.
- `internal/storageprov/luks_test.go` mit echtem `cryptsetup` an einer Datei: Formatieren, Rotieren, Rettungsbündel, Kopf gelöscht und aus dem Bündel zurückgespielt, danach geöffnet. Ohne `cryptsetup` wird er übersprungen, `UBOS_CRYPTSETUP` nennt sonst das Programm.
- `internal/configbackup`: Sichern und Zurücklesen mit einem Rettungsbündel von 485 MiB (120 Platten), rund 4 s.
- qemu mit fertigem Testimage dieses Stands (RustFS 1.0.7, SELinux erzwungen, virtuelle Platten mit je 4 GB, bei 17 Platten eine mit 5 GB), alles über die Weboberfläche. Je Lauf: Anlegen, Neustart, zulässige Ausfälle, einer zu viel, Rückkehr aller Platten. Nach jedem Start mit laufendem Speicher wurden alle früheren Dateien bytegenau verglichen und zwölf neue geschrieben.

  | Platten | Aufteilung | Zulässige Ausfälle geprüft | Speicher bleibt aus bei |
  |---|---|---|---|
  | 3 | 1 × 3, EC:1 | 1 | 2 |
  | 4 | 1 × 4, EC:2, dazu Neuaufsetzen | 1 | 2 |
  | 8 | 1 × 8, EC:2 | 2 | 3 |
  | 8 | 1 × 8, EC:3 | 3 | 4 |
  | 17 | 1 × 16, EC:4, eine Platte Reserve | 4 | 5 |
  | 24 | 2 × 12, EC:3, dazu Neuaufsetzen | 3 je Gruppe, 6 zusammen | 4 in einer Gruppe, 1 in der anderen |

  Alle bestanden. 3 und 4 Platten liefen vor dem Einarbeiten von 0.9.2, 8 mit EC:2 davor und danach, die übrigen danach. Gegenprobe mit 0.9.1 und festem Achterpool: gleiches Ergebnis. Anlegen bis „Pool ist bereit“ dauerte 34 bis 43 s.
- RustFS antwortet nach dem Start des Dienstes zuerst mit 503. Bis zur ersten richtigen Antwort vergingen je nach Last der Test-VM 1,5 bis 14 s. „active“ bei systemd heißt also noch nicht bereit. Ein früher Lauf, der in dieser Zeit las, meldete 36 unlesbare Dateien; dieselben Platten lieferten danach alle 36 bytegenau.
- „Pool ist bereit“ kam beim Anlegen in jedem gemessenen Lauf mit dem Stand 0.9.2 erst nach dem ersten erfolgreichen Schreiben und Zurücklesen mit Anmeldung. Nach einem Neustart fragt die Poolseite den Speicher nicht und kann einige Sekunden zu früh „bereit“ zeigen.
- Acht Platten mit EC:2, zwei davon gut sieben Minuten lang fehlend: 29 Runden Lesen und Schreiben ohne Fehler, mit 0.9.1 waren es 28. RustFS 1.0.7 meldet in dieser Zeit auf beiden Ständen, dass es `pool.bin` nicht reparieren kann, und sperrt Änderungen daran. Nach der Rückkehr kommt die Meldung nicht wieder. Dasselbe bei jeder anderen geprüften Größe ab acht Platten, wenn alle zulässigen Platten fehlen.
- Offen: echte Platten, Heilung nach Plattentausch bei mehreren Gruppen, gemessene Zeiten bei mehr als 24 Platten, voller Testlauf auf dem Stand nach 0.9.3, RustFS 1.1.0 aus dem eigenen Bau.
