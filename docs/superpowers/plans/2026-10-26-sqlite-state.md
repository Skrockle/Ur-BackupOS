# AP01: Arbeitsplan für Issue #11

Stand: 26. Oktober 2026. [GitHub-Arbeitspaket](https://github.com/Skrockle/Ur-BackupOS/issues/11), [Sicherheitsentscheidung](../../architecture/2026-10-26-sqlite-state.md).

## Ziel und Integration

Dauerhafte typisierte Metadaten für Quellen/Ziele/Policies/wartende Jobs sowie konsistente native Onlinekopie. `internal/state` wird von `urbackupos-server` über eine explizite optionale `state_dir`-Konfiguration geöffnet. CLI-Unterbefehle initialisieren einen neuen Zustand und erzeugen isolierte Zustandskopien. Keine HTTP-Schreibrechte, kein Jobstart und keine falsche Backupbereitschaft. Gemeinsames Go-Modul, Buildidentität und strikte Konfigurationsprüfung bleiben erhalten.

## Aufgaben

- [x] Agentenvorgaben um verpflichtenden Issue-/Abnahme-/Nachweisworkflow ergänzen; #11 laufend markieren.
- [x] Treiberversion/API/Transaktions-/Backupverhalten prüfen; Sicherheit und Begrenzung vor Umsetzung festhalten.
- [x] Erst Tests für Wiederöffnung, WAL/FULL, Referenzen, Atomarität, unbekannte/fremde Schemata, Pfadschutz und Instanzlock schreiben und RED beobachten.
- [x] `internal/state` mit Schema v1, privaten Pfaden/Lock und begrenzten typisierten Operationen implementieren; GREEN nachweisen.
- [x] Onlinekopie zuerst mit positiven und negativen Tests absichern: laufende Quelle, Restorevergleich, Abbruch und fehlerhaftes Ziel; keine vorhandene Ausgabe ersetzen.
- [x] CLI/Server anbinden und Status-/Konfigurations-/Wiederanlauftests ergänzen; read-only Server ohne State kompatibel halten.
- [x] Gesamt-Go-Tests, Vet, Race auf verfügbarer Plattform, Formatierung, Advisoryscan und CI prüfen; Nachweise/Restgrenzen im Issue verlinken. AP01-Abnahme auf der dokumentierten Integrationsstufe bestanden; Produkt-/XFS-/Stromausfallfreigabe bleibt getrennt offen.

## Schnittstellen und Grenzen

`Initialize(ctx, dir)` erstellt ausschließlich ein neues privates Zustandsverzeichnis. `Open(ctx, dir)` öffnet nur eine bestehende passende Datenbank. `Store.CreateSource/CreateTarget/CreatePolicy/Enqueue` schreiben validierte Metadaten; `Store.Snapshot` liest einen konsistenten begrenzten Bestand. `Store.Backup(ctx, newDirectory)` erzeugt eine geprüfte eigene SQLite-Kopie über die native Backup-API. `Store.Close` gibt Verbindung und Prozesslock frei.

Maximal 4096 Objekte pro Tabelle, IDs 1–64 ASCII-Zeichen; nur Typ-/Identitäts-/Referenzdaten. Operationen erhalten feste Höchstfristen. Datenbank maximal 64 MiB für diesen Anfangsvertrag; WAL-/Datenträgerbudget zusätzlich zu qualifizieren. Linux/macOS-Lockadapter, andere Plattformen für Statebetrieb fail-closed. Testressourcen ausschließlich selbst angelegte Tempverzeichnisse.

## Wiederanlauf/Rückfall

Keine automatische Neuanlage bei Openfehler, keine Datenreparatur oder Rückwärtsmigration. Vorgänge sind transaktional; unbekannte Commitausgänge werden nicht als Erfolg umbenannt. Fehlerhafte/neuere Schemata erhalten den Bestand. Backupabbruch veröffentlicht keinen fertigen Ausgabenamen; unbekannter Flushausgang ergibt einen Fehler und erhält Diagnoseartefakte. Restore erfolgt in einem neuen isolierten Verzeichnis; Jobs bleiben wartend, AP02 muss vor Ausführung abgleichen.

## Ausführungsnachweise

Lokaler Stand Linux amd64, Go 1.27.3: `internal/state` zuerst RED wegen fehlender Typen/Funktionen, anschließend GREEN; CLI-/Serveranbindung ebenfalls zuerst RED. Die Schema-/Referenz-/WAL-/FULL-/Lock-/Backupfälle sind echte SQLite-Integrationen mit synthetischen Tempdaten.

16 Top-Level-Tests im Statepaket einschließlich eines nur im Kindprozess aktiven Crashhelpers: bestätigte Daten nach Prozessende erhalten, offene Transaktion verworfen; Onlinekopie in getrenntem Verzeichnis wieder geöffnet und inhaltlich mit dem committed Metadatenbestand verglichen. Aktiver Backupabbruch beendet die native Backuptransaktion und verwirft Teilzustand. Ein mit nativem SQLite-Seitenlimit erzeugtes `SQLITE_FULL` am isolierten Backupziel veröffentlicht keine Kopie und erhält die gesunde Quelle. Keine Hostplatte gefüllt. Read-only-Schreibfehler, Objektlimit, DDL-Rollback, falsches/neueres Schema, fremde Datenbank, andere Seitengröße, Pfad-/URIzeichen und Konkurrenz geprüft. Abschließender Review reproduzierte einen zu weit gefassten Elternpfadvertrag: neuer Negativtest unter nicht vertrauenswürdig beschreibbarem Elternverzeichnis zunächst RED, nach Vorfahrenprüfung vor Erstellung GREEN.

`go test -count=1 ./...`, `go vet ./...`, Formatierung und Diffprüfung lokal bestanden. Native CLI-/TLS-Serverintegration mit optionalem Zustand bestanden; Zustand wird nur als Objektsummen sichtbar und macht `/readyz` nicht grün. Server für Windows amd64 und macOS arm64 crossgebaut; Statebetrieb unter Windows bleibt ausdrücklich gesperrt. Lokaler Advisoryscan mit gepinntem `govulncheck v1.9.0`: 0 betroffene aufgerufene Funktionen und 0 importierte Pakete; ein bereits bekannter Hinweis in einem nicht importierten Modulteil bleibt getrennt ausgewiesen.

Auf dieser VM fehlen weiterhin `make` und C-Compiler/CGO; direkte Go-Befehle verwendet, Raceprüfung erfolgt in GitHub-CI. Geänderte Markdownverweise, SVG-XML und BSD-Lizenz gegen das gepinnte Modul geprüft. Reale Stromausfall-/XFS-/Produktfreigabe, vollständiges verschlüsseltes Recoverybundle und unabhängiger Sicherheitsreview sind Folgeabnahmen AP20/AP21, keine behaupteten AP01-Testresultate.

Finaler Codenachweis: Implementierung `2e34d7e21aa032dc577c6ddb404a0ded1bd77deb`, Elternpfadregression und finaler Stand `91f5c7c3dda8074a65c6fa4d9fcd35a58f77e0b1`. [CI 40412112685](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40412112685) bestätigt exakt diesen finalen Commit: alle acht Jobs erfolgreich, einschließlich Linux-/macOS-Race, nativer Tests auf Linux/macOS/Windows, Fuzz-/Format-/Advisoryprüfung, bestehender Cross-Builds, Gate und Entwicklungspublisher. Stateintegration wurde nativ auf Linux/macOS geprüft; unter Windows bleibt Statebetrieb gesperrt und die betreffenden Tests übersprungen. Der lokale Server meldet den finalen Commit und `modified=false`; auch Servercrossbuilds für Windows amd64 und macOS arm64 bestehen. Der veröffentlichte Entwicklungssatz bleibt Checker/Updater und enthält den Server weiterhin nicht.
