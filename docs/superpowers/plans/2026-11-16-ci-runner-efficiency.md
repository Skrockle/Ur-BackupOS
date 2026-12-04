# CI-Laufzeit und Runnerprüfung (Gitea #2, jetzt [#51](https://github.com/Skrockle/Ur-BackupOS/issues/51))

## Ziel, Grenzen und Anforderungen

REQ-OPS-001/002/004, SEC-001/003/006/008/011/018/020/021: CI-Laufzeit anhand realer Läufe untersuchen, doppelte Tests ohne Abbau der Abdeckung entfernen und eine begrenzte Runnerprüfung ergänzen. Keine Runnerprivilegien, Netzisolation, Signierschlüssel, Release- oder Appliancekonfiguration ändern. Die unabhängige Appliance-VM ist kein CI-Runner.

## Durchführung und Sicherheitsprüfung

Fast CI behält vollständige Unit-Tests, Vet, Cross-Build und dieselbe oder stärkere Race-/Browserauswahl. Ein vollständiger Race-Lauf ersetzt bereits darin enthaltene gezielte Paketläufe; die Browserprobe bleibt eigenständig. Kritische Sicherheitskomponenten erhalten vor Merge Race-Abdeckung. Auswahl über ein separat offline geprüftes Skript; unbekannte oder fehlende Änderungen bleiben vollständiger Race-Lauf. Es werden keine Secrets ausgegeben oder Tests auf Nutzdaten ausgeführt.

Die wöchentliche Runnerprobe nutzt den nachweislich von den Hardware-Runnern bedienten `ubuntu-latest`-Pool, prüft freien temporären Speicher, Go/C-Compiler und ein isoliertes Race-Minimalprogramm. Sie protokolliert lediglich Runnername, Kernel, Speicherstände und Werkzeugversionen und entfernt nur ihr eigenes temporäres Verzeichnis. Die bisherige längere Wiederholungsprobe bleibt manuell. Ein gemeinsam genutztes Label prüft nur den gerade zugewiesenen Runner; Offline-Runner und fehlende geplante Jobs benötigen externe Überwachung. Keine automatische Reparatur oder Löschung auf Runnerhosts.

## Nachweis und Rückfall

Auswahltests mit simulierten Befehlen prüfen gemischte, unbekannte, leere, kritische und Browserpfade sowie Fehlerweitergabe. Workflow-Lint und echter PR-CI-Lauf prüfen Integration; Laufzeiten und Cachetreffer sind gesondert zu messen. Bei Fehlern Änderung zurücksetzen; keine Migration, keine betroffenen Backupdaten. Ein grüner Runner-Smoketest ist keine vollständige Runner- oder Releasesicherheitsabnahme.
