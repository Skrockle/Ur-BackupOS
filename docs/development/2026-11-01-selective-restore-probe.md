# Selektiver Restore: nativer Vorvertrag

1. November 2026, #17/#14/#15. REQ-RESTORE-001/002; SEC-003/008/011/016/020. [Entscheidung für den Auswahlkatalog](../architecture/2026-11-01-restore-selection-catalog.md).

Ziel: Vor Erweiterung des privaten Whole-Root-Profils die tatsächliche Semantik des gepinnten restic 0.19.1-ubos.1 belegen. Der gemeinsame Runner, Claimowner, Vault, Zielbox und Abschlussowner bleiben die spätere Integration. Diese Probe erweitert keine produktive Fähigkeit und kein Helperprotokoll.

Nur explizites natives Opt-in, gepinnte Engine, neue private synthetische Repository-/Quell-/Zielverzeichnisse. Passwort über bestehenden FDowner, begrenzte Ausgabe und Laufzeit. Nach Sicherung Originalquelle umbenennen, niemals als Vergleichsquelle für den Restore lesen. Erwartete Inhalte vorab festlegen.

Prüfen: verankerte literale Auswahl mit Globzeichen und führendem Ausrufezeichen, keine Auswahl ähnlicher Geschwister, minimale Elternverzeichnisse samt Modus/mtime, teilweise gewählte Hardlinkgruppe, Symlink als Link ohne Verfolgung. Native Dump-Ausgabe für Verzeichnis und reguläre Datei getrennt prüfen: TAR für Verzeichnisinhalte, Rohdaten für Datei auch bei `--archive tar`. Kein TAR-Metadatenersatz und keine automatische Ausführung restaurierter Inhalte.

Quellbasis: lokale verifizierte restic-0.19.1-Quellen `cmd/restic/cmd_restore.go`, `internal/filter/filter.go`, `internal/restorer/restorer.go`, `cmd/restic/cmd_dump.go`, `internal/dump/common.go`; Context7 `/restic/restic`, offizielles `doc/050_restore.rst`. Aktuelle Masterdokumentation ersetzt keine Prüfung des Pins.

Nachweise: neue opt-in Tests unter `internal/nativelab`, tatsächlicher nativer Lauf, Go/Vet/Format. Darauf folgt der oben verlinkte Architekturvertrag für den Auswahlkatalog; begrenzte Inhaltsströme und versioniertes Helperprofil bleiben nachfolgend. Fehlende/mehrdeutige Auswahl, Symlinkdurchstieg und unbekannte Metadaten müssen vor produktivem Start abgewiesen werden. Abbruch-/Recovery-/Claimqualifikation bleibt vor Aktivierung erforderlich; diese Engineprobe erteilt keine Restore- oder v1-Freigabe. Bestehende Format-1-Helper und automatische Whole-Root-Fähigkeiten bleiben unverändert.

## Ergebnis und gemeinsamer Auswahlkatalog

Die native Probe bestätigt zusätzlich eine wichtige Grenze: nicht vorhandene Namen und eine Auswahl unterhalb eines Symlinks können Exit 0 ohne restaurierte Einträge ergeben. Exitcode und `--verify` genügen daher nicht für eine bestätigte Auswahl.

Nächster interner Baustein: bestehende begrenzte vollständige authentifizierte Nodeinventur vor unveränderter Whole-Root-Inhaltsprüfung um eine Auswahlprojektion ergänzen. Eingabe muss der bereits gemeinsamen kanonischen literalen Auswahl entsprechen; alle ausgewählten Namen und ihre Vorfahren müssen im Katalog existieren, Vorfahren müssen Verzeichnisse sein. Nur ausgewählte Einträge/Verzeichnisnachkommen und erforderliche Eltern aufnehmen, Datei-/Bytezähler neu berechnen. Keine Linkverfolgung, keine Auswahl über Präfixähnlichkeit, kein verändertes Node-/Hardlinkmetadatum. Ganze Root liefert bytegleich denselben Katalog. Die vollständige Metadateninventur behält ihre bisherigen Grenzen und verweigert auch beschädigte ungewählte Nodes; diese konservative Grenze wird nicht still gelockert.

Sicherheitsbewertung: keine neue Secret-/Claim-/Zielautorität, keine neue Engineoption oder schreibende Operation. Katalogprojektion ist kein zusätzlicher Parser und darf keine frei übergebenen Maps als authentifiziert erklären. Nur unmittelbar nach `buildRestoreCatalog` im gemeinsamen Owner aufrufen. Aktuelle Prozess-/Recovery-/Launchergrenzen verweigern weiterhin selektive Ausführung; Inhaltsstromintegration und neues versioniertes Helperprofil bleiben der folgende Block. Unitprüfungen für fehlende Auswahl, Symlinkdurchstieg, literal ähnliche Namen, minimale Union, Vorfahren und Teil-Hardlinks; bestehende Whole-Root-Nachweise gegen Regression prüfen.

## Tatsächlicher Prüfstand

Auswahlkatalog und gemeinsame Verifikationsanbindung implementiert; Ganze Root behält denselben Fingerprint. Go-Gesamttests und Vet bestanden; betroffene Katalog-/TARfälle unter Race bestanden (1,114 s). Neue native Auswahlprobe mit beiden Nichttreffern terminal bestanden (8,018 s). Abschließend dieselbe native Probe plus beide tatsächlichen automatischen Runner-/Reconciliationfälle gemeinsam unter Race terminal bestanden in **70,797 s**; davon Runnerfälle 62,62 s und Auswahlprobe 7,12 s. [Bereinigtes Prüfprotokoll](evidence/2026-11-01-selective-native-race.txt). Bestehende Engine-/Helperpins unverändert. Kein neuer vollständiger 17-Minuten-Nativlauf für die unveränderten übrigen Profile behauptet.
