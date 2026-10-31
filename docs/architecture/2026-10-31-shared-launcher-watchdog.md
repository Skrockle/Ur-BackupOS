# Gemeinsame native Launcherüberwachung

31. Oktober 2026, #15/#17 mit #14; Ergänzung zu [Source-Launcher](2026-10-30-source-launcher.md) und [Restorezielbox](2026-10-31-restore-target-box.md). Entwicklungsentscheidung; keine Produktfreigabe. REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001; SEC-006/010/012/016/020/021.

## Entscheidung und Arbeitsvertrag

Vor dem produktiven Restorelauncher werden die bereits qualifizierten Heartbeat-/Prozess-/Belegregeln des Source-Launchers als gemeinsamer interner `processwatch`-Baustein verwendet. Keine zweite Implementierung von Leases, Heartbeats, Prozesswait oder Quieszenz. Das neue Paket importiert weder State/Vault/PKI/age noch Quell-/Zielregistrierung. Der tatsächliche Launcher bleibt alleiniger Ersteller des gepinnten Kindes, der Descriptorrollen und der privaten Workeransicht. Fachpläne und Quellen-/Punkt-/Zielqualifikation verbleiben beim jeweiligen Owner.

Gemeinsam sind strikt begrenzte Frame-/Heartbeatdaten, monotone Maximal-/Heartbeat-/Leasefristen, unveränderte Sequenz-/Executionbindung und der unabhängige private Supervisorbeleg. Laufender Prozess wird nach Startfensterende nicht abgebrochen; diese Frist bleibt beim tatsächlichen Startowner und im Worker. Ein Controller-/Pipeverlust, falscher Heartbeat, abgelaufene Lease oder Maximalzeit bewirkt begrenzten Prozessgruppenabbruch und genau einen Wait. Nur bestätigter Wait plus GroupQuiet kann Quieszenz melden. Timeout oder fehlender Beleg erteilt keine Freigabe zum Unlock/Retry/Commit.

Source-Planformat, Heartbeat-/Receiptbytes, Descriptorrollen und Agenten-/Claim-/Secretverträge bleiben unverändert. Der Source-Launcher verwendet denselben gemeinsamen Monitor. Danach wird ein eigener Restoreaufruf des gemeinsamen gepinnten Launcherprogramms mit dem bereits geprüften `restoreview` vor Landlock angeschlossen; kein Copy/Paste-Controller und kein Aufruf von Enter im Serverprozess. Ein Supervisorbeleg bleibt ein Prozessnachweis, kein unabhängiger Backup-/Restoreabschluss.

## Sicherheitsbewertung

Schutzgüter sind laufende Jobs, Secrets, Locks, vorhandene Punkte und isolierte Teilziele. Neue Vertrauensgrenze entsteht nicht: ein interner Monitor erhält ein bereits vom tatsächlichen Launcher erstelltes Kommando und kontrollierte begrenzte Frames, keine frei wählbaren Netzwerkkommandos. Er besitzt keine Start-/Secret-/Commitautorität. Gemeinsame Parametervalidierung verweigert ungültige Execution-/Zeitgrenzen vor Prozessstart. Rückfall auf doppelte alte Überwachung oder gelockerte Fristen wird verworfen.

Fehlerfälle: geschlossenes/übergroßes/mehrdeutiges Kontrollframe, falsche Execution/Sequenz, Lease-Rücklauf/zu lange Verlängerung, überholte Uhr, Ausgabe-/Waitverlust, Kindstartfehler und Nachkommen. Callbackende ohne bestätigte Quieszenz darf keine Schutzlocks lösen. Betriebssystemprozesse und Descriptorbesitz bleiben beim nativen Owner; nicht unterstützte Plattformen bleiben gesperrt.

## Ausführung und Nachweise

Vorhandene Source-Parser-/Receipt-/Heartbeat-/Startfenster-/Feedtests beibehalten; gemeinsame Grenztests und echte Kindprozess-/Abbruch-/Waitfälle ergänzen. Gepinnten Source-Launcher neu bauen, Dependencygraph gegen Controller-/Vaultabhängigkeiten prüfen, tatsächliche native Source-/Watchdog-/Receipt-/Servermatrix mit neuem Digest wiederholen. Go/Vet/Race/Crossbuild getrennt von Plattformfreigabe führen. Ausschließlich neue private synthetische Fixtures, keine Produktionsdaten/Geräte/Hostaktionen.

Keine Schema-, Runtimebundle- oder Backupformatänderung. Bei fehlerhaftem Launcherbuild nicht starten; alte geprüfte Artefakte bleiben unverändert, bis neue Nachweise vorliegen. Unabhängiger Review, vollständiger Restoreprozess/-abschluss und alle übrigen v1-Gates bleiben offen.

Dieser eigene Restoreaufruf ist anschließend implementiert: [Entscheidung](2026-10-31-restore-launcher.md), [Nachweis und Grenzen](../development/2026-10-31-restore-launcher.md). Gemeinsamer Supervisor/Beleg/Watchdog, keine zweite Controllerimplementierung.
