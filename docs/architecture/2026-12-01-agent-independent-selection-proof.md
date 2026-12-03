# AP05: Unabhaengiger Abgleich des Agenten-Dateiumfangs

## Kontext und Status

1. Dezember 2026, Hermes, vorlaeufig entschieden. Gitea #8; REQ-ARCH-002, REQ-CLIENT-001/002, REQ-JOB-001, SEC-006/008/011/012/017/018. Der [bisherige Beobachtungsvertrag](2026-11-30-agent-completion-evidence-contract.md) beweist keine erwartete Dateiauswahl. Ein natives Ergebnis mit korrekten Tags und Agentenmeldung `ended` kann einen unvollstaendigen Baum enthalten. Die [Quarantaene](2026-11-24-agent-completion-containment.md) bleibt bestehen.

## Optionen und Entscheidung

- Nur Agentenstatus oder erwartete Inhalte aus demselben Agentenreport ableiten: verworfen, gemeinsame Herkunft. Vergleich mit demselben gesicherten Baum als Soll: verworfen, tautologisch. Warten bzw. fehlende Locks sind kein Inhaltsbeleg.
- Gewaehlt fuer diesen Teil: isolierter, schreibfreier Soll/Ist-Abgleich am vorhandenen restic-Verifikationsowner. Das Soll muss vom vertrauenswuerdigen, getrennten Produktowner aus einer unveraenderlichen Quellsicht stammen und wird im Labor vor Backup unabhaengig vorgegeben. Noch kein Produktionslieferant. Format 1 bindet Instance, Job, Execution, Policy, Source, Repository und native Repository-ID; kanonische relative Eintraege enthalten Typ, Dateigroesse und SHA-256 der regulaeren Daten, bzw. Linktext. Verzeichnisse sind explizit enthalten. Vergleich ist exakt, kein Subset. Die gesicherte Quelle wird ueber den vorhandenen validierten nativen Baum gelesen, die Daten ueber einen begrenzten nativen TAR-Stream. Wiederverwendung des Baumparsers und der TAR-Pruefung; keine eigene restic-/Kryptoimplementierung.
- Schnittstellen: `internal/restic/agent_completion_selection.go` als ausschliesslich lesender interner Baustein; nativer Positiv-/Negativlauf in `internal/nativelab/agent_completion_test.go`. Zunaechst nur gepinnter lokaler restic-Pfad und fest begrenztes kleines Testprofil (1024 Eintraege, 64 MiB logische Dateidaten, 512 KiB aufsummierte Pfad-/Linktextbytes), keine stillen Teilpruefungen. Kein Callback, HTTP-Endpunkt, Aktivierung oder zweite Commitautoritaet.

## Sicherheitsbewertung

1. Dateiumfang, Daten, behauptete Job-Erfolge, Schluessel und Restorepunkte bleiben geschuetzt. Die Beobachtung enthaelt nur Snapshot- und Soll-Digest, keine Pfade, Daten oder Passwortwerte.
2. Agent, Snapshot-/Native-Ausgabe und Agentenstatus gelten als untrusted. Kein Soll aus diesem Weg. Das Labor uebergibt ein eigenes Soll, belegt aber keine unabhaengige Herkunft in Produktion. Root-/Agentkompromittierung wird nicht durch `ended` oder einen Hash geheilt.
3. Fehlender, zusaetzlicher oder falscher Eintrag, geaenderte gleiche Dateilaenge, Fremdclaim, Abbruch, native Locks oder veralteter Snapshotdigest liefern keinen validen Abgleich. Bei unbekanntem Zustand gibt es kein Unlock, Retry oder Ersatzresultat.
4. Kein neuer Schluesselbesitz: gemeinsamer Vault, exakt gebundene lesende native Befehle, frischer Claim; keine neuen Geraeterechte oder ungebundenen Argumente. Alle Pfade sind begrenzt und werden nicht als Shelltext verwendet.
5. Kein SQLite-/Profil-/Backupformatwechsel und kein Schreiben in das Repository ausser gewoehnlichen kurzlebigen nativen Leselocks. Der vorhandene State-/Restoreowner bleibt unveraendert. Ein Absturz im Abgleich kann keinen neuen Punkt freigeben.
6. Bestehende Punkte bleiben unveraendert. Der native Vergleich beweist weder Produkt-Restore noch die Wiederherstellung fremder Eigentumer oder aller Metadaten; diese werden nicht aus dem Inhaltsdigest abgeleitet.
7. Feste Limits, defensiver Snapshot des Solls, strikte Pfad-/Typgrenzen, Claims, Rohdigest und Locks nach dem Lesen pruefen. Kein agentschreibbarer Ersatzbeleg.
8. Vor Betriebsfreigabe offen: unabhaengiger Snapshot-/Sollproducer, unabhaengiger Prozessendbeleg, versionierte dauerhafte ans native Repository und laufende Execution gebundene Publikation, Recovery/atomare Admission und Produkt-Restore. Kein Uebernehmen historischer Punkte durch Wiederholung dieses Abgleichs.

## Nachweis und Freigabe

Funktionsnachweis: echter restic-Punkt mit erwarteter Auswahl; zweiter echter Punkt mit fehlender Datei trotz passender Ausfuehrungs-Tags und `ended`; Abweichung gleicher Laenge, Sonder-/Fremdpfad, Budget und kausale Abbruchgrenze separat pruefen. Nur isolierte synthetische Fixtures. Kein Rollout, keine automatische Freigabe. Teilvertrag und Tests muessen vor dem Anschluss an den Produktabschluss bestehen.
