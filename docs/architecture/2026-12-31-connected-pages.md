# Zusammenhang der Seiten (#33, #54)

## Kontext und Status

- 31. Dezember 2026, Claude im Auftrag von Justus. Status: vorläufig entschieden; Teil der v1-Oberfläche.
- Anlass: Nach dem Anlegen eines Pools war unklar, wie es weitergeht, und die Seiten wirkten nicht verbunden.
- Betroffen: REQ-UI-002; `internal/server`. Rechte, Formulare und Schutzregeln der Seite bleiben unverändert.

## Entscheidung

1. **Nächster Schritt**: Die Übersicht nennt den ersten offenen Schritt der Einrichtung als Knopf: Zugang, Speicher, Rechner anbinden, erstes Backup. Dieselbe Regel führt nach einer übernommenen Firewall- oder Geräteeinstellung weiter. Schritte, über die das System nichts weiß, fehlen.
2. **System in Gruppen**: Status, Netzwerk, Gerät, Zugriff. Eine Gruppe öffnet ihre erste erlaubte Seite, ihre Seiten stehen in einer zweiten Zeile. Wer nur eine Gruppe sehen darf, sieht direkt deren Seiten. Die Suche kennt weiterhin jede Seite.
3. **Verweise**: Vom Auftrag zu Rechner, Plan, Sicherungsziel und, wenn er ein Wiederherstellungspunkt ist, zur Wiederherstellung. Plan und Ziel sind auch auf der Rechnerseite Verweise. Ob ein Punkt angeboten wird, entscheidet dieselbe Prüfung wie auf der Seite Wiederherstellen.
4. **Leere Listen**: genau ein Knopf zum ersten Eintrag, nur mit passendem Recht. Eine leere Suche hat keinen.
5. **Begriffe**: „Rechner“ statt „Quelle“. IDs, Adressen und Schnittstellen heißen weiter `source`. Ein Sicherungsziel mit Bucket im eigenen Pool heißt „Interner Speicher“, auch wenn es als S3 eingetragen ist.
6. **Zeitzone**: Die Ersteinrichtung übernimmt die Zeitzone des Browsers, wenn am Gerät noch nichts eingestellt ist und das System sie kennt. Die Änderung läuft über denselben Helfer und dasselbe Protokoll wie die Seite „Name und Zeit“. Steht das Gerät auf der Vorgabe UTC, nennt die Übersicht das als offenen Punkt.

## Sicherheitsbewertung

- Neue Eingabe ist nur die Zeitzone. Sie muss in der Liste des Systems stehen und ersetzt nie eine Einstellung.
- Jede Seite prüft ihr Recht weiterhin selbst; Menü und Knöpfe entscheiden nur, was angezeigt wird.
- Kein neuer Weg legt etwas an oder löscht etwas.

## Nachweis

- `TestBrowserNavShowsOnlyPermittedPagesAndMarksBothLevels`, `TestOverviewNamesOnlyWhatIsMissingOrStandsStill`, `TestJobLeadsToItsPlanTargetAndRestore`, `TestEmptyListsOfferOneWay`, `TestZoneOfTheBrowserReplacesNoSetting`, Ersteinrichtung mit Zeitzone.
- Browserproben aus `tools/`, Deutsch und Englisch, hell und dunkel, 360 bis 1440 px.
- qemu am 31. Dezember (Image aus 7bc8687): Zeitzone Europe/Berlin aus dem Browser übernommen und auf „Name und Zeit“ sichtbar; „Nächster Schritt“ nannte nacheinander Speicher, Rechner anbinden und Erstes Backup und verschwand nach dem ersten Backup. Dabei gefunden: Das Ziel im eigenen Pool hieß „Externer S3-Speicher“. Die Korrektur ist durch einen Test belegt, nicht erneut in qemu.
- Offen: Speicherlimit und Belegung eines neuen Ziels erscheinen erst mit der nächsten Messung, bis dahin steht „Unbekannt“. Gemessen wird alle 30 Minuten.
