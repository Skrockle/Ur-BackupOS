# Unprivilegierter lokaler Quelllauncher

AP05/#15 mit AP03/#13 und AP04/#14; REQ-CLIENT-001/002, SEC-006/008/011/016/017/018. 30. Oktober 2026, Projektentwicklung, vorläufige Entscheidung. Eigener Go-Prozess mit unabhängigem Supervisor für das bereits ausdrücklich gewählte Live-Dateiprofil; kein privilegierter Freeze-/Snapshothelper und keine öffentliche Backupfreigabe.

## Datenfluss und Entscheidung

Ein bloßes exec kann nach einem Agentenhänger keine eigene Lease-/Heartbeatfrist überwachen. Gewählt wird daher ein kleiner Supervisor mit getrenntem Engine-Worker im selben Programm. Der gemeinsame `nativeexec`-Owner startet den gepinnten Launcher mit festen Deskriptorrollen. Initiale JSON-Zeile enthält nur Profil, lokale Bindung, bestehendes Offer und feste maximale Laufzeit. Weitere begrenzte Zeilen enthalten Execution, Sequenz und bestätigte Lease. Keine freien Kommandos, Secretwerte, Backend-URLs oder Hooks. Der Launcher arbeitet ausschließlich lokal und ohne Root/effektive Capabilities.

FD3 Launcher, FD4 gepinntes restic, FD5 Passwort-Lesepipe, FD6 gehaltene Sourcewurzel, FD7 lokales Repository, FD8 private Runtime, FD9 Steuer-Lesepipe, FD10 bestehender Runtimeguard. Stdineingang ausschließlich `/dev/null`, Ausgänge ausschließlich Schreibpipes. Vor exec werden unbekannte FDs auf close-on-exec gesetzt; Launcher-/Plan-FDs geschlossen. Nur Engine, Passwort, Verzeichnisfähigkeiten und Guard verbleiben gezielt. Geprüfte Binärdateien, private Verzeichnis-/Guardrechte und derselbe Runtimeguard sind Pflicht.

Der Supervisor begrenzt das Warten auf den initialen Steuerframe und ausbleibende Heartbeats auf fünf Sekunden. Er prüft vollständige Bindung, monotone Sequenz und nicht rückläufige Lease, eine monotone Leasefrist sowie feste Gesamtlaufzeit (höchstens sieben Tage). Er löst keine Storelocks. Pipeverlust, ungültiger Frame, Signal oder Fristablauf beendet die eigene Workerprozessgruppe, wartet und prüft deren Ende. Bei Supervisor-/Agentenverlust greift zusätzlich Linux-parent-death-SIGKILL; unbekannte Ergebnisse bleiben zur späteren Reconciliation gesperrt. Ununterbrechbare Kernel-/Datenträger-I/O ist dadurch nicht als zeitlich behoben nachgewiesen.

Der Worker akzeptiert ausschließlich den eigenen Supervisor als Elternprogramm, prüft die FDs und feste Enginepin erneut, bindet Rootpfad an den gehaltenen Descriptor und aktiviert die [Kernelgrenze](2026-10-30-source-process-boundary.md) unmittelbar vor direktem exec. Native Auswahl verwendet den kanonischen Profilroot mit literalen relativen Namen; ein späterer Roottausch kann damit nicht zum Lesen einer Ersatzquelle berechtigen. Literale Ausschlüsse werden für die gepinnte restic-Patternsemantik escaped. Volle Rootauswahl `.` ist möglich, ohne einen nackten Procfs-Link als Quellverzeichnis auszugeben.

## Sicherheitsprüfung und Grenzen

Parent und FD-Provisionierung sind vertrauenswürdige lokale Owner, keine zusätzliche Rootvertrauensdomäne. Dieser Launcher erweitert keine Unix-Leserechte und besitzt keine eigene Netzwerk-/PKI-/Vaultautorität. Angebote sind weiterhin keine Secret-/Startfreigabe. Geschützte lokale Profil-, Dispatch-, Mount-, Secret- und Backendabschlussowner müssen die gesamte Produktkette verbinden. Keine Erfolgsreferenz aus Exit 0 allein. Ein nicht bestätigtes Workerende erzeugt keinen Wiederholungs-/Unlockbeweis.

Effektive/permitted Capabilities oder Root werden abgewiesen. Inaktive inheritable Capabilities aus der Anmeldung werden im gebundenen Launcherthread ausdrücklich entfernt und `no_new_privs` gesetzt, bevor der nächste Prozess startet. Der Worker prüft diese Grenze erneut; der Supervisor hält seinen erzeugenden OS-Thread bis zum Workerende. PIDbasierte Diagnosen sind keine Autorität; die Laborfehlerinjektion signalisiert den vorher geprüften eigenen Worker über pidfd. Die getestete Supervisor-death-Kaskade ersetzt noch keinen vollständigen Agent-/Hostneustartnachweis.

`Watch.CurrentOffer` liefert nur zuletzt bestätigte Metadaten. `sourceexec.Feed` prüft die Beobachtung vor dem ersten Planbyte und schreibt anschließend sequenzierte Heartbeats; ein gestoppter Watchdog schließt die Pipe. Der neue gemeinsame `agentwire.SameExecution`-Vergleich erteilt keine Rechte. Die Profil-/Offerbindung bleibt zusätzlich beim Decoder. Der Launcher importiert weder Controller-/SQLite- noch Vault-/Ausstellercode; native Enginepins liegen dafür im gemeinsamen kleinen Prozesspaket. CI prüft die Abhängigkeitsgrenze.

Landlock bleibt ergänzend: Metadatenaktionen und vorgeöffnete Fähigkeiten verlangen weitere Schutzmaßnahmen; vollständige Rechte-/Hosttrennung und Mount-/Snapshotqualifikation bleiben offen. Privilegierte oder feindliche Parentprozesse sind keine mit dieser Funktion gelöste Bedrohung. Runtimeguard serialisiert unterschiedliche Open-Owner, nicht einen kompromittierten Owner mit mehrfach weitergegebenem identischem FD. Gemeinsame dauerhafte Claims/Epochen bleiben maßgeblich. Kein freier REST-/Netzwerkbackend aus diesem lokalen Profil.

## Nachweis, Betrieb und Rückfall

Erwartete Prüfungen: strikt begrenztes/mehrdeutiges JSON, fremde Bindung und Lease, falsche FDtypen/Pins, unbekannte Inhalts-FDs, fehlender Runtimeguard, Rootwechsel, echte Rootauswahl und literale Ausschlüsse mit Metazeichen im Rootnamen, nativer Backup-/Restorevergleich, Initialisierungs-/Heartbeat-/Lease-/EOFabbruch und eigenes Prozessgruppenende. Nur neue synthetische Ressourcen und explizit ausgewählte fixierte Programme.

Neues Programm bleibt wie der Server außerhalb des bisherigen signierten Checker-/Updater-Entwicklungssatzes, bis der gemeinsame Komponenten-/Installationsvertrag erweitert ist. Kein Setuid-/Capability-/Systemdienstinstaller. Keine Schema-/Repositorymigration. Rückfall beendet den eigenen Launcher, erhält Repository und gemeinsamen unbekannten Jobzustand. Eigenständige Freeze-/Thaw-Sessioninvalidierung, echtes Snapshotverfahren, Secret-/Receiptintegration und Plattformabnahme sind weiterhin Pflicht; kein AP05-/v1-Abschluss aus dem Launcher.

[Ausgeführte Entwicklungsnachweise](../development/2026-10-30-source-launcher.md).
