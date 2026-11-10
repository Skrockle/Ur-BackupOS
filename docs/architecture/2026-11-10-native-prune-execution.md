# Native Prune-/GC-Ausführung: Forget-Stufe

10. November 2026, #11 (AP07). REQ-RET-001, REQ-ARCH-002; SEC-007/012/013/019/020. Vor Implementierung geprüfte Entwicklungsentscheidung.

## Kontext und Status

Die Retention-Berechnung (`internal/archives.Retention`) und ihre native Anbindung (`Adapter.RetentionCandidates`) sowie die dauerhaften Retention-Pins (Schema 15, #31) sind abgenommen. Der verbleibende AP07-Abschnitt ist die native Prune-/GC-Ausführung mit Quarantäne, Gleichzeitigkeits- und Platzmangelprüfungen sowie dem Verwaltungszustands-Gate. Diese Entscheidung umfasst die erste Stufe (Forget-Ausführung); Repack-/Prune-Stufe und Verwaltungszustands-Gate bleiben eigene Folgeabschnitte. Status: vorläufig entschieden.

## Optionen und Entscheidung

- **Gewählt: Forget-first mit frischen Verdicts.** `Adapter.Prune` liest die dauerhaften Pins des gebundenen Repositories ausschließlich aus dem gemeinsamen Store (FK `targets`, kein Caller-Parameter, kein Bypass), berechnet die Verdicts frisch im selben Aufruf aus dem verifizierten nativen Inventar (`nativeInventory`: gepinnte Engine, verwaltete Tags, Journalbeleg, Digest, Lockabwesenheit), filtert nur löschbare Punkte (nie `pinned`/`base`, nur 64-Hex-Digests) und ruft `restic forget <ids>` über die gepinnte Engine auf — ohne `--prune`: nur Snapshot-Metadaten werden entfernt, Datenblöcke bleiben bis zur separaten Repack-Stufe (Quarantänephase 1). Nachbedingung wird per frischem verifiziertem Inventar geprüft: vergessene Punkte gelistet nicht mehr, jeder gehaltene Punkt bleibt gelistet.
- **Verworfen: `restic forget --prune` in einem Schritt.** Entfernt Metadaten und Datenblöcke in einem unumkehrbaren Schritt ohne Zwischenprüfung; die Quarantäne (Metadaten vor Daten) entfiele.
- **Verworfen: Verdicts vom Aufrufer übernehmen.** SEC-013 verlangt, dass veralteter Controllerzustand keine Löschfreigabe erteilt; die Berechnung im selben Aufruf schließt übernommene/gealterte Verdicts aus.
- **Verworfen: Status quo ohne natives Löschen.** Erfüllt REQ-RET-001 nicht; das Schutzfenster ohne Ausführung verlängert die Speichernutzung unbegrenzt.

Datenfluss: Claim (laufende Lease über den Inspect-Vertrag) → Fencing/Readiness/Busy-Sperren wie `RetentionCandidates` → `store.RetentionPins` gefiltert auf `RepositoryID` der Bindung → Inventar → `archives.Retention` → `pruneArgs` (nur `Kept=false` mit gültigem Digest) → `restic forget <ids>` (exklusives Lock, `--no-lock` nie, Passwort ausschließlich über die bestehende FD-Pipe) → Nachinventar → `PruneOutcome{Pins, Verdicts, Forgotten}`.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Nutzdatenblöcke bleiben (forget ohne `--prune` entfernt nur Snapshot-Dateien). Metadaten vergessener Punkte gehen verloren — begrenzt durch Pins, Fenster, Keep-last-Quote (nie der letzte/neueste Punkt) und frische Verdicts.
2. **Vertrauensgrenzen:** Forget läuft ausschließlich im gepinnten Serveradapter mit Vault-Secret; Clients haben append-only Rechte (SEC-007) und keinen Prunepfad. Pins stammen ausschließlich aus dem gemeinsamen Store.
3. **Angreifer/Fehler:** Kompromittierter Client kann nicht prunen. Veralteter Steuerzustand: Verdicts werden im selben Aufruf frisch berechnet. Abbruch: `invoke` erzwingt Exit 0 und Ruhe, sonst Fehler ohne Teilerfolg; restic meldet Teilausfälle (`failedSnIDs`) mit Exit ≠ 0. Doppelausführung: bereits entfernte IDs erzeugen einen nativen Fehler statt stiller Wiederholung. Platzmangel hebt keine Schutzfrist (Pins/Fenster unabhängig vom Platz; die Repack-Stufe erhält eine eigene Platzprüfung). Ein Pin, der auf einen nicht mehr gelisteten Snapshot verweist, blockiert den Prune (`ErrMissingPoint`) statt den Schutz still abzuschwächen.
4. **Rechte/Secrets:** Passwort über `/proc/self/fd`-Pipe des bestehenden Invoke-Vertrags; keine Secrets in Argumenten, Ausgabe oder Logs.
5. **Datenerhalt:** Exklusives restic-Lock während des Forgets; gehaltene Punkte, Pins und Abhängigkeiten bleiben; Nachinventar verifiziert die Postbedingung; Verstoß → `ErrUncertain`, kein Erfolg.
6. **Wiederherstellung:** Datenblöcke vergessener Punkte bleiben bis zur Repack-Stufe im Repository (Quarantäne). Gelöschte Snapshot-Metadaten sind nicht wiederherstellbar — deshalb Pins, Keep-last und frische Verdicts.
7. **Gegenmaßnahmen:** Forget-first ohne `--prune`, Post-Inventarprüfung, Digest-Filter, Keep-last-Quote, ausschließlich Store-Pins.
8. **Risiken:** Eine falsche Policy könnte zu viele Punkte freigeben — begrenzt durch Pins, Fenster und Keep-last; die Keep-last-Quote ist Policy-Verantwortung der Aufrufstufe. Produktfreigabe bleibt gesperrt bis zur Repack-Stufe mit Platz-/Quarantäneprüfung, dem Verwaltungszustands-Gate und einer unabhängigen Prüfung.

## Nachweis und Freigabe

- Nativer End-to-End-Labortest (echtes restic 0.19.1, synthetische Roots): drei Backups, ein dauerhafter Pin, Prune mit fortgeschrittener Uhr → gepinnter Punkt bleibt, außenliegender wird vergessen, neuester bleibt (Keep-last); Nachinventar geprüft; zweiter Prune ohne löschbare Punkte ruft forget nicht auf.
- Reine Unit-Negative für den Argumentfilter (nur löschbare Digests, gehaltene Punkte nie, leerer Katalog kein Aufruf).
- Offen: Repack-/Prune-Stufe (Datenblockentfernung, Platzmangel, Quarantäneverifikation, Wiederanlauf), Verwaltungszustands-Gate (REQ-RET-001: alte Verwaltungsstände löschen nichts voreilig), produktive Aufrufanbindung, unabhängige Prüfung. Keine Produktfreigabe aus dieser Stufe.
