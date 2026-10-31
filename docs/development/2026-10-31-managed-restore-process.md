# Restoreprozess am gemeinsamen Claim-/Vault-/Zielowner

31. Oktober 2026, #17/#14. [Entscheidung und Sicherheitsprüfung](../architecture/2026-10-31-managed-restore-process.md). REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-006/010/011/012/016/019/020/021. Tatsächliche native Adapterintegration, keine vollständige Restorejob-/Produktfreigabe.

## Änderung im Produktkern

`Adapter.ExecuteRestoreProcess` verbindet den bestehenden gemeinsamen Claim/Vault, erfolgreiche native Pointqualifikation, opake private Zielbindung und exklusive neue Box mit dem tatsächlich gepinnten Restorelauncher. Runtimeopt-in und Prozessowner müssen vorhanden sein; stale/reconciling Claims und noch nicht unterstützte Auswahl werden vor Zielanlage verweigert. Die native Pointprüfung wird nach Zielvorbereitung unter aktuellem Claim/Locks/Vault erneut durchgeführt, nicht aus einer früheren Beobachtung übernommen. Erneuerte Lease wird vor Planvalidierung frisch gelesen; der Planfingerprint bindet ausschließlich die unveränderliche Startfrist und übrigen Metadaten, nicht die erneuerbare Leasezeit.

Source und Restore verwenden jetzt dieselbe native IO-Pipeline: feste Descriptorrollen, Passwortpipe, aktueller Claimfeed, Startfrist, gebundener Thread, Wait/Feedjoin, private Supervisorbelegprüfung und Secretmarkerprüfung. Es entsteht kein zweiter Runner oder eigener Leaseowner. Source behält Profil-/Quellprüfung; Restore übergibt den neuen einmaligen Target-FD statt einer Quellfähigkeit. Der neue Prozessanschluss verwendet weiterhin den vorher qualifizierten unveränderten Launcher mit den [Pins vom vorigen Block](2026-10-31-restore-launcher.md).

Das private Startbundle bindet Instanz, Job/Policy/Execution/Versuch, Intent-/Ziel-/Box-/Planfingerprint dauerhaft vor Start. Das private Prozessbundle bindet seinen Startdigest, Exit/Start/Ruhe und ausschließlich feste Fehlerklassen; keine Backendausgabe und kein Schlüsselwert. Leser prüfen begrenzte strikte Felder, erwartete Belege und Durabilität einschließlich Dateien/Marker/Verzeichnissen erneut. Geänderte/fehlende/unbekannte Daten verweigern Bestätigung. Bereits reservierte Ziele werden nicht erneut gestartet und erhalten keine zweite Secretfreigabe.

`RestoreExecution` ist ausschließlich Prozessbeobachtung mit einer begrenzten Zielfähigkeit zur vertrauenswürdigen Prüfung. **Kein `state.Committed` und keine Erfolgsreferenz:** Ein sauber beendeter Prozess lässt den Claim weiter running/protected. Erst der noch anzuschließende unabhängige Inhalts-/Pflichtmetadatenowner darf einen tatsächlichen Abschluss begründen. Ohne bestätigte Prozessruhe bleibt auch die Zielprüfungsfähigkeit gesperrt. Fehlende/incomplete Start-/Prozessbelege und unklare Ruhe fencen den Adapter; vorhandene Ziele und Claims bleiben erhalten. Normale Claimscope/Serveranbindung bleiben backup; Targetjournale sperren weiterhin globale Recovery bis zum vollständigen Ergebnis-/Inventuranschluss.

Historische Boxinspektion toleriert inzwischen legitime restaurierte Wurzelrechte wie 0755 unter dem weiterhin privaten Elternroot. Identität, aktueller Pfad und vollständige Journalbindung bleiben Pflicht. Ein Fresh-FD verlangt unverändert private leere Ausgangsrechte; Wiederöffnung oder konsumierte Handles erhalten niemals Freshstatus. Kein Ausweichen auf andere Rootpfade.

## Tatsächliche Nachweise

Rocky10 **192.168.1.119**, Go 1.27.3 / Linux/amd64, nur neue private synthetische Fixtures. Keine Produktionsdaten, Hostgeräte, Hostmount-/Energie-/Cloud-/Kostenaktionen. Separate Labor-VM **192.168.1.173** bleibt ungeprüft.

