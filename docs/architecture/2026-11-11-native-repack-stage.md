# Native Repack-/Prune-Stufe: Datenblock-GC

11. November 2026, #32 (AP07·Folgemaßnahme). REQ-RET-001, REQ-ARCH-002; SEC-007/012/013/019/020. Vor Implementierung geprüfte Entwicklungsentscheidung. Ergänzt [Forget-Stufe](2026-11-10-native-prune-execution.md) und den [Prune-Jobanschluss](2026-11-10-native-prune-job-execution.md).

## Kontext und Status

Die Forget-Stufe entfernt nur Snapshot-Metadaten; die Datenblöcke bleiben bis zur bestätigten Datenblock-GC im Repository — das Repository schrumpft erst mit dieser Stufe. Diese Entscheidung umfasst den GC: `restic prune` nach der verifizierten Forget-Ausführung. Status: vorläufig entschieden; die physische Unabhängigkeit und Produktfreigabe bleiben Freigabegates.

## Optionen und Entscheidung

- **Gewählt: Zwei native Schritte in einer Ausführung, zwei Journalbelege.** Die Prune-Ausführung führt nach dem bestätigten Forget (Journalbeleg „committed") die Datenblock-GC als eigenen nativen Schritt aus und belegt ihn mit einem eigenen Journalbeleg. Nicht `forget --prune` in einem Befehl — die Metadatenentfernung ist bestätigt, bevor Datenblöcke entfernt werden. Der Inspect verlangt beide Belege; ein fehlender Repack-Beleg publiziert den Versuch als unbestätigt (absent) und wiederholt sicher — der Forget ist unter der frischen Berechnung idempotent (nichts zu vergessen, der GC folgt).
- **Verworfen: `forget --prune` in einem Befehl.** Entfernt Metadaten und Datenblöcke in einem unumkehrbaren Schritt ohne Zwischenbeleg.
- **Verworfen: Getrennte Ausführung/Job für den Repack.** Erforderte neue Job-Lebenszyklus-Zustände oder eine automatische Folge-Admission; der Sicherheitsgewinn ist gering, weil unreferenzierte Datenblöcke ohnehin nicht über restic restorierbar sind — die eigentliche Sicherheit liegt in der korrekten Verdict-Berechnung (per Konstruktion) und den Journalbelegen.
- **GC-Trigger:** Jede Prune-Ausführung führt den GC aus; die Kosten sind durch restics eigene `--max-unused 5%`-Bilanz gebunden (restic repackt nur Packs oberhalb der Toleranz) und durch `--max-repack-size` pro Durchlauf. Ein Schwellwert-Feld auf dem Prune-Request (Schema 17) wurde verworfen — restics eigene Bilanz deckt die Kostensteuerung ohne Schemaarbeit.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Der Repack entfernt ausschließlich unreferenzierte Datenblöcke; gehaltene Punkte bleiben restorierbar — verifiziert durch `restic check` nach dem Repack.
2. **Vertrauensgrenzen:** Der GC läuft ausschließlich im gepinnten Serveradapter; die Parameter sind feste Programmkonstanten, nie Aufrufereingaben.
3. **Angreifer/Fehler:** Platzmangel: das Free-Space-Gate lehnt den GC ab (Journal „deferred", Job erfolgreich — die Wartung wartet statt zu lockern) und `--max-repack-size` bindet jeden Durchlauf; restics Free-Space-Stau (die eigene Rettungsklappe belegt das Risiko) wird damit verhindert. Abbruch: der Inspect publiziert den unbestätigten Versuch als absent; der Wiederholungs-GC ist idempotent. `restic check`-Fehler → Fencing, kein Erfolg.
4. **Rechte/Secrets:** Das Passwort über die bestehende FD-Pipe; keine Secrets in Argumenten oder Logs.
5. **Datenerhalt:** Das exklusive restic-Lock während des GC; `restic check` verifiziert Struktur und Referenzen nach der Entfernung; Verstoß → Fencing.
6. **Wiederanlauf:** Beide Belege vorhanden → Committed ohne erneute Ausführung; der Repack-Beleg fehlt → absent → sicherer Wiederholungs-GC; Widerspruch → Fencing.
7. **Gegenmaßnahmen:** Zwei Journalbelege, das Free-Space-Gate, `--max-unused`/`--max-repack-size`, `restic check`, die frische Verdict-Berechnung.
8. **Risiken:** Der GC scannt das gesamte Repository (Laufzeit); die Journalbelege tragen keine MAC — manipulationssichere Belege bleiben offene Grenze (hinweisend). Keine Produktfreigabe.

## Nachweis und Freigabe

- Nativer End-to-End-Labortest: Prune-Job → Forget + Datenblock-GC → `restic check` bestanden → die Journalbelege gebunden; das Repository schrumpft.
- Unit-Negative: Free-Space-Gate (der abgewiesene GC publiziert deferred), Repack-Beleg fehlt → absent.
- Offen: physische Unabhängigkeit, Produktfreigabe. Keine Produktfreigabe aus dieser Stufe.
