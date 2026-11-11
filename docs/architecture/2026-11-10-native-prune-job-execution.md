# Native Prune-Job-Ausführung am gemeinsamen Runner

10. November 2026, #11 (AP07). REQ-RET-001, REQ-ARCH-002; SEC-007/012/013/019/020. Vor Implementierung geprüfte Entwicklungsentscheidung. Ergänzt [Forget-Stufe](2026-11-10-native-prune-execution.md) und die [dauerhaften Prune-Aufträge](#) (Schema 16).

## Kontext und Status

Die dauerhaften Prune-Aufträge (Schema 16) und die native Forget-Ausführung (`Adapter.Prune`) sind abgenommen; nichts verbindet sie produktiv. Diese Entscheidung umfasst den Jobanschluss: der gemeinsame Runner claimed Prune-Aufträge, der Adapter führt die native Forget-Ausführung mit den Auftragsparametern aus und erfasst das Ergebnis dauerhaft. Status: vorläufig entschieden; der Verwaltungszustands-Gate und der produktive Admissionseintrag bleiben eigene Folgeabschnitte.

## Optionen und Entscheidung

- **Gewählt: Ausdrückliches PruneJobs-Profil am bestehenden Adapter.** `PruneJobs` in Config und Laufmanifest (Muster: RestoreJobs/CatalogJobs) — ohne Profil bleiben Prune-Aufträge in der Warteschlange, ohne Versuche zu verbrauchen. `ClaimScope` nimmt `prune` nur mit aktivem Profil auf; `Execute` routet Prune-Claims an die native Ausführung, `Inspect` liest das Ausführungsjournal. Die Ausführung gilt ausschließlich dem Repository der Auftrags-Policy: Ressourcensperren (source+target) blockieren konkurrierende Backup/Kopie/Restore-Jobs auf Store-Ebene (SEC-013), die native Forget-Ausführung nimmt zudem das exklusive restic-Lock.
- **Verworfen: Prune ohne Profil.** Löschwirkung ist sicherheitsrelevant; die etablierten Ausführungsprofile sind ausdrückliches Opt-in.
- **Verworfen: zweiter Laborcontroller oder eigener Prune-Dienst.** Der gemeinsame Store/Runner/Adapter bleibt einziger Owner; kein zweiter Lease- oder Fencingowner.

Datenfluss: Claim (Ressourcensperren + Pool-Admission) → Profilprüfung → Auftragsparameter (`store.PruneRequest`, lokale Caller-Rolle, Policygleichheit) → Journalverzeichnis mit unveränderlichem Anfragebeleg vor der Ausführung → `Adapter.Prune` mit den Auftragsparametern (dauerhafte Pins, frische Verdicts im selben Aufruf) → Nachinventarprüfung → Ergebnisbeleg (vergessene Snapshot-IDs, Ruhe) → `Store.Resolve` als einziger Erfolgs-/Unlockowner mit dem Ergebnisbelegdigest als Referenz.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Gelöschte Snapshot-Metadaten der bewerteten Punkte; Datenblöcke bleiben (Forget ohne `--prune`). Pins, Fenster und Keep-last schützen; die Ausführung verwendet ausschließlich die Auftragsparameter.
2. **Vertrauensgrenzen:** Die Ausführung läuft ausschließlich im gepinnten Serveradapter mit Vault-Secret; ohne Profil wird nicht geclaimed. Auftragsparameter kommen ausschließlich aus dem gemeinsamen Store — nie aus Netzwerkdaten oder dem Journal.
3. **Angreifer/Fehler:** Kompromittierter Client kann nicht prunen. Veralteter Steuerzustand: die Verdicts werden im selben Aufruf frisch berechnet. Abbruch: Ruhe wird qualifiziert geprüft, sonst Fencing; `Store.Resolve` löst nur mit bestätigtem Ergebnis auf. Doppelausführung: der Anfragebeleg bindet Auftragskennung und Parameter; bereits entfernte IDs erzeugen native Fehler. Platzmangel hebt keine Schutzfristen.
4. **Rechte/Secrets:** Passwort über die bestehende FD-Pipe; keine Secrets in Argumenten, Journalen oder Logs.
5. **Datenerhalt:** Ressourcensperren blockieren Konkurrenz; gehaltene Punkte, Pins und Abhängigkeiten bleiben; die Nachinventarprüfung verifiziert die Postbedingung; Verstoß → Fencing, kein Erfolg.
6. **Wiederanlauf:** Ohne Journal gilt der Versuch als nicht gestartet (NotStarted) und wird sicher wiederholt; mit Journal wird der Beleg gegen Auftragskennung und Policy geprüft, Widerspruch → Fencing. Ein Runner-Neustart erkennt bekannte Belege ohne erneute Ausführung.
7. **Gegenmaßnahmen:** Ausdrückliches Profil, Anfragebeleg vor der Ausführung, Nachinventar, Pins, Keep-last, frische Verdicts, Fencing bei Widerspruch.
8. **Risiken:** Eine falsche Policy könnte zu viele Punkte freigeben — begrenzt durch Pins, Fenster, Keep-last und die frische Berechnung; die Keep-last-Quote ist Policy-Verantwortung der Aufrufstufe. Produktfreigabe bleibt gesperrt bis zum Verwaltungszustands-Gate, dem produktiven Admissionseintrag und einer unabhängigen Prüfung.

## Nachweis und Freigabe

- Nativer End-to-End-Labortest: drei Backups, ein dauerhafter Pin, Prune-Auftrag über den gemeinsamen Runner → gepinnter Punkt bleibt, außenliegender wird vergessen, neuester bleibt; Auftragsdetail `succeeded`; Nachinventar geprüft; ohne Profil bleibt der Auftrag unclaimed.
- Reine Unit-Negative für die Profilprüfung und die Journalprüfung.
- Offen: der Verwaltungszustands-Gate (REQ-RET-001), der produktive Admissionseintrag (CLI/UI), die Repack-/Prune-Stufe mit Platz- und Quarantäneprüfung, unabhängige Prüfung. Keine Produktfreigabe aus dieser Stufe.