- Strikte Prozessfakten, fehlender expliziter Exit, geänderter Startdigest, falsche Erfolgsbedingungen, konservativer Unknownfall und unveränderlicher Planfingerprint über Leaseerneuerung geprüft. Startfrist bleibt im Fingerprint enthalten.
- Start-/Prozessbundle wieder geöffnet und erneut geflusht; anderer Versuch, Überschreiben und zusätzliche unbekannte Belege werden verweigert.
- Funktionaler RED/GREEN-Nachweis für historische Rootrechte: 0755 darf gehaltene/wiedergeöffnete Inspektion ermöglichen, aber keine neue Frische. Elternschutz bleibt 0700; Erststartprüfung bleibt streng.
- Echte Kette: gemeinsamer Runnerbackup/geschützter nativer Commit → Restoreabsicht/privates Zielprofil → tatsächlicher aktueller Restoreclaim/Vault/native Punktprüfung → exklusive Box → gepinnter Namespaceprozess → dauerhafte Start-/Prozessfakten. Ohne Originalquelle **264 identische Manifesteinträge**, zusätzlich echte Hardlinkidentität. Claim bleibt running ohne Erfolgsreferenz; wiederholter Aufruf startet nichts und gibt kein weiteres Secret aus.
- Echter Supervisorverlust nach pidfd-bestätigtem Stopp der konkreten gepinnten Engine: privater Prozessbeleg fehlt, geschützter Unknownprozessdatensatz bleibt ohne behauptete Ruhe, Zielinspektion/Commit gesperrt und Claim erhalten. Exakte Engine endet durch das Eltern-Todessignal. Funktionaler RED/GREEN-Fall schließt die zunächst noch mögliche Zielinspektion bei unbestätigtem Prozessende. Kein fremder Prozess signalisiert und kein Ziel bereinigt.
- Gezielte native Kette einschließlich Verlustfall vor Abschluss der gesamten Matrix: 28,038 Sekunden, bestanden. Die vollständige native Racematrix bestand terminal in **447,201 Sekunden**, einschließlich der neuen Adapterkette unter Race (33,09 s: bestätigter Prozess 15,85 s, fehlender Beleg 17,25 s) und aller bisherigen Source-/Runner-/Server-/Vault-/Gateway-/Restore-/Neustartfälle. Go-Gesamttests, Vet, betroffene Pakete unter Race und Windows/amd64-/macOS/arm64-Crossbuilds bestanden. Keine Produktcodeänderung nach dem abschließenden Matrixlauf. Crossbuilds sind keine neue native Plattformfreigabe. Keine neuen Fremdmodule oder Änderung des Backup-/Stateschemas.

## Konkrete Metadatengrenze für den Abschlussowner

Die Quelle hatte in der integrierten Probe Rootmodus **0755**, die neue private Zielwurzel blieb **0700**. Der Testmanifestvergleich enthält Kinder, nicht diese Wurzelattribute. Deshalb wird ausdrücklich kein vollständiger Metadatenabschluss behauptet. Die Rootattribute müssen aus dem gesicherten Punkt gewonnen und entsprechend dem verbindlichen Zielvertrag behandelt/geprüft werden.

Die fixierte restic-0.19.1-Quelle bestätigt die Ursache: Die Restorerwurzel erhält keinen eigenen Node, und die abschließende Metadatenanwendung überspringt diesen leeren Node. Außerdem kann restic beim unprivilegierten Restore Berechtigungsfehler unterdrücken. Ein Exit 0 ist damit auch aus konkreten Backendgründen kein vollständiger Pflichtmetadatenbeleg. Quellen: [Restorer v0.19.1](https://github.com/restic/restic/blob/v0.19.1/internal/restorer/restorer.go), [Metadatenbehandlung v0.19.1](https://github.com/restic/restic/blob/v0.19.1/internal/fs/node.go).

Ein geeigneter nativer Metadatenpfad ist `cat tree <snapshot>:<parent>` für den Rootnode mit Modus, numerischen Eigentümern, Zeiten und erweiterten Attributen; dies wurde anhand der fixierten CLI-/Nodedefinition geprüft. Verifier muss auch die native Namensquotierung korrekt behandeln, statt JSONnamen ungeprüft als Pfade zu übernehmen. [CLI v0.19.1](https://github.com/restic/restic/blob/v0.19.1/cmd/restic/cmd_cat.go), [Nodedefinition v0.19.1](https://github.com/restic/restic/blob/v0.19.1/internal/data/node.go). Noch kein eigener Backupformat-/Kryptoersatz oder implementierter Abschluss aus dieser Recherche.

## Verbleibende Arbeit

Folgeblock: Der [Rootmetadatenowner](2026-10-31-restore-root-metadata.md) ergänzt inzwischen die oben konkret nachgewiesene Rootlücke mit echter nativer Pointlesung und FDgebundener Anwendung/Prüfung. Der historische 0700-Befund bleibt der Nachweis für den reinen Prozessschritt. Rootbeleg weiterhin getrennt von vollständigem Inhalts-/Kindmetadatenabschluss und Jobcommit behandeln.

Unabhängiger produktiver Inhalts-/Pflichtmetadatenabgleich einschließlich Root, dauerhafter Abschlussbeleg und atomarer Jobcommit; vollständige Target-/Prozessinventur und Recovery; tatsächlicher Restoreanschluss an Runner und UI/API. Erst danach darf das Entwicklungsprofil produktiv aktiviert werden. Source-unabhängige Runtimewiederöffnung, vollständige Auswahl, fremde Eigentümer/ACLs, Plattform-/NAS-/Medien-/Hardware-/Energie-/Dauermatrix und unabhängiger Sicherheits-/Betriebsreview bleiben offen. Bekannte Source-Metadaten-/UDPgrenzen unverändert. #17/#14 und v1 bleiben offen; aktuelle CI nach Push gesondert prüfen.

## Bereinigte Evidenz

[Go-Gesamttests](evidence/2026-10-31-managed-restore-process-go.txt), [Paket-Race](evidence/2026-10-31-managed-restore-process-race.txt), [vollständige finale native Racematrix](evidence/2026-10-31-managed-restore-process-full-native-race.txt).
