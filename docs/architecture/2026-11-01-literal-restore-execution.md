# Selektive Restoreausführung am gemeinsamen Runner

## Kontext und Status

1. November 2026, Codex, #17/#14/#15. Vorläufig entschieden, unabhängige Sicherheits-/Betriebsabnahme offen. REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-001/003/006/008/011/012/016/020/021. Verwendet [nativen Vorlauf/Ablehnungsowner](2026-11-01-native-selection-preflight.md), [Schema-12-Ledger](2026-11-01-rejection-evidence-ledger.md), [Planformat 2](2026-11-01-restore-launcher-literal-v2.md) und bestehende Root-/Inhalts-/Abschluss-/Recoveryowner.

## Entscheidung und Ablauf

Nur private manifestgebundene `RestoreLiteralV2`-Runtimes mit Target-/SourceProcess-/Zielfingerprints dürfen kanonische literale Teil-Auswahl ausführen. Automatische Claims zusätzlich nur mit `RestoreJobs`; gemeinsamer `ClaimScope` erhält das explizite Profil `literal-v2`, weiterhin exakt gebunden an Policy/Ziel-ID/Digest. Ganze Root wird ebenfalls unterstützt. Kein neuer Queue-/Scheduler-/Abschlussowner; alte Whole-Root-Profile und ihre unveränderten Fähigkeiten bleiben bestehen. Registry/Scope ist keine Behauptung, dass jede syntaktisch gültige Auswahl existiert.

Vor jeder Teil-Auswahl-Zielanlage `PreflightRestoreSelection` ausführen. Fehlende Auswahl erzeugt den qualifizierten unveränderlichen Ablehnungsbeleg **ohne** Target/Start, anschließendes Inspect und gemeinsamer atomarer Resolve beenden den tatsächlichen ersten Versuch. Gültige Auswahl liefert nur Beobachtung; Target-, Punkt-, Claim-, Vault-, Start-/Launcheradmission bleiben danach erneut verpflichtend. Kein Verbrauch einer Beobachtung als Starttoken.

Teil-Auswahl verwendet ausschließlich Format 2 am ausdrücklich dafür qualifizierten gepinnten Helper. Ganze Root behält Format 1 und damit historische Planfingerprints. Alte Header, ursprüngliche Startfrist und unveränderliche Request-/Ziel-/Snapshotbindungen bleiben durch bestehenden Planfingerprint gebunden; nur erneuerbare Lease bleibt ausgeschlossen. Eigene Supervisor-/Worker-/FD-/Namespace-/Watchdoggrenzen unverändert. Kein Fallback auf alte Helper, Hostrestores oder Whole-Root bei Fehler.

Nach bestätigter Prozessruhe dieselben Rootmetadatenowner und vollständige ausgewählte Zielinventur einschließlich erforderlicher Eltern, unveränderter nativer Nodewerte/Hardlinks, erforderlicher Metadaten und exakter Dateidaten verwenden. Verzeichnisnachkommen über strenges TAR, Einzeldateien über Rohdaten/EOF, Symlinks nie öffnen. Abschluss über denselben dauerhaften Completionbeleg und ausschließlich `Store.Resolve`. Historische selektive Wiederherstellung rekonstruiert denselben Format-2-Plan aus unveränderlichem Intent/Runtimeprofil und requalifiziert unter neuer Reconcilingclaim ohne erneuten Restorestart.

## Sicherheitsbewertung

Schutzgüter und Grenzen: originale Punkte/Daten/Secrets, neue private Box, Anspruch auf Erfolg und dauerhafte Sperren. Untrusted Auswahl erst durch gemeinsame kanonische Syntax und authentifizierten Katalog prüfen; Inhaltstyp allein aus nativen Nodes. Vorhandene/fehlende/fremde Ziele, punktfremde Daten, Symlinkdurchstieg, unbekannte Metadaten, Claim-/Kontextverlust und unbestätigte Ruhe erlauben keinen Erfolg. Stale/fremde Absichten außerhalb der Fähigkeiten bleiben ohne Versuch in der Queue. Fehler nach Mutation behalten Box/Claims und globale Recoverybarriere. Bekannter Commit wird nie durch Ablehnung ersetzt.

Kein Netzwerk-/UIeingang, neue Rechte, Secretpfade oder Datenformate. Native Repo-/Runtime-/Source-/Zielguards und private Nichtstartbelege bleiben Pflicht. Native Aufnahme weiterer Plattformen, ACL-/Fremdownerprofile, Medien/Platzmangel und unabhängige Abnahmen bleiben gesonderte Gates. Ein privater Schalter allein qualifiziert keinen beliebigen Helperdigest: nur tatsächlich für Format 1/2 geprüfte neue Builds einsetzen.

## Nachweise und Rückfall

Gemeinsame Claim-/Routerfälle für explizite Profile, unveränderte Rootadmission und exakte Zielpins. Native tatsächlicher Runnerbackup, Original weg, automatische Queue mit zuerst fehlender Auswahl (failed/attempt 1 ohne Box), danach vorhandener literaler Datei-/Verzeichnis-/Linkauswahl mit unabhängiger vollständiger ausgewählter Manifest-/Hardlinkprüfung. Leeres Verzeichnis/Symlink-only und Teil-Hardlinks, Literal-/Unicode-/Globnamen prüfen. Neustart nach dauerhaftem Abschluss vor Storecommit: neue Claim prüft dieselben Daten und bindet denselben Abschluss ohne neuen Prozess/Versuch. Alte Whole-Root-/Routerpfade und Vorlauf-/Ablehnungsnegativmatrix unter Race weiter qualifizieren.

Keine zusätzliche Schema-/Backupformatmigration über den zuvor ausdrücklich eingeführten Schema-12-Ledger hinaus. Runtimeopt-in vor Init; keine stille Hoch-/Rückstufung bestehender Manifeste. Rückfall erfordert passende historische Runtime-/Helperprofile, keine Umdeutung selektiver Pläne. Öffentliche Vorschau/UI/API, vollständige Betriebs-/Plattform-/Ausfallmatrix und unabhängiger Review bleiben vor Produkt-/v1-Freigabe erforderlich. Nur neue private synthetische Rocky10-Ressourcen; kein VM-192.168.1.173-Nachweis.
