# Separat gepinnter Launcher für literale Restoreauswahl

1. November 2026, #17/#14/#15. [Architektur/Sicherheitsvertrag](../architecture/2026-11-01-restore-launcher-literal-v2.md). REQ-ARCH-002, REQ-RESTORE-001/002; SEC-003/006/008/011/012/016/020.

Privates `RestorePlan.Format=2` akzeptiert gemeinsame kanonische minimale sortierte literale Auswahl. Native Argumente bleiben fest, ergänzt ausschließlich um absolut verankerte escaped `--include`-Werte. Ganze Root bleibt ohne Includes. Format 1 verweigert weiterhin Teil-Auswahl; historische Formate/Bedeutung und bisherige Runtimepins werden nicht still erweitert. Supervisor, Feed und Worker verwenden denselben Decoder und bestehenden Watchdog; keine neue Secret-/Start-/Claimbefugnis.

## Tatsächliche lokale Builds und Proben

Neue private lokale Entwicklungsdateien, keine signierten Releaseartefakte und kein automatischer Ersatz vorhandener Helper:

| Datei unter privatem Entwicklungs-Backendroot | SHA256 |
| --- | --- |
| `urbackupos-source-exec-literal-v2-dev` | `6316e1b3e192619d6df1c0f9f42f9ba75d23996a77b0b55890e7d2c25839f3fb` |
| `urbackupos-source-exec-literal-v2-race` | `eafc49714d88208cd636870d58d54dde442fca160ca2db669d5a7370bc51f18d` |

Mit vorhandener Go1.27.3-Werkzeugkette aus 26f237d plus damaligem dokumentiertem Quellpatch gebaut, jeweils `-trimpath`; Racebuild mit der vorhandenen Zig-CC-Werkzeugkette. Neue Dateien auf 0700 gesetzt. Der erste Probeaufruf wurde vor Prozessstart korrekt verweigert, weil `go build` zunächst 0755 erzeugt hatte; private Dateirechte korrigiert, Produktprüfung unverändert. Das ist ein Fixture-Setupfehler, kein funktionaler Decoder-RED und kein Restorelauf.

Explizite Qualifikation zusätzlich mit `URBACKUPOS_NATIVE_RESTORE_LITERAL_V2=1`. Fehlende explizite Engine-/Helperpins oder Laborparent bei gesetztem Zusatzopt-in führen zu Fehler statt stiller Skipfreigabe. Die normale native Matrix verwendet weiterhin die bisherigen Helperpins und aktiviert dieses neue Profil nicht automatisch.

- Decoder-/Argumenttests bestanden: kanonische Format-2-Auswahl, literal escaped Sonder-/Negationszeichen, keine neuen freien Optionen; Format-1-Teil-Auswahl, unbekannte Version, Traversal, Duplikate, nicht minimale/unsortierte Auswahl und Kontrollzeichen verweigert.
- Native Entwicklungsprobe auf Rocky10: tatsächlicher Format-1-Ganzwurzelrestore (269 unabhängige Manifesteinträge) und Format-2-Teil-Auswahl (5 Einträge) gemeinsam terminal **10,374 s PASS**. Originalquelle jeweils nach Sicherung nicht verfügbar, gewählte Ordner-/Dateinamen mit Glob-/Negationszeichen, Geschwister ausgelassen, Teil-Hardlink und Symlink erhalten, Repository unverändert und nativer Datencheck bestanden.
- Native Racematrix desselben neuen Helpers: Format-1-Positiv, acht bestehende Bindungs-/Ziel-/Secret-/Start-/FD-Ablehnungen, zwei tatsächliche Stop-/Leaseproben und Format-2-Positiv gemeinsam terminal **62,246 s PASS**. [Bereinigter tatsächlicher Auszug](evidence/2026-11-01-literal-v2-launcher-race.txt). Pflicht-Namespace-/Cap-/Watchdog-/Quieszenzschutz unverändert.
- Go-Gesamttests, Vet, Sourceexecpaket unter Race (1,029 s) und Windows/amd64-/macOS/arm64-Builds bestanden. Anschließend nur zusätzliche Test-Opt-in-Guardprüfung, keine produktive Helpercodeänderung.
- Finaler nativer Nachlauf mit demselben neuen Racehelper und dem aktuellen Controller inklusive POSIX-Dumpkorrektur: Format-2-Prozessprobe plus beide tatsächlichen gemeinsamen Whole-Root-Runner-/Reconciliationfälle terminal **65,476 s PASS** (Helperprobe 5,07 s, Runnerfälle 59,37 s). Gemeinsamer Sourcebackup-/Vault-/Store-/Abschluss-/Recoverypfad funktioniert damit auch mit dem neuen Helper; kein selektiver Controllercommit daraus. [Finaler Beleg](evidence/2026-11-01-literal-v2-runner-final.txt).

## Weiterer Anschluss und Freigabegrenze

Der Controller erzeugt weiter Format 1; Claim-/Prozess-/Recoveryadmission bleibt Whole-Root. Selektive Jobausführung nicht aktiviert. Der neue Helper bestätigt Prozessfakten und weder vorhandene Auswahl noch vollständige Ziel-/Inhalts-/Metadatenprüfung oder atomaren Storeerfolg. Native Nichttreffer können weiterhin Exit 0 liefern.

Nächster Block: ausdrücklich gepinntes selektives Runtimeprofil, gemeinsamer authentifizierter Auswahlkatalog **vor** Ziel-/Startadmission, Format-2-Plan bis zum bestehenden Inhalts-/Root-/Abschlussowner durchreichen, passende gemeinsame Claimfähigkeit und historische Recovery ohne Original qualifizieren. Fehlende/teilweise Auswahl, Abbruch und unvollständige Journale dürfen keinen Erfolg oder Wiederholungsstart begründen. Öffentliche Vorschau/UI/API, weitere Metadaten-/Plattform-/Betriebsnachweise und unabhängige Abnahme bleiben offen. Kein VM-192.168.1.173-Nachweis und kein Paket-/v1-Abschluss.

Dabei zusätzlich zu lösen: Der bestehende Runner verschiebt bestätigte nicht gestartete Versuche ohne Verlust von Versuchen zurück in die Queue. Eine dauerhaft fehlende Dateiauswahl darf dadurch keine endlose Vorprüfschleife erzeugen. Vor selektiver Aktivierung braucht es einen belegten endgültigen Ablehnungspfad vor Start, der von unbekanntem Ausgang und zeitweiligem Defer unterschieden wird; kein gefälschtes `NotStarted=false` und kein vorzeitiger Zielstart als Umgehung.
