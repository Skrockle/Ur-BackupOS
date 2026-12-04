# AP19/AP20: A/B-Update und Rollback mit Verwaltungszustand (#73)

5. Dezember 2026, Teilplan. Baut auf Layout-Vorschau (EFI, Slot A, Slot B, Dienste), TUF-Prüfung (`internal/updates`) und Online-Sicherung (`state.Store.Backup`) auf.

## Umfang dieses Schritts

Eine **Slot-Wechsel-Zustandsmaschine** (`internal/slotswitch`) mit festen Schnittstellen. Sie schreibt selbst nichts auf Geräte; Bootloader, Slot-Sync, Auftragsannahme, Zustandssicherung und Abgleich der nativen Punkte sind Schnittstellen. Die echte Bootloader- und Image-Anbindung folgt mit #72 (Image) und ist hier ausdrücklich nicht bewiesen.

## Ablauf

1. `Begin(version, digest)` nimmt eine Dateisperre (flock, Begin und Resume sind gegenseitig ausgeschlossen). Erlaubt nur, wenn Journal leer/fertig ist, **der laufende Slot der bestätigte Standard-Slot ist** und kein Einmal-Start armiert ist. So wird nie der einzige gute Slot überschrieben.
2. Journal `preparing`, Auftragsannahme sperren (`Gate.Close`), laufende Aufträge abwarten (`Drained`).
3. Verwaltungszustand sichern und die Sicherung prüfen, **bevor** ein Schema geändert wird.
4. Inaktiven Slot synchronisieren und gegen den signierten Digest lesen. Journal `synced`.
5. Journal `trying` mit der Boot-ID **vor** `Boot.TryOnce(neu)`, damit ein Absturz dazwischen nicht als „synced“ gelesen wird. Schlägt TryOnce fehl: `ClearTry` und Prüfung, dass nichts armiert ist; dann Abbruch, Abgleich, Öffnen. Bleibt der Zustand unklar (ClearTry oder Pending schlägt fehl), bleibt die Annahme zu und das Journal auf `trying`; Begin meldet den Fehler, das Update kann beim nächsten Neustart trotzdem bestätigt werden, wenn der neue Slot gesund ist. Neustart macht der Aufrufer.
6. `Resume()` bei jedem Dienststart und nach dem Neustart: Bei unveränderter Boot-ID wird nichts entschieden (ist der Einmal-Start nicht armiert, Abbruch mit `ClearTry`). Bei geänderter Boot-ID: läuft der neue Slot und ist gesund (bis zu 3 Versuche im Abstand von 5 s; bei abgebrochenem Kontext wird nichts entschieden), `SetDefault(neu)`, bestätigt. Läuft der neue Slot krank: `ClearTry`, `SetDefault(alt)`, Zustand `rollback`, **Annahme bleibt zu**, bis der alte Slot tatsächlich läuft. Fiel der Start auf den alten Slot zurück: Rollback sofort abgeschlossen.
7. In jedem Ende: native Punkte abgleichen, erst danach `Gate.Open`. Schlägt der Abgleich fehl, bleibt die Annahme gesperrt.

Bekannte Grenzen: Vor dem Abgleich nach einem Absturz wird die Annahme geschlossen, aber nicht erneut auf laufende Aufträge gewartet. Ein kranker Slot braucht mit dem Standard mindestens 10 s bis zur Entscheidung; ein Aufrufer mit kürzerer Frist bekommt keinen Rollback, die Annahme bleibt dann sicher zu.

## Wiederaufnahme

Das Journal (0600, atomar ersetzt, fsync, strenge Prüfung inkl. Schritt/Ergebnis-Passung und ohne Nachlauftext) ist die einzige Wahrheit; `Resume()` ist idempotent. Unbekannte oder widersprüchliche Zustände halten die Annahme gesperrt (fail-closed).

## Sicherheitsbewertung

- Nur ein Update gleichzeitig: flock plus Journalzustand.
- Der Digest kommt aus der TUF-geprüften Quelle; kein Slot-Inhalt wird ohne Lesen gegen diesen Digest vertraut.
- Der bestätigte Standard-Slot wird nie überschrieben; Rollback ist nur Bootloader-Umschalten.
- Grenzen: kein Beweis mit echtem Bootloader oder Stromausfall (kein VM-Neustart erlaubt). **Nicht Teil dieses Schritts:** Wiederherstellen der Zustandssicherung nach einer Schema-Migration. Die Sicherung wird erstellt und geprüft; ein Rückspielen beim Rollback ist ein eigener Folgeschritt mit Migrationsbeweis.

## Tests

Fake-Schnittstellen mit Fehlerinjektion: Sync-/Verify-/Sicherungs-/TryOnce-Fehler, Startfehler, kranker Slot (Rollback wartet auf Neustart, zweites Begin verweigert), Resume vor dem Neustart, Absturz vor/nach TryOnce, Abgleichfehler, parallele Begin (20 Läufe), strenge Journalprüfung.
