# Update-Kanäle stable und dev (#33, #54)

## Kontext und Status

- 31. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden, bis der Lauf auf dem Runner nachgewiesen ist.
- REQ-OPS-001, REQ-OPS-002, REQ-SELF-001; SEC-018, SEC-019, SEC-023.
- Auftrag von Justus: zwei Arten von Releases und ein schneller Weg, die Dev-VM zu aktualisieren. Er hat außerdem entschieden, dass beide denselben Schlüssel haben.
- Baut auf [Updates über zwei Systemslots](2026-12-27-system-updates.md) auf. Bisher gab es eine Wurzel, und jede ältere Version wurde abgelehnt.

## Entscheidung

### Namen und Nummern

| | stable | dev |
| --- | --- | --- |
| Name | `0.9.4` | `0.9.4-dev.4` (vierter Stand auf dem Weg zu 0.9.4) |
| Nummer | 40000 | 30004 |
| Tag | `v0.9.4` | `appliance-0.9.4-dev.4`, immer Vorabversion |

- **0.9.2 hat die Nummer 20000, 0.9.3 die Nummer 30000**, jede weitere stabile Version 10000 mehr. Dev-Stände liegen in der Lücke darunter. So gilt immer: installierte stabile Version < Dev-Stände < nächste stabile Version. 0.9.1 (Nummer 2) nimmt 20000 an.
- Name und Nummer müssen denselben Kanal und dieselbe laufende Nummer nennen, sonst ist die Beschreibung ungültig. Ein eigenes Feld für den Kanal gibt es nicht: 0.9.1 lehnt unbekannte Felder ab.
- Ein Tag `v0.9.4-dev.4` hätte den Freigabe-Workflow gestartet (`v[0-9]*`), `dev-…` hätte das Aufräumen der alten Entwicklungsreleases getroffen. `appliance-…` tut beides nicht; ein Test hält das fest.
- `deploy/appliance/release.json` nennt die **nächste** stabile Version. Nach jeder Veröffentlichung wird sie erhöht; vorher verweigert der Dev-Workflow den Bau.
- Ein Dev-Stand bekommt seine Nummer aus einer eigenen Datei (`urbackupos-sysrelease number`). Der Quellstand bleibt unverändert, der Commit gilt nicht als „modified“.

### Schlüssel

- **Beide Kanäle haben denselben Freigabeschlüssel und dieselbe Wurzel.** Justus hat das am 31. Dezember 2026 entschieden: „Nimm einfach den Schlüssel fur releases ich will nicht 2 unterschiedliche haben“. Ein eigener Dev-Schlüssel war vorher vorgesehen und ist vollständig entfernt.
- Die Signatur sagt also nur, dass ein Paket aus unserem Bau kommt. Welcher Kanal es ist, sagt allein die signierte Beschreibung mit Name und Nummer.
- Der root-Helfer nimmt einen Dev-Stand nur, wenn der Dev-Kanal gewählt ist. Das gilt für gesuchte wie für von Hand hochgeladene Pakete, beim Prüfen, Vorbereiten und Starten.
- `urbackupos-sysrelease sign` und `verify` verlangen für Dev-Stände `--dev` und nehmen damit nichts anderes. Der Dev-Workflow unterschreibt so nicht versehentlich eine stabile Version und der Freigabe-Workflow keinen Dev-Stand. Gegen jemanden, der den Workflow ändert, hilft das nicht.
- 0.9.1 und 0.9.2 kennen keine Kanäle, vertrauen aber demselben Schlüssel. Sie lehnen Dev-Stände ab, weil ihnen der Name `…-dev.N` ungültig ist. Das Namensmuster darf sich deshalb nicht ändern; ein Test hält es fest.
- Secrets bleiben `UBOS_RELEASE_KEY` und `UBOS_RELEASE_KEY_PASSWORD`. Es kommt keines dazu.

### Wahl des Kanals

