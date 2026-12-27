# Übergang auf eine neue restic-Version

## Kontext und Status

- 27. Dezember 2026, Claude im Auftrag von Justus. Status: vorläufig entschieden, Teil 1 umgesetzt.
- Schritt 6 der [Systemupdates](2026-12-27-system-updates.md); dort stehen Optionen und Wahl (Option A). REQ-OPS-002, REQ-SELF-001; SEC-018, SEC-019, SEC-023; #33.
- Problem: Das Programm kannte genau eine restic-Version. Nach einem Update mit einer anderen wären alle Pläne gesperrt und alle vorhandenen Sicherungen unlesbar gewesen.

## Entscheidung

1. **Umgesetzt: alte Pläne laufen weiter.**
   - `nativeexec.Restics` nennt die aktuelle Engine und die der Version davor, je mit Version und Prüfsumme. Eine Laufzeit startet mit der Engine, die in ihrem Beleg steht. Steht sie nicht in der Liste, bleibt der Plan gesperrt. Alles übrige im Beleg wird unverändert verglichen, geschrieben wird nichts.
   - Engine und Launcher gehören zusammen, denn ein Launcher startet nur die Engine, mit der er gebaut wurde. Beide liegen seit der Einrichtung als private Kopie unter ihrer Prüfsumme im Dienstebereich und bleiben dort.
   - `nativeexec.ReadableRestics` nennt getrennt davon, wessen Sicherungen lesbar sind. Aus dieser Liste wird nie etwas gestrichen.
   - Einrichtung neuer Rechner und Prüfung fertiger Sicherungen verwenden immer die aktuelle Engine.
   - Die Version nennt signiert, welche älteren Engines sie weiterführt (`restic_from`). Der Update-Helfer lehnt sie vor dem Schreiben ab, wenn die installierte Engine oder die eines vorhandenen Plans fehlt.
2. **Offen: Pläne anheben**, erst nach bestätigtem Update, mit neuem Beleg neben dem alten. Dazu gehört das Neuanlegen auf neuer Systemplatte: Eine Konfigurationsdatei enthält den Launcher, aber nicht die Engine.
3. **Offen: neue restic-Version** aufnehmen und qualifizieren.

Bis 2 und 3 fertig sind, enthält die Liste nur die heutige Version. Am Verhalten ändert sich damit nichts.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Sicherungen, Wiederherstellbarkeit nach einem Update, Integrität der ausgeführten Programme.
2. **Vertrauensgrenzen:** Die Listen stehen im signierten Programm. Beleg und Plan liegen beim Server; der Update-Helfer liest daraus nur Prüfsummen und folgt keinem Link nach außen.
3. **Angreifer und Fehler:** Ein geänderter Beleg kann nur zwischen geprüften Engines wählen; die übrigen Bindungen müssen trotzdem stimmen. Version und Prüfsumme müssen zusammenpassen. Eine fehlende private Kopie sperrt den Plan, es gibt keinen Ersatz durch eine andere Engine.
4. **Rechte und Secrets:** keine neuen.
5. **Datenerhalt:** Es wird nichts umgeschrieben. Der alte Slot öffnet nach einem Rückfall dieselben Laufzeiten.
6. **Wiederherstellung:** Sicherungen früherer Versionen bleiben lesbar.
7. **Verworfen:** Belege beim Update umschreiben; Prüfung lockern.
8. **Restrisiko:** Eine Lücke in der alten Engine bleibt für alte Pläne wirksam, bis sie angehoben sind.

## Nachweis und Freigabe

- Tests: Laufzeit behält ihre Engine, unbekannte und falsch gepaarte Engine gesperrt; Sicherungen älterer Versionen lesbar, fremde nicht; Annahme je nach installierter Engine und Engines der Pläne; Link statt Beleg übergangen.
- Nicht geprüft: echter Wechsel zwischen zwei restic-Versionen. Er folgt mit Teil 3.
