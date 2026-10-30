# Lokale Backups im Serverdienst

AP04 #14 / AP05 #15, 31. Oktober 2026. [Entscheidung und Sicherheitsprüfung](../architecture/2026-10-31-managed-local-jobs.md). REQ-ARCH-002, REQ-JOB-001/003; SEC-006/008/011/012/019/020/021. Entwicklungsintegration, keine Produktfreigabe.

## Verhalten

Der bestehende Server kann einen ausdrücklich privat provisionierten lokalen SourceProcess-restic-Adapter und den gemeinsamen Runner besitzen. Ein Store, eine Planung, eine Claim-/Pool-/Lastadmission, derselbe Vault und derselbe unabhängige native Abschlussnachweis. Vor HTTP-Annahme müssen vollständige Startinventur und initiale Planung erfolgreich sein. Die interne Runnerbarriere verändert weder `/readyz` noch die Produktfreigabe.

Ein unerwartetes Runnerende stoppt HTTP kontrolliert. Bei normalem Abbruch werden Runner und Adapter vor dem Store geschlossen. Kann das Adapterende nicht bestätigt werden, bleibt der Store geöffnet und gesperrt; ein Timeout gibt keine Locks oder Erfolg frei. Ein erneuter Close kann nach tatsächlichem Callbackende den Store schließen. Überlebende native Prozesse bleiben durch die bisherigen Guards und Reconciliationzustände geschützt.

Die vorhandene private Server-JSONkonfiguration akzeptiert optional `local_jobs`. Benötigt werden `binary`, `runtime_directory`, `vault_identity`, `bindings`, `source_process`, `workers` und `operation_millis`; optionale `lease_millis` und `recovery_millis` verwenden bei 0 die bestehenden Runnerdefaults. Grenzen: 1–8 Worker, Gesamtfrist 1 ms bis sieben Tage, explizite Lease 1–600 Sekunden, Recovery bis fünf Minuten. Zeitwerte werden vor der Durationumrechnung geprüft. `vault_identity` ist der private Dateipfad, kein privater Schlüssel im JSON.

`source_process` und die Bindungen entsprechen dem [vorhandenen privaten Source-Runnerprofil](2026-10-30-source-runner-owner.md). Der Server öffnet ausschließlich bereits initialisierte und gepinnte Runtime-/Sourcebundles. Es gibt keine automatische Runtime-/Schemamigration und keinen neuen öffentlichen Start-/Grantendpunkt. Managed identities und aktiver State sind erforderlich; Recoveryadministration lässt diesen Jobowner nicht zu. Die erstmalige auditiert provisionierte Einrichtung bleibt ein eigener Implementierungsschritt; eine private Testkonfiguration ist kein fertiger Installationsablauf.

Alle Quell-/Repository-/Runtime-/Scratch-/Profilwurzeln werden gegen TLS-/Witnessdateien und Receiververzeichnisse geprüft. Nicht kanonische Pfade sind unzulässig. Gleichzeitig eingerichtete Receiverbindungen müssen disjunkte Source- und Repositoryobjekte verwenden. Der Worker erhält keine neuen Trust-/Journal-/Storefähigkeiten.

## Tatsächliche Nachweise

Rocky10 192.168.1.119, Linux/amd64, Go 1.27.3; ausschließlich synthetische Daten und ausdrücklich isolierte lokale Verzeichnisse. Separate VM 192.168.1.173 unverändert ohne Zugang oder neuen Testnachweis.

- Echter mTLS-Server mit demselben dauerhaften Store, Sourceprofil, gepinntem Launcher und restic: Job angenommen, Vault-/Runner-/Prozess-/Commitpfad ausgeführt und Status über authentifiziertes HTTP gelesen. `/readyz` bleibt 503. Nach kontrolliertem Dienstende lässt sich der Store wieder öffnen; Originalquelle wird entfernt und der bestätigte Snapshot in ein neues Ziel wiederhergestellt. 264 Manifesteinträge stimmen überein. Gezielter nativer Lauf: 11,335 Sekunden, bestanden.
- Derselbe native Test verwirft vorher eine Serverkonfiguration, deren privater TLS-Schlüssel in der Backupquelle liegt. Kein Jobstart aus dieser Konfiguration.
- Echter negativer Serverlauf mit einem ausdrücklich falschen privaten Programmbinding: Der fehlende Prozessbeleg beendet den Dienst ohne externen Abbruch. Dauerhaft genau ein Versuch, Zustand reconciling, keine Erfolgsreferenz. Nach gejointen Callbacks lässt sich der Store wieder öffnen. Gezielter abschließender nativer Positiv-/Negativlauf zusammen: 17,798 Sekunden, bestanden.
- Modelltests: HTTP-Accept bleibt vor blockierter Inventur geschlossen; erfolgreich abgeschlossene Inventur öffnet die Barriere. Ausschließliches Beenden des Runnerkontexts bei weiter lebendem Serverkontext erzwingt Serverfehler und kontrolliertes Adapter-/Storeende. Fehlgeschlagene Inventur veröffentlicht kein Ready.
- Einmaliger Ownerstart, Start nach Close, begrenzte Fristen einschließlich Durationoverflow und fehlendem SourceProcess sowie Servertrust unter jeder Workerwurzel und nicht kanonische Quellpfade werden geprüft.
- Unbestätigtes Adapterende lässt den Store offen; erst bestätigtes Ende und erneuter Close schließen ihn. Das ist ein Modellnachweis des Lebenszyklus, kein realer Hardware-/Killnachweis.

Gepinnte externe Engines und Launcher aus dem vorherigen [Source-Runnernachweis](2026-10-30-source-runner-owner.md) unverändert; keine neuen Fremdmodule. Go-Gesamttests, Vet, Race der betroffenen Server-/Runner-/Adapterpakete und Crossbuilds Windows/amd64 sowie macOS/arm64 bestanden. Der abschließende native Positiv-/Negativlauf bestand zusätzlich unter Race in 20,472 Sekunden. Crossbuilds sind keine Windows-/macOS-Backupfreigabe. Die vollständige native Racematrix bestand in 316,638 Sekunden, einschließlich der bestehenden mTLS-/Append-only-/Vault-/Migrations-/Abbruch-/Wiederanlauf-/Source-/Restoreprüfungen.

Bereinigte Protokolle: [Go-Gesamttests](evidence/2026-10-31-managed-jobs-go.txt), [betroffene Race-Pakete](evidence/2026-10-31-managed-jobs-race.txt), [abschließender nativer Lauf](evidence/2026-10-31-managed-jobs-native-final.txt) [abschließender nativer Racelauf](evidence/2026-10-31-managed-jobs-native-final-race.txt) und [vollständige native Racematrix](evidence/2026-10-31-managed-jobs-native-race.txt). Die vollständige Matrix wurde vor der zusätzlichen negativen Serverprobe kompiliert; deren finalen Teststand belegt der separate abschließende Lauf. Seitdem keine Produktcodeänderung.

## Offener v1-Umfang

Kein öffentlicher Remoteagentendienst, keine vollständige UI-/Installationsprovisionierung oder Restoresteuerung aus dieser Integration ableiten. Breitere Quellauswahl, privilegierte Konsistenzprofile, Linux-/Windows-/QNAP-/Unraid-/App-/DB-/Medien-/S3-/Hardware-/Energiequalifikation und unabhängige Sicherheits-/Betriebsabnahme bleiben offen. GitHub-CI war zuletzt durch Kontozahlungs-/Ausgabenlimits vor Ausführung gesperrt; keine Kostenänderung und keine Freigabe daraus. AP04/AP05 und v1 bleiben offen.
