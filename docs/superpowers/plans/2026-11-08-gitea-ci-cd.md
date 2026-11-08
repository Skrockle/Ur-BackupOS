# Gitea CI/CD Migration Plan

Ziel: `Justus/Ur-BackupOS` auf Gitea als führendes Repository für CI,
Entwicklungsreleases und den privaten signierten Updatekanal verwenden.
Arbeitspaket: [Gitea #2](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/2).
Bezüge: REQ-OPS-001/002/004, SEC-001/003/006/008/011/018/020/021.
Der bestehende Test-PR bleibt unverändert; kein Release oder Merge als Test.

1. Bestehende Gitea-Läufe und Runner-Labels, Jobisolation, Netz- und
   Hostzugriff prüfen. Fremde PRs und Signierschlüssel bleiben getrennt;
   unbekannte Isolation ist keine Freigabe für einen Signierjob.
2. CI mit denselben Sicherheits- und Prüfpflichten auf Gitea ausführen.
   Tatsächliche Jobresultate, Artefaktübergabe und Gate prüfen. Gitea prüft
   bei Pull Requests den Head; eine Mergeprüfung gesondert sicherstellen.
3. Eine Sicherheitsentscheidung für Runner, Jobrechte, Releaseidentität und
   Migration der TUF-Versionssequenz schreiben. Den bestehenden Root und die
   lokale Rollbackhistorie erhalten; keinen neuen Schlüssel oder Reset raten.
4. Releaseerstellung mit begrenzten Gitea-Rechten und unveränderlichen
   Versionen implementieren. Abbruch und unvollständige Uploads bleiben
   Drafts; nur geprüfte Artefakte dürfen veröffentlicht werden.
5. Den gemeinsamen Go-Updateclient auf den fixierten privaten Gitea-Endpunkt
   umstellen. Tests für Authentifizierung, Redirects, begrenzte Inventare,
   Duplikate, Sequenzen, fehlerhafte Assets, TUF und Rollback zuerst schreiben.
   Kein Token in URL, Log oder fremde Redirectziele übertragen.
6. Synthetische lokale Positiv-, Negativ- und Abbruchtests, Go-Tests, go vet,
   Format- und Workflowprüfung ausführen. Einen echten Gitea-Nachweis erst
   nach geklärter Runnerisolation und ohne Veröffentlichung durchführen.

Stand 9. November: Beide Runner wurden mit `container.docker_host: "-"`
neu gestartet. In zwei laufenden Jobcontainern waren nur `/workspace` und
`/var/run/act` eingebunden; die Runnercontainer selbst besitzen weiterhin den
Host-Docker-Socket. [CI-Lauf 32, Versuch 2](https://git.gozdzik.online/Justus/Ur-BackupOS/actions/runs/32)
bestand einschließlich Test, Fuzzing, Scan, Cross-Builds und CI-Gate. Dies ist
kein Nachweis für Netzisolation oder Signierschlüsselschutz.

Der manuelle Gitea-Draftpfad und der auswählbare Gitea-Updateabruf sind
implementiert und lokal geprüft. Der Draftpfad bleibt mangels gesetzter
`GITEA_DRAFT_RELEASES_ENABLED`-Variable deaktiviert; ein echter Draft wurde
nicht erstellt. Der alte GitHub-Publisher ist auf Gitea gesperrt. Die Migration
des automatischen signierten Feeds und dessen TUF-Versionsfolge bleibt offen.

Offen: Netzwerk-/Dateisystem-Isolation der zwei VM-Runner, Schutz und
Übernahme der Onlinekeys, Gitea-Sequenz gegenüber bestehender TUF-Historie,
API-/Artefaktkompatibilität und unabhängige Sicherheitsprüfung. Eine VM allein
belegt diese Eigenschaften nicht. Die bestehende Push-Spiegelung nach GitHub
ist eine separate Konfiguration und wird durch diesen Auftrag nicht geändert.
