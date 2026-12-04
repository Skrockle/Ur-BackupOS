# AP19/AP20: A/B-Update und Rollback mit Verwaltungszustand (#73)

5. Dezember 2026, Teilplan. Baut auf Layout-Vorschau (EFI, Slot A, Slot B, Dienste), TUF-Prüfung (`internal/updates`) und Online-Sicherung (`state.Store.Backup`) auf.

## Umfang dieses Schritts

Eine **Slot-Wechsel-Zustandsmaschine** (`internal/slotswitch`) mit festen Schnittstellen. Sie schreibt selbst nichts auf Geräte; Bootloader, Slot-Sync, Auftragsannahme, Zustandssicherung und Abgleich der nativen Punkte sind Schnittstellen. Die echte Bootloader- und Image-Anbindung folgt mit #72 (Image) und ist hier ausdrücklich nicht bewiesen.

## Ablauf

1. `Begin(version, digest)`: Journal `idle -> preparing`. Auftragsannahme sperren (`Gate.Close`), laufende Aufträge nicht abbrechen, sondern abwarten (`Gate.Drained`).
2. Verwaltungszustand sichern (`StateBackup.Backup`) und die Sicherung prüfen, **bevor** ein Schema geändert wird.
3. Inaktiven Slot vollständig synchronisieren und gegen den signierten Digest lesen (`Slots.SyncInactive`, `Slots.Verify`). Erst bei Erfolg: Journal `-> synced`.
4. Bootloader: nächster Start einmalig in den neuen Slot (`Boot.TryOnce(slot)`), Standard bleibt der alte Slot. Journal `-> trying`. Neustart macht der Aufrufer.
5. Nach dem Start: `Resume()`. Läuft der neue Slot und ist gesund (`Health.Check`), setzt `Boot.SetDefault(neu)` den Slot dauerhaft (`-> confirmed`). Sonst oder bei Startfehler: Rollback auf den alten Slot (`-> rolledback`).
6. In beiden Fällen: native Punkte abgleichen (`Reconciler.Reconcile`), erst danach `Gate.Open`. Schlägt der Abgleich fehl, bleibt die Annahme gesperrt und das Journal in `reconcile`.

## Wiederaufnahme

Das Journal (0600, atomar ersetzt, fsync von Datei und Verzeichnis) ist die einzige Wahrheit. `Resume()` ist idempotent und liest den Schritt: Abbruch in `preparing`/`synced` führt zurück (Slot nicht aktiv, Annahme wieder öffnen nach Abgleich); in `trying` entscheidet der tatsächlich laufende Slot (`Boot.Running`); `reconcile` wiederholt den Abgleich. Unbekannte oder widersprüchliche Journale halten die Annahme gesperrt (fail-closed).

## Sicherheitsbewertung

- Nur ein Update gleichzeitig (Sperrdatei plus Journalzustand). Ein zweites `Begin` im laufenden Zustand wird verweigert.
- Fail-closed: bei jedem Fehler nach dem Sperren bleibt die Annahme zu, bis der Abgleich erfolgreich war.
- Der Digest kommt aus der TUF-geprüften Quelle; die Maschine vertraut keinem Slot-Inhalt, der nicht gegen diesen Digest gelesen wurde.
- Der alte Slot wird nie überschrieben, solange der neue nicht bestätigt ist; Rollback ist nur ein Bootloader-Umschalten.
- Grenzen: kein Beweis für echten Stromausfall und echten Bootloader (kein VM-Neustart erlaubt); Rollback eines Schema-Updates stellt die Sicherung aus Schritt 2 her, das ist hier nur als Schnittstelle (`StateBackup.Restore`) vorgesehen.

## Tests

Fake-Schnittstellen mit Fehlerinjektion an jedem Schritt: Sync-/Verify-Fehler, Sicherungsfehler, Startfehler (alter Slot läuft nach Neustart), Gesundheitsfehler, Abbruch (Absturz) nach jedem Journalschritt mit anschließendem `Resume`, Abgleichfehler hält Annahme gesperrt, Doppel-`Begin`.