- Die Wahl liegt root-eigen unter `/srv/ubos/system/update/channel.json`. Unlesbar oder nicht vorhanden heißt stable. Der Server bekommt eine Kopie zum Anzeigen und Suchen; sie entscheidet nichts.
- Umschalten verlangt Administratorrechte und den zweiten Faktor und steht mit Ergebnis im Audit. Während eines Wechsels lehnt der Helfer ab.
- Auf der Seite „Updates“ stehen Kanal und Selbstlauf in eigenen Formularen.
- Ein vorbereiteter Dev-Stand startet nicht mehr, wenn der Kanal inzwischen verlassen wurde.

### Suchen und von selbst einspielen

- Geräte im Kanal stable sehen nur stabile Versionen. Geräte im Dev-Kanal sehen beide und nehmen die höchste, suchen alle 3 Minuten und warten nach Fehlern höchstens 15 Minuten.
- Schalter „von selbst einspielen“: Vorgabe aus, wirkt nur im Dev-Kanal, verlangt den zweiten Faktor. Danach prüft, vorbereitet und startet das Gerät jede gefundene Version, auch die nächste stabile. Laufende Aufträge werden wie bei „Jetzt starten“ zu Ende geführt. Gesundheitsprüfung und Rückfall gelten unverändert.
- Jede Version bekommt genau einen Versuch. Zurückgefallene, abgebrochene und nicht rechtzeitig gestartete kommen nicht von selbst wieder. Nur wenn eine andere Systemaufgabe im Weg war, folgt nach 15 Minuten ein neuer Versuch.
- Pakete, die ein Mensch hochgeladen oder vorbereitet hat, fasst der Selbstlauf nicht an.
- Im Audit steht der Akteur `update-auto`.

### Rückweg zu stable

1. **Vorwärts:** Kanal stable wählen. Das Gerät behält den Dev-Stand, bis die nächste stabile Version erscheint.
2. **Zurück:** Im Kanal stable darf ein Gerät mit Dev-Stand auch auf genau die stabile Version zurück, nach der sein Stand kam (0.9.4-dev.4 → 0.9.3). Das ist die einzige Ausnahme von „nie älter“.
3. Hat der Dev-Stand ein neueres Datenbankschema, ist der Rückweg gesperrt. Die Seite sagt: „Diese Version kann die vorhandenen Verwaltungsdaten nicht lesen.“ Es bleibt der Weg vorwärts.

### Bau und Veröffentlichung

- Eigener Workflow `appliance-dev.yml`, nur von Hand oder über die API für einen Branch. Bauen, unterschreiben und veröffentlichen bleiben getrennte Jobs; nur der zweite sieht den Freigabeschlüssel, und nur in seinem letzten Schritt. Dieser Job holt den Quellstand, baut das Werkzeug, vergleicht die Prüfsumme und unterschreibt. Aus dem gebauten Slot führt er nichts aus. Geprüft und geteilt wird im dritten Job.
- Er startet nie durch einen Push oder Pull Request. Claude startet einen Lauf nur mit Freigabe von Justus.
- Eine Beschränkung auf Commits aus `main` gibt es bewusst nicht. Sie schützte nicht: Wer pushen darf, kann den Workflow auf seinem Branch ändern. Und sie verhinderte den Zweck, Stände vor dem Merge zu testen.
- Die Jobs laufen auf demselben Rechner unter demselben Benutzer. Sie übergeben ihre Dateien auf dessen Platte, gebunden durch SHA-256. Der Umweg über Artefakte schützte dort nichts und kostete zweimal Hoch- und Herunterladen.
- Bauteile und das letzte vollständige Paket bleiben auf dem Runner. Jeder Bau prüft die Bauteile erneut gegen die Angaben im Commit, das Paket gegen seine Signatur.
- Das Verzeichnis der Bauteile hängt an der Lockdatei. Ein neuer Paketsatz wird neu geholt, der alte vorher gelöscht (`scripts/image/dev-inputs.sh`). Ohne Lockdatei unter dem erwarteten Namen bricht der Lauf ab.
- Das kleine Paket erscheint zuerst. Das vollständige kommt danach in dieselbe Veröffentlichung, seine Liste zuletzt.
- Ein Dev-Stand darf auf stable oder dev aufbauen, eine stabile Version nie auf einem Dev-Stand. Das prüfen Werkzeug und signierte Beschreibung.
- Fünf Dev-Stände bleiben, ältere löscht der Workflow samt Tag. Gelöscht wird nur, was Vorabversion ist und genau so heißt.
- `scripts/dev-release.sh` startet den Workflow für den aktuellen Branch und wartet auf Veröffentlichung und Dev-VM.

