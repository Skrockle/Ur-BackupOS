# Native PostgreSQL-Sicherung und PITR: erste freigegebene Engine

13. November 2026, #16 (AP13). REQ-DB-001/002; SEC-003/008/012/013/016/017/020. Vor Implementierung geprüfte Entwicklungsentscheidung. MariaDB- und MySQL-Adapter folgen mit denselben Mustern als weitere freigegebene Engines.

## Kontext und Status

Die native Kette (Backup, Restore, Retention, GC) läuft für Datei-Quellen. AP13 verlangt die versionierten DB-Werkzeuge hinter gemeinsamen Go-Adaptern mit konsistenter Startposition, persistierten Logketten und echtem PITR. Status: vorläufig entschieden; die Produktfreigabe bleibt Freigabegate.

## Optionen und Entscheidung

- **Gewählt: PostgreSQL als erste freigegebene Engine.** Die Werkzeug-/Quellversionsmatrix wird je Engine festgelegt und qualifiziert; PostgreSQL ist die erste qualifizierte Engine (echtes PITR im isolierten Container nachgewiesen). MariaDB (mariadb-backup + Binlogs) und MySQL (konsistente Basis + Binlogs) folgen mit denselben Mustern; ihre Qualifikation ist kein v1-Blocker dieser Stufe.
- **Gewählt: Versionierte DB-Werkzeuge über digest-gepinnte Container-Images.** pg_basebackup, pg_rewind und psql laufen in einem containerisierten PostgreSQL-Image dessen Digest gegen ein gepinntes Profil verifiziert wird (das gleiche Vertrauensmuster wie der restic-Binärdigest). Der Werkzeugzugang bleibt versioniert und provenienzgeprüft; eine freie Shell oder ein ungepinntes Image wird abgewiesen.
- **Gewählt: Physische Basis + WAL-Logkette.** pg_basebackup erzeugt die physische Basis; die Startposition (LSN und Timeline) wird bei der Aufnahme gebunden. Die WAL-Segmente ab der Startposition bilden die Logkette; die Archivierung erfolgt über den bestehenden restic-Pfad (append-only). Die Logkette ist der Maßstab für die wiederherstellbaren Zielzeiten.
- **Verworfen: Logische Dumps als vollwertiges Backup.** pg_dump allein ist kein PITR-fähiger Bestand (kein WAL-Replay); er bleibt Zusatzangebot, nicht Abnahmegrundlage.
- **Verworfen: Ungepinnte Container oder freie Shell-Zugriffe.** SEC-006/008: keine unbeschränkten Docker-Sockets, keine Credentials in argv.
- **Persistenz (Schema 17):** je DB-Backup werden Engine, Engine-Version, Start-LSN, Timeline, benötigter WAL-Bereich und Spool-Grenzen dauerhaft persistiert; der Spool ist begrenzt und überschreitet seine Grenze nie lautlos.
- **Log-Freigabegate:** WAL-Segmente werden auf der Quelle erst nach bestätigter sicherer Ablage freigegeben; Lücken in der Logkette und ein volles Ziel blockieren die betroffenen Zielzeiten (keine Zielzeit wird behauptet, deren Kette unvollständig ist).
- **PITR-Wiederherstellung:** isolierter Restore in einem frischen Container: Basis + WAL-Replay bis zur Zielzeit (recovery_target_time), danach SQL-/Anwendungsprüfung gegen die wiedergespielten Daten. Abbruch während Basis oder Replay ergibt Fehler ohne stillen Erfolg.
- **Sicherheitsbewertung:** DB-Zugangsdaten laufen über die Container-Umgebung bzw. ein Temp-File innerhalb des Containers, nie über argv; die Ausgabe ist begrenzt; die Archive sind append-only; die Ressourcensperren (Quelle+Ziel) gelten unverändert; die Jobs bleiben am gemeinsamen Runner mit frischen Verdicts.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Konsistente Startposition je Backup; die Logkette bestimmt die wiederherstellbaren Zielzeiten; kein Backup wird als PITR-fähig ausgewiesen, dessen Kette unvollständig ist.
2. **Vertrauensgrenzen:** Die Werkzeuge laufen in digest-gepinnten Images; die Provenienz ist dokumentiert; keine Credentials in argv oder Logs.
3. **Angreifer/Fehler:** Lücken und volles Ziel blockieren betroffene Zielzeiten; Abbruch ergibt Fencing; die Spool-Grenze hebt Schutzfristen nie an.
4. **Rechte/Secrets:** Credentials über die Container-Umgebung; die Quelle bleibt append-only bis zur bestätigten Ablage.
5. **Datenerhalt:** Die Logkette wird erst nach bestätigter sicherer Ablage freigegeben.
6. **Wiederanlauf:** Der Journal-/Inspect-Fluss des gemeinsamen Runners gilt; der Replay-Abbruch blockiert ohne stillen Erfolg.
7. **Gegenmaßnahmen:** Digest-gepinnte Images, LSN/Timeline-Bindung, Spool-Grenzen, Log-Freigabegate, isolierter Container-Restore, SQL-Prüfung.
8. **Risiken:** Die Container-Ausführung ist eine neue Plattformebene (Qualifikation offen); MySQL/MariaDB folgen; keine Produktfreigabe.

## Nachweis und Freigabe

- Nativer Labortest in der VM: PostgreSQL im digest-gepinnten Container, Basis + WAL-Archivierung, PITR bis Zielzeit in frischem Container, SQL-Prüfung, Abbruch- und Lückennegative.
- Unit-Negative: unbekannte Engine, fehlende Startposition, Spool-Überschreitung, Lücken-Blockade.
- Offen: MariaDB/MySQL-Qualifikation, Container-Ausführungsqualifikation, Produktfreigabe.
