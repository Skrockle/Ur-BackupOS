# Abgebrochene Wiederherstellung im Web bestätigen (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden, umgesetzt und im Labor geprüft. Gehört zu [Teil 2 der Sperre je Rechner](2026-12-27-plan-recovery-limits.md).
- Anlass: Justus hat entschieden, dass nach einem Stromausfall nur der betroffene Rechner gesperrt bleibt, bis jemand den Abbruch bestätigt. Das geht heute nur mit `restore-abandon` bei gestopptem Server ([Befehl](2026-12-06-restore-abandon-and-failure-cause.md)). Die Appliance hat keine Shell.
- Betroffen: REQ-UI-002, REQ-JOB-003, SEC-010/011/012; `internal/server`, `internal/jobs`, `internal/state`. `internal/restic` bleibt unverändert.

## Optionen und Entscheidung

1. Nur den Befehl behalten: verworfen, weil der Rechner auf der Appliance für immer gesperrt bliebe.
2. Von selbst aufräumen: verworfen, weil es der Entscheidung widerspricht. Jemand soll den Abbruch zur Kenntnis nehmen.
3. **Gewählt:** Knopf am Auftrag. Er macht dasselbe wie der Befehl und startet danach den Server im Leerlauf neu.

### Ablauf

| Schritt | Was |
| --- | --- |
| Auftrag | Knopf „Abbruch bestätigen“, ohne Erklärsatz. Er führt auf eine eigene Seite |
| Bestätigen | Administrator, neuer Code aus der App oder ohne zweiten Faktor das Passwort, genau diese Ausführung. Die Anfrage steht im Nachweis für Systemänderungen, bevor etwas geschieht |
| Schließen | `Store.AbandonRestore`: Auftrag fehlgeschlagen, Sperren frei, Eintrag mit Konto. Eine Transaktion |
| Beiseitelegen | `AbandonRestoreFiles`: Journal und Box umbenennen, Beleg schreiben. Nichts wird gelöscht |
| Übernehmen | Neustart, sobald kein Auftrag läuft, wie bei neuen Plänen. Die Startprüfung öffnet den Plan |

Die Seite nennt den Plan und was mit den Dateien geschieht: „Unvollständig und ungeprüft. Sie bleiben gespeichert, werden aber nicht verwendet.“

### Wann der Knopf erscheint

Nur wenn alles zugleich gilt:

- Die Startprüfung dieses Prozesses hat den Plan mit `jobs.ErrPlanFenced` gesperrt. Damit ist geprüft, dass der Prozess geendet hat und die Belege vollständig zu diesem Plan gehören. Das ersetzt den gestoppten Server: Ein gesperrter Plan führt nichts aus.
- Der Auftrag ist eine Wiederherstellung dieses Plans, steht auf „Abgleich erforderlich“ und hat kein bekanntes Ergebnis.
- Das Konto ist Administrator, und das Gerät läuft nicht im Recoverybetrieb.

Der Server prüft das beim Absenden erneut. Bei „Aufträge gesperrt“ wegen Schaden gibt es keinen Knopf.

**Ein Gerät mit nur einem Rechner:** Sind alle Pläne so gesperrt, meldet der Router eine abgelehnte Startprüfung. Er merkt sich dafür, welche Pläne er nur gesperrt hat. Sonst fehlte der Knopf genau dort, wo er am nötigsten ist.

### Absturz zwischen Schließen und Beiseitelegen

Danach kennt der Zustand den Auftrag als geschlossen, das Journal liegt aber noch an seinem Platz. Die nächste Startprüfung würde das als Widerspruch werten und alle Rechner sperren. Der Server holt den Schritt deshalb beim Start nach, bevor er den Plan öffnet: nur für Ausführungen dieses Plans, die der Zustand schon als bestätigt führt und deren Journal oder Box noch dort liegt. `AbandonRestoreFiles` ist wiederholbar. Misslingt es, bleibt nur dieser Plan gesperrt.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** zurückgeholte Dateien, Journal als Beleg, Sperren, Sicherungspunkte.
2. **Vertrauensgrenzen:** Neu ist ein Weg aus dem Browser. Er nimmt nur Auftragskennung, Ausführungskennung und Code oder Passwort an, keinen Pfad und keinen freien Grund.
3. **Angreifer/Fehler:** Eine übernommene Sitzung reicht ohne neuen Code oder Passwort nicht. Ein laufender Auftrag, eine andere Ausführung oder ein bekanntes Ergebnis wird im Zustand abgelehnt, nicht nur auf der Seite.
4. **Rechte und Secrets:** keine neuen. Kein Schlüssel wird gelesen.
5. **Datenerhalt:** Nichts wird gelöscht. Unvollständige Dateien belegen weiter Platz auf der Systemplatte. Sie in der Oberfläche zu entfernen, ist eine eigene Entscheidung.
6. **Wiederherstellung:** Der Sicherungspunkt bleibt unberührt. Eine neue Wiederherstellung nimmt eine neue Box.
7. **Alternativen:** Den Plan ohne Neustart öffnen verworfen, weil eine zweite Startprüfung im laufenden Betrieb nur für das Zeitende erlaubt ist.
8. **Restrisiken:** Netzwerk-Repositorys haben keine lokale Sperrprüfung. Den Schutz geben der geprüfte Prozessbeleg oder der belegte Neustart der Maschine.

## Nachweise

`restore_confirm_test.go` und `browser_abandon_test.go` prüfen alles hier Genannte; Formularschutz und Recoverybetrieb gelten über den gemeinsamen Formularweg. Im Browser angesehen: Auftrag und Bestätigung, Desktop und 390 px, Knöpfe 44 px hoch.

- Abgelehnt: ohne Administratorrecht, falscher oder gebrauchter Code, fehlender Formularschutz, laufender Auftrag, bekanntes Ergebnis, andere Ausführung, anderer Auftragstyp, nicht gesperrter Plan, Schaden, Recoverybetrieb.
- Doppelte Bestätigung: ein Eintrag, kein Fehler, kein zweites Beiseitelegen.
- Absturz nach dem Schließen und mitten im Beiseitelegen: Der nächste Start holt es nach, andere Pläne laufen.
- Gerät mit einem und mit zwei Rechnern.
- Labor am 28. Dezember 2026: hart ausgeschaltet, der zweite Rechner sicherte weiter, bestätigt, danach gelangen am ersten Sicherung und neue Wiederherstellung. Ein falscher Code wurde abgelehnt.

## Betroffene Vorlagen

- `page.html`: eine Einbindung im Auftragsdetail, mit dem Verantwortlichen der Oberfläche abgestimmt.
- `abandon.html`: neu, enthält Text, das gemeinsame Feld für Code oder Passwort und den Knopf.
- `messages.en.json`: nur anhängen.