### Zeiten

Gemessen am Freigabelauf von 0.9.1 (30. Dezember 2026, 32 Minuten); die rechte Spalte ist geschätzt und noch nicht nachgewiesen.

| Schritt | stable | dev, erwartet |
| --- | --- | --- |
| Bauteile holen | 3:47 | 0 ab dem zweiten Lauf |
| Bauen | 3:51 | rund 4 |
| Artefakte (viermal) | 9:28 | wenige Sekunden |
| Unterschreiben und prüfen | 0:07 | unter 1 mit Jobstart |
| Hochladen und zurücklesen | 4:49 (632 MB) | rund 1:15 für ein kleines Paket mit 163 MB |
| Warten auf den Runner | rund 9 | hängt von anderen Läufen ab |

Dazu kommen auf dem Gerät Suche (bis 3:30), Laden, Prüfen (15 s), Schreiben (90 s) und Neustart mit Probe. Realistisches Ziel: 10 bis 15 Minuten vom Befehl bis zur laufenden Version, wenn der Runner frei ist.

### Lesen, ob die Dev-VM läuft

Ohne Anmeldung zeigt das Gerät seine Version nicht, und das bleibt so. `/api/v1/status` nennt den Commit schon heute, aber nur mit Clientzertifikat. Das Skript nutzt es, wenn ein nur lesender Zugang hinterlegt ist, und sagt sonst, dass es nicht nachsehen konnte.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Integrität aller Geräte, der Freigabeschlüssel, Zustandsdatenbank. Gesicherte Daten sind nicht betroffen.
2. **Vertrauensgrenzen:** unverändert Quelle → Server → Helfer. Neu ist die Grenze zwischen den Kanälen; sie prüft allein der Helfer.
3. **Angreifer und Fehler:**

| Gefahr | Schutz |
| --- | --- |
| Freigabeschlüssel gestohlen | **Die Kanäle schützen davor nicht:** Er gilt für alle Geräte. Es bleibt der Ersatz über den Hauptschlüssel, der nicht in Gitea liegt |
| Echter Dev-Stand von Hand auf ein Stable-Gerät geladen | Der Helfer lehnt ihn trotz gültiger Signatur ab; 0.9.1 und 0.9.2 auch |
| Server fälscht den angezeigten Kanal | Der Helfer liest nur seine eigene Datei |
| Dev-Stand als stabile Version veröffentlicht oder umgekehrt | Tag, Vorabkennzeichen, Name und Nummer müssen zusammenpassen; das Werkzeug unterschreibt je Workflow nur einen Kanal |
| Absichtliche Rückstufung auf eine alte Lücke | Nur von einem Dev-Stand, nur im Kanal stable, nur auf die eine stabile Version davor |
| Kranker Dev-Stand in Schleife | ein Versuch je Version, gespeichert vor dem Start |

