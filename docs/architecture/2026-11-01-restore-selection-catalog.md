# Authentifizierter Auswahlkatalog im gemeinsamen Restoreowner

## Kontext und Status

1. November 2026, Codex, #17/#14/#15. Vorläufig entschieden; unabhängige Produkt-/Sicherheitsabnahme offen. REQ-ARCH-002, REQ-RESTORE-001/002; SEC-001/003/008/011/012/016/020. Präzisiert den [nativen Inhaltsowner](2026-10-31-restore-content-verification.md). [Teilplan und tatsächliche Engineprobe](../development/2026-11-01-selective-restore-probe.md).

Native Auswahl ohne Treffer kann erfolgreich enden. Ein Exitcode bestätigt weder Existenz noch vollständige Wiederherstellung der angeforderten Namen. Eine selektive Zielinventur muss außerdem erforderliche Eltern und teilweise gewählte Hardlinkgruppen korrekt berücksichtigen.

## Optionen und Entscheidung

Whole-Root allein erfüllt die selektive v1-Anforderung nicht. Native Glob-/TARausgabe als Katalogersatz verliert Pflichtmetadaten und kann eine leere Auswahl falsch bestätigen. Gewählt: bestehende begrenzte authentifizierte vollständige Nodeinventur, anschließend interne Projektion auf kanonische literale Auswahl plus notwendige Eltern. Gemeinsame `literalpaths`-Regeln verwenden; fehlende Namen und nichtverzeichnisartige Vorfahren verweigern. Native Nodewerte unverändert erhalten, Byte-/Dateizähler für die Auswahl neu berechnen, vollständige Metadatenlesekosten im Baumzähler behalten. Ganze Root behält exakt denselben Katalogfingerprint.

Die gemeinsame Verifikation ruft diese Projektion unmittelbar nach `buildRestoreCatalog` auf. Aktuelle Launcher-/Prozess-/Recovery-/Claimprofile erlauben weiterhin nur ganze Root; die Änderung aktiviert keinen selektiven Job. Spätere getrennte Datei-Rohdaten-/Verzeichnis-TARströme und ein versioniertes gepinntes Helperprofil sind erforderlich. Metadatenbudget bleibt wie bisher; keine Durchsatzzusage, zusätzliche Abhängigkeit oder Kostenaktion.

## Sicherheitsbewertung

Schutzgüter sind Backupdaten, erforderliche Metadaten, Zielinventur und Abschlusswahrheit. Fremde Backupdateinamen und gespeicherte Auswahl bleiben untrusted. Nur der bestehende authentifizierte Katalogowner liefert den Eingang; die Projektionsfunktion ist weder allgemeiner Mapparser noch Rechte-/Start-/Secretbefugnis. Sie liest keine Quelle oder Symlinkziele und verändert keine Daten. Literal ähnliche Geschwister bleiben ausgeschlossen, Symlinkvorfahren werden verweigert, zulässige Auswahl muss vorhanden und bereits minimal/sortiert sein. Bestehende Mengen-/Tiefe-/Metadaten-/Datenlimits und Kontextabbruch gelten weiter.

Vollständige Metadateninventur bleibt konservativ verpflichtend, auch wenn ein ungewählter Node beschädigt oder nicht unterstützt ist. Die Alternative einer selektiv begrenzten Bauminventur würde zusätzliche Fehler-/Hardlink-/Budgetregeln brauchen und wird in diesem Block nicht eingeführt. Auswahlprojektion begründet keine neue erfolgreiche Inhaltsprüfung; native Streams und tatsächliche Ziel-FDs bleiben verpflichtend. Claim, Locks, Vault, Commit und Recovery ändern sich nicht. Fehler konsumieren keine zusätzliche Berechtigung und lösen keine Sperren.

Browser, Netzwerkagent, Helper, USB/S3, Updatequelle und Schlüsselbesitz werden durch die reine interne Katalogprojektion nicht verändert. Keine Root-/Mount-/Hostrechte und keine zusätzlichen Secrets. Backupformat und gesunde Kopien bleiben unverändert; keine Bereinigung oder Wiederholung aus unsicherem Zustand. Restore ohne Quelle bleibt über den bestehenden authentifizierten Punkt möglich.

## Nachweis und Freigabe

Unitfälle prüfen literale Namen, Verzeichnisnachkommen, notwendige Eltern, Teil-Hardlinks bei unveränderten Nodes, fehlende Namen, Symlink-/Dateidurchstieg, unkanonische Auswahl und Abbruch; Ganze Root muss denselben Fingerprint behalten. Reale synthetische Rocky10-Engineprobe bestätigt native Semantik bei abwesender Originalquelle. Bestehende automatische Whole-Root-/Reconciliationfälle unter Race prüfen die tatsächliche unveränderte Abschlussintegration.

Keine Schema-/Manifest-/API-/Helper-/Backupformatmigration. Rückfall auf bisherigen Whole-Root-Code benötigt keine Datenkonvertierung. Öffentliche selektive Freigabe bleibt bis Inhaltsstrom-/Launcher-/Claim-/Recovery-/Fehlerqualifikation gesperrt; unabhängiger Review und plattformspezifische Nachweise bleiben offen. Kein Nachweis für 192.168.1.173 oder v1-Abschluss.
