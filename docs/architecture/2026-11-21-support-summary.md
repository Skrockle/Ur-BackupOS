# AP03: Bereinigte Offline-Supportzusammenfassung

21. November 2026. Vorläufig entschieden für ein lokales CLI-Profil; Projektentwicklung, unabhängige und betriebliche Abnahme separat. [AP03/#6](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/6), SEC-008, SEC-019, REQ-OPS-003.

## Entscheidung

`urbackupos-server support-summary --dir <absoluter privater State>` gibt eine versionierte JSON-Zusammenfassung mit State-Schema, drei Audit-Auslastungszählern sowie Quoten-, Publikations- und Witness-Indikator auf stdout aus. Gegenüber einem Rohlog-/Datenbankexport verringert eine fest typisierte Allowlist die Offenlegung; gegenüber gar keiner Ausgabe werden Auditengpässe ohne Ereignisinhalte diagnostizierbar. Der vorhandene Inspektionsowner `state.OpenInspection` erhält die Eigentümer-, Sperr-, Schema- und Integritätsprüfung. Kein Zugriff auf laufend gesperrten State, kein automatischer Dienststopp, kein Netzwerk, Upload, Dateiziel oder neuer privilegierter Helper.

Auf einer bereits separat bereitgestellten, nicht vom Controller geöffneten State-Kopie: `urbackupos-server support-summary --dir <absoluter privater State>`. Eine laufende Instanz nicht für die Diagnose stoppen.

## Sicherheitsbewertung und Nachweise

- Schutzgüter: Vault-, Identitäts-, Audit-, Recovery- und Jobdaten bleiben im privaten State. Weder IDs, Pfade, Fingerprints, Schlüssel, Grants, Ereignisfelder noch Rohfehler ausgeben. Der lokale Eigentümer entscheidet außerhalb des Befehls über jede Weitergabe. Ausgabegröße ist durch feste Zahlen- und Bool-Felder beschränkt.
- Abbruch, falsche Argumente, gesperrter/beschädigter State oder Auslesefehler bleiben Fehler ohne Erfolgs-JSON; ein Schreibfehler am Ausgabestrom ist kein Erfolg. Eine fremde oder manipulierte Quelle erhält keine Sonderautorität. Kein Dateirekurs, keine fremden Backends und keine kopierten Sicherungen.
- Die Inspektion fencet keine Jobs, verändert keine logischen Daten und migriert nicht. Weder Export noch Fehler sind ein Backup-, Commit-, Recovery- oder Freigabebeleg. Keine Änderung an Restorepfad, Policy, Datenbank- oder Backupformat. Rückfall: den optionalen Befehl nicht verwenden.
- Nachweis mit synthetischen State-/Vault-Markern, exaktem Ausgabeschema, vorhandenem Auditereignis, gesperrtem oder fehlendem State und Ausgabefehler. Aggregate bleiben betriebliche Metadaten; vor einer Weitergabe bewusst prüfen. Kein allgemeiner Logsammler oder Supportbundle-Upload in diesem Profil.

## Ausgeführte Prüfung

Der Regressionstest schlug zunächst wegen des fehlenden Befehls fehl und bestand mit festem JSON-Schema und synthetischem Vault-Inhalt. Fehlender, gesperrter oder unzulässig angegebener State und Ausgabefehler wurden abgewiesen; die State-Datenbank blieb bytegleich. Auf `ur-backupos-dev` als UID 1000 mit getrenntem temporärem State: Testbinary 3/3 bestanden. Zusätzlich echter CLI-Prozess: gültiger State lieferte Format 1, fehlender State Exit 1 mit generischer Meldung auf stderr und leerem stdout. Laufender Admin-Dienst unverändert. Keine Produktfreigabe.