4. **Rechte und Secrets:** keine neuen Rechte auf dem Gerät. Kein weiteres Secret, aber ein zweiter Workflow benutzt das vorhandene.
5. **Datenerhalt:** Zustand wird wie bisher vor jedem Wechsel gesichert. Ein älteres Schema wird nie überschrieben.
6. **Wiederherstellung:** unverändert.
7. **Verworfen:** ein zweiter Schlüssel nur für Dev-Stände. Ein gestohlener Dev-Schlüssel hätte stabile Geräte nicht gefährdet; Justus wollte aber nicht zwei Schlüssel verwalten; Kanal als Einstellung des Servers (ein übernommener Server entschiede); Version ohne Anmeldung anzeigen.
8. **Restrisiken:**
   - Ein vollständig übernommener Server kann den Kanal umschalten, denn den zweiten Faktor prüft er selbst. Für fremden Code braucht der Angreifer zusätzlich den Freigabeschlüssel. Echte, noch nicht freigegebene Stände könnte er so aber einspielen.
   - **Der echte Freigabeschlüssel wird bei jedem Dev-Bau eines Branches benutzt**, also viel öfter als bisher und mit Code, der noch nicht in `main` ist. Ein Fehler oder Angriff dort trifft alle Geräte, auch die im Kanal stable.
   - Wer Branches pushen darf, kam schon vorher an diesen Schlüssel ([Restrisiko](2026-12-27-system-updates.md)). Das bleibt so.
   - Dev-Geräte führen Code aus, den niemand freigegeben hat. Deshalb gehören dort keine einzigen Kopien wichtiger Daten hin.
   - Ein Dev-Stand kann Dateien außerhalb der Datenbank ändern, die eine ältere stabile Version nicht liest. Dann scheitert deren Probe, und das Gerät kehrt zum Dev-Stand zurück.

## Nachweis und Freigabe

- Go-Tests: Name gegen Nummer, Reihenfolge, beide Rückwege; fremder Schlüssel; gültig unterschriebener Dev-Stand auf stabilem Gerät, geprüft und vorbereitet; gefälschte Kopie des Kanals; Wahl während eines Wechsels; Verlassen nach dem Vorbereiten; älteres Schema; stabile Version nie auf Dev-Stand; Suche je Kanal; Selbstlauf mit laufendem Auftrag, Rückfall und zweitem Versuch; Veröffentlichen, Ergänzen, Aufräumen; Trennung der Workflows.
- 31. Dezember 2026: Paket 0.9.2 mit Nummer 20000 und Testschlüssel vom unveränderten Werkzeug aus `v0.9.1` geprüft und angenommen; ein Dev-Stand wurde dort abgelehnt.
- 31. Dezember 2026, nach dem Umbau auf einen Schlüssel: Ein stabiles Paket und ein Dev-Stand, beide mit demselben Testschlüssel unterschrieben, gegen den unveränderten Quellstand von `v0.9.1` und `v0.9.2`. Werkzeug und root-Helfer nahmen dort das stabile Paket an und lehnten den Dev-Stand beim Prüfen und Vorbereiten ab („beschädigt oder unvollständig“). Tests der betroffenen Pakete, `go vet` und Browserprobe bestanden.
- 31. Dezember 2026, Sammelstand für 0.9.3 (`396c8fc`, enthält den Umbau): voller Testlauf bestanden. qemu mit **einem** Testschlüssel, Gerät ohne Pool und Aufträge, gebaut mit `build-image.sh`:

| Schritt | Ergebnis |
| --- | --- |
| 0.9.2, Dev-Stand veröffentlicht und hochgeladen | Suche bietet nur 0.9.3 an; hochgeladen: „Die Datei ist kein vollständiges Updatepaket.“ |
| 0.9.2 → 0.9.3 | kleines Paket, erfolgreich |
| 0.9.3 im Kanal stable, Dev-Stand mit gültiger Signatur | Suche: „Keine neuere Version“; kleines und vollständiges Paket hochgeladen: „Diese Version gehört nicht zum gewählten Kanal.“ |
| 0.9.3 → 0.9.4-dev.1, Dev-Kanal gewählt | kleines Paket, 2:09 Minuten vom Fund bis zur Bestätigung |
| 0.9.4-dev.1 → 0.9.4-dev.2, von selbst | kleines Paket, 5:03 Minuten ab Veröffentlichung, davon 2:46 bis zur nächsten Suche |
| 0.9.4-dev.2 → 0.9.3, Kanal stable gewählt | vollständiges Paket, 2:10 Minuten von der Wahl bis zur Bestätigung |

