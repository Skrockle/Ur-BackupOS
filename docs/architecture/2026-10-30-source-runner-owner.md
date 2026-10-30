# Quellprozess im gemeinsamen nativen Adapter

30./31. Oktober 2026; AP04 #14 / AP05 #15 mit REQ-ARCH-002, REQ-JOB-001/003, REQ-CLIENT-001/002 und SEC-006/008/011/012/016/020/021. Vorläufige Entwicklungsentscheidung, unabhängige Betriebsfreigabe offen.

## Entscheidung und Arbeitsvertrag

Der bestehende restic.Adapter erhält einen ausdrücklich privaten optionalen lokalen SourceProcess-Pfad. Gemeinsamer Runner/Store/Vault bleiben Claim-/Pool-/Lease-/Secret-/Resolveowner; derselbe geschützte Request-/Resultjournalowner und unabhängig erneut gelesenes natives Snapshotinventar bestätigen den Abschluss. Kein zweiter Controller und kein Netzwerkagent als Abschlussautorität. Das erste Profil entspricht der bestehenden lokalen Adapterfähigkeit: unprivilegierte Linux/amd64-Livequelle mit ganzer Rootauswahl und literalen Ausschlüssen. Andere Auswahl-/Plattform-/Snapshotprofile bleiben separat zu integrieren, der v1-Umfang wird nicht verkleinert.

Private unveränderliche Konfiguration pinnt Launcherhash, getrennte Scratchdirectory, feste maximale Laufzeit und pro Policy den privaten Sourceprofilbundle-Digest. Profilroot muss zur bestehenden Bindingquelle passen. Profile, Auswahl und Prozessmodus gehen in die bestehende Runtime-/Bindingpin ein; alte Journale werden nicht stillschweigend auf einen anderen Prozessmodus umgedeutet. Bestehender direkter lokaler Adapter bleibt unverändert verfügbar.

Der Launcherplan trägt optional die validierte Controllerinstanz und verwendet dann dieselben vier typisierten Snapshot-Tags wie der bestehende Adapter. Kein freies Tag-/Argumentfeld. Die gemeinsame Tagvalidierung liegt in einem kleinen Paket ohne Controller/Vault. Das native Journal bestätigt weiter nur nach gültiger Summary, eigenständigem Snapshot-/Cipherdigest-/Identitätsabgleich und Quieszenz.

## Prozessbeleg und Lebenszyklus

Ein neuer expliziter Owned-Launcheraufruf erhält eine private Schreibpipe FD11, nur im Supervisor. Sie darf keine vorhandene FDrolle aliasieren und wird nicht an Worker oder Engine weitergereicht. Der gepinnte Supervisor sendet nach Ende einen einzelnen strikt begrenzten Beleg: Format, ExecutionID (vor Planannahme gegebenenfalls leer), möglicher Start, bestätigte Quieszenz und Rückgabecode. Quieszenz nur nach tatsächlichem Worker-Wait und leerer eigener Prozessgruppe; Timeout oder unbekanntes Ende bleiben unbestätigt. Ein solcher lokaler Beleg aus einer exklusiven Ownerpipe ist kein Netzwerk-Agentenbericht. Native Commitprüfung bleibt unabhängig. Ein bestätigter Startabbruch ohne Worker hat keinen nativen Exitcode; der Adapter verwendet dafür -1, auch wenn der Supervisor selbst beispielsweise 126 zurückgibt.

Bei Abbruch signalisiert der Adapter zunächst den eigenen Supervisor, damit dessen bestehender Stop-/Waitpfad arbeiten kann; die bestehende bounded WaitDelay bleibt als harte Rückfallebene. Steuerfeed und Belegreader werden begrenzt und gejoint. Fehlender/widersprüchlicher Beleg oder unbestätigtes Ende vergiftet den laufenden Adapter für weitere Inspektion/Ausführung bis zum Neustart. Der gemeinsame Runner persistiert Unknown und beendet daraufhin die weitere Arbeitsannahme, statt mit demselben gefenceten Owner weiterzurechnen. Beim Neustart müssen Journalguard und separater vom Quellprozess geerbter Scratchguard neu exklusiv übernommen werden; überlebende eigene Prozesse blockieren. Kein Erfolg oder Unlock allein aus Exitcode/PIDdiagnose.

## Sicherheitsbewertung

1. Schutzgüter: Quell-/Repositorydaten, Passwort, native Abschlussbelege, Claims/Locks und Profilidentität.
2. Controllerjournal und Scratch müssen disjunkt sein. Der native Worker erhält nur Source-/Repo-/Scratch-FDs, Passwortpipe und kooperativen Prozessguard; niemals Journal-/State-/Vault-/CAfähigkeiten. Supervisorbeleg bleibt über eine andere Pipe getrennt von untrusted stdout/stderr und wird nicht vom Worker geerbt.
3. Veränderte Profile/Pins, fremde Root/Instanz, fehlender Beleg, Abbruch, voller Output, kaputter Frame und überlebender Prozess führen zu Fehler/Unknown. Geänderte Quelle wird vor Freigabe über den gemeinsamen gehaltenen Profilroot geprüft. Beleg ist kein Ersatz für Nativeinventar und ist nicht für frei konfigurierbare Programme zulässig.
4. Keine neuen Unixrechte, Privilegien, HTTP-Grantendpunkte oder freie Kommandos. Passwort bleibt gemeinsamer Vaultconsumer → begrenzte Pipe → gepinnte Engine. Quelllauncher importiert keinen State-/Vault-/Ausstellercode.
5. Geschütztes Journal bleibt ausschließlich beim Controller. Teilfehler dürfen native verworfene Punkte behalten, aber nicht healthy werden. Unsicherheit hält Ressourcen geschützt und verhindert Wiederholung im selben Owner. Kooperative FDguards verlangen weiterhin vertrauenswürdige gepinnte Engine und reale Rechte-/Hosttrennung; sie sind kein Schutz gegen beliebigen kompromittierten Root-/Parentcode.
6. Restore bleibt unabhängig in einem neuen Ziel und ohne ursprüngliche Quelle. Repositoryformat unverändert; neue Profil-/Prozesskonfiguration verlangt neue ausdrückliche Bindung, keine stille Journalmigration.
7. Verworfen: Exitcode als Quieszenzbeweis, stdout als vertrauenswürdiger Beleg, Scratch im Journalroot, zweiter Runner/Controller und automatische Wiederholung nach unbestätigtem Ende.
8. Offen: konkreter Remoteagentendienst, vollständige Registrierungs-/Mount-/Helperadmission, breitere Dateiauswahl, privilegierte Konsistenzprofile, Plattform-/NAS-/Hardware-/unabhängige Sicherheits-/Betriebsqualifikation und separate Labor-VM. Keine Produkt-/v1-Aktivierung aus diesem lokalen Pfad.

## Nachweise

Zuerst strikte Beleg-/Tag-/Profiltests. Danach echter gemeinsamer Runner mit Vault, Sourceprofil, gepinntem Supervisor/Worker, dauerhaftem Journal, unabhängigem Snapshotbeleg und isoliertem Restore. Teilfehler, falsche Pins/Profile, abgelaufenes Fenster, Abbruch/Verbindungsverlust, fehlender Beleg, Prozessverlust und Wiederanlauf einschließlich erhaltenen Locks prüfen. Bestehende Go-/Race-/Vet-/Crossbuild- und native Störmatrix beibehalten. Normale Tests bleiben ohne native Opt-ins geräte-/produktdatenfrei. Commit und GitHub-Nachweise erst nach tatsächlicher Auswertung; Paket-/Releasegates bleiben erhalten.
