# Native GitHub-Entwicklungsupdates

## Kontext und Entscheidung

25. Oktober 2026, Codex. Auf ausdrücklichen Nutzerauftrag zunächst für die Entwicklung festgelegt; Produktionsfreigabe ausstehend. REQ-ARCH-001/002/003, REQ-OPS-001/002/004; SEC-001/003/006/008/011/018/020/021. Native Systemdienste und ein gemeinsames Go-Modul sind verbindlich; der bisherige PBS-Containerpfad ist gestoppt.

Wir bauen zuerst einen tatsächlich verwendbaren, ausdrücklich aktivierten Entwicklungskanal. GitHub Actions prüft main und veröffentlicht danach ein versioniertes privates Prerelease. Ein nativer Go-Updater bezieht dessen Assets über die GitHub-API und verifiziert sie mit Go-TUF v2.4.2 (The Update Framework). Alle eigenen ausgelieferten Entwicklungsprogramme einer Plattform werden gemeinsam vorbereitet und über einen atomaren Verzeichniszeiger aktiviert. Alte Programme bleiben als vorherige Version erhalten. Kein Container, Paketmanager-Upgrade, Datenbank-/Repositoryformatwechsel oder Backendupdate in dieser ersten Stufe.

Die eigene Updatelogik gehört in `internal/updates`, gemeinsame Buildidentität in `internal/buildinfo`; CLI und spätere Controller-/Agentenintegration verwenden diese Pakete. Der Publisher ist ein getrenntes Go-Programm mit Signierrechten, der Updater erhält keine Signierschlüssel. Produktive Codesprache bleibt Go.

Alternativen: Nur SHA256SUMS authentifiziert keinen Herausgeber und reicht nicht. Ein eigenes Signatur-/Metadatenprotokoll würde Ablauf-/Rollback-/Schlüsselwechselregeln neu erfinden. TUF bringt diese Regeln als standardisierte Fremdbibliothek mit. GitHub bleibt Transport und CI, nicht der alleinige kryptografische Vertrauensanker.

## Sicherheitsbewertung

1. Schutzgüter: Quell-/Artefaktintegrität, Updateidentität und lokale Aktivierung. Keine Backupinhalte oder Backendschlüssel im Entwicklungspfad.
2. GitHub-/Netzausgaben sind untrusted. Gepinnter lokaler TUF-Root ist der Bootstrap; niemals einen neuen Root ungeprüft aus dem Netz übernehmen. Native TUF-Signatur-, Hash-, Versions- und Ablaufprüfung bleibt aktiv. Native Rootrotation bleibt TUF-Aufgabe.
3. Manipulation, Replay/Downgrade, Freeze, falsche Plattform, Teilübertragung, gleichzeitige Updates und Abbruch müssen scheitern bzw. die bisherige Installation nutzbar lassen. Ein kompromittierter autorisierter Signierworkflow bleibt ausführbarem Code gegenüber mächtig; dieser erste Kanal ist nur für dedizierte Entwicklungssysteme.
4. Offline-Rootkey verbleibt außerhalb GitHub in einer geschützten lokalen Datei. Nur getrennte Onlinekeys für targets/snapshot/timestamp als Repositorysecret; niemals PR-Code oder LAN-Runnern zugänglich. Bootstrap über vertrauenswürdig lokal gebaute erste Version. GitHub-Lesetoken nur aus geschützter Datei/Prozessumgebung; keine Tokens in Argumenten, URLs oder Fehlerausgaben. Redirects dürfen Tokens nicht an Download-CDNs weitergeben.
5. Installation zunächst nur in ein eigenes privates Benutzerverzeichnis, keine Root-/sudo-Rechte. Prozessübergreifende Sperre; feste Komponentennamen, keine Archive oder freien Installationsskripte. Downloads, Metadaten, Anzahl Assets, Laufzeit und Healthcheckausgabe begrenzt. Teilweise vorbereitete Programme werden nicht aktiviert.
6. Linux/macOS: vorbereitete Versionen und atomarer Symlinkwechsel im selben Dateisystem. Aktuelle, vorherige und eine zusätzliche erkannte Programmkopie bleiben erhalten. Erst nach erfolgreichem Wechsel dürfen ausschließlich verifizierte inaktive Programmkopien innerhalb des markierten privaten Installationsprefix bereinigt werden; niemals Backupdaten. Unbekannte/beschädigte Einträge werden nicht gelöscht, sondern als `cleanup_pending` gemeldet; bei 32 Einträgen wird zur Begrenzung weiterer Schreiblast blockiert. Expliziter lokaler Rückfall setzt nicht die TUF-Vertrauenshistorie zurück. Windows erhält zunächst die gemeinsame Verifikation, noch keine behauptete native Aktivierungsfreigabe.
7. Vor Aktivierung verifizierte Programme ausschließlich mit festem schreibfreiem `--version`-Healthcheck starten, begrenzter Zeit/Ausgabe und ohne geerbte Zugangsdaten. Gemeinsame Buildrevision und Komponentenidentität müssen passen. Der Healthcheck qualifiziert nur diese Entwicklungsprogramme, keine Backups oder Dienstmigrationen.
8. Lokaler Updatezustand und TUF-Cache gehören ausschließlich dem Updaterbenutzer; ein kompromittierter gleicher Benutzer oder Host-root kann dessen Programme/Vertrauenszustand verändern. Kein Schutz dagegen behauptet. Produktive Agenten-/Applianceupdates brauchen später getrennten Helper, Drain, SQLite-Selbstbackup, Migrations-/Restore- und echten Stromausfallnachweis.

## Veröffentlichung und Nachweise

Ein eigener Workflow veröffentlicht ausschließlich nach erfolgreicher kompletter CI von main; keine PR-Deployments, kein `pull_request_target`, nur kurzlebige GitHub-Runner. Versionszähler monoton aus genau diesem Workflow; Artefakte und Metadaten eines Prerelease werden nicht nachträglich überschrieben. Targets/Snapshot sieben Tage, Timestamp zwei Tage gültig; regelmäßige main-Läufe erneuern den Entwicklungskanal. Ein fehlendes Secret oder abgelaufener Root blockiert, kein unsignierter Ersatz.

Nachweise: TUF-Integration mit frischen synthetischen Schlüsseln; falsche Signatur, beschädigte/überlange Payload, alte/abgelaufene Metadaten, fehlende Komponente, Hash-/Plattformfehler und Wiederanlauf. Lokale native Installations-/Rückfalltests und GitHub-CI separat erfassen. Vor Freigabe unabhängiger Review. Reale Aktivierung des GitHub-Kanals erst nach Integration des geprüften Workflows und Einrichtung der geschützten Onlinekeys; Produktionsautomatik ist nicht Teil dieser Freigabe.

Quellen: [Go-TUF](https://github.com/theupdateframework/go-tuf), [TUF-Spezifikation](https://theupdateframework.github.io/specification/latest/), [GitHub Releases API](https://docs.github.com/en/rest/releases/releases), [Release Assets API](https://docs.github.com/en/rest/releases/assets).