- Kranker Stand, Schemasperre und nächste stabile Version wurden mit einem Schlüssel nicht wiederholt; der Umbau hat ihre Logik nicht geändert. Der frühere Testlauf und die qemu-Probe darunter stammen aus der Zeit **vor** dem Umbau, noch mit zwei Schlüsseln.
- Dabei aufgefallen, nur Anzeige: Das Audit nennt einen Dev-Stand `0.9.4.dev.1` statt `0.9.4-dev.1`.
- 31. Dezember 2026: Bedienung auf der Seite „Updates“ mit Go-Tests (auch mit falschem Code) und Browserprobe `tools/browser-update-check.cjs` mit nachgebildetem Helfer: Kanalwechsel ohne Neuladen, axe, 1440/360 Pixel, hell/dunkel, vier Paletten.
- 31. Dezember 2026, voller Testlauf auf der Build-VM, Commit `3c48bf3`: alle Teile von `make ci-local` bestanden, 12 Minuten. `internal/server` und `internal/state` liefen mit Race-Prüfung in je zwei Teilen, weil sie am Stück das Zeitlimit überschreiten.
- 31. Dezember 2026, qemu mit Wegwerfschlüsseln, lokaler Quelle und eigenen Laborständen (ein Gerät ohne Pool und Aufträge, SELinux erzwingend). Gebaut mit `build-image.sh`, nicht im Container des Workflows. Bei den ersten vier Schritten liefen nebenher Imagebauten:

| Schritt | Ergebnis |
| --- | --- |
| Stable-Gerät 0.9.3, Dev-Stand veröffentlicht | Suche: „Keine neuere Version“; hochgeladen: abgelehnt, „Die Signatur ist ungültig“ |
| 0.9.3 → 0.9.4-dev.1, von Hand | kleines Paket, 3:19 Minuten vom Fund bis zur Bestätigung |
| 0.9.4-dev.1 → 0.9.4-dev.2, von selbst | kleines Paket (175 MB), 3:54 Minuten von der Veröffentlichung bis zur Bestätigung |
| 0.9.4-dev.3, Server startet nicht | nach 4:19 Minuten von selbst zurück auf dev.2, bei zwei weiteren Suchen, eine davon nach einem Neustart des Geräts, nicht erneut eingespielt |
| 0.9.4-dev.2 → 0.9.3, Kanal stable gewählt | vollständiges Paket (636 MB), 3:00 Minuten von der Wahl bis zur Bestätigung |
| 0.9.3 → 0.9.4-dev.4 mit Schema 28, von selbst | 2:15 Minuten von der Wahl des Kanals bis zur Bestätigung |
| 0.9.4-dev.4 → 0.9.3 | abgelehnt, „Diese Version kann die vorhandenen Verwaltungsdaten nicht lesen.“; dev.4 lief weiter |
| 0.9.4-dev.4 → 0.9.4 im Kanal stable | vollständiges Paket, obwohl ein kleines für 0.9.3 dalag; 2:50 Minuten von der Suche bis zur Bestätigung |

- Bei der Probe aufgefallen und danach behoben, mit Go-Test: Nach dem Verlassen des Dev-Kanals bot die Seite einen vorbereiteten oder zurückgenommenen Dev-Stand noch an, obwohl der Helfer ihn ablehnt.
- **Offen:** Lauf auf dem Gitea-Runner samt Zeiten und Containerbau, Dev-Stand mit laufendem Pool und Aufträgen in qemu (bisher nur Go-Tests).
- **Migration:** 0.9.1 und 0.9.2 kennen keine Kanäle. 0.9.2 ist ohne sie erschienen, die Kanäle kommen mit 0.9.3. Ein Gerät braucht also zuerst die stabile Version 0.9.3; der erste Dev-Stand ist `0.9.4-dev.1` (Nummer 30001). Nach der Veröffentlichung von 0.9.3 wird `release.json` auf 0.9.4 mit 40000 gesetzt.
