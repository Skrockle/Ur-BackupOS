# Native restic-Qualifikation auf der Entwicklungs-VM

## Kontext, Status und Entscheidung

Nutzerauftrag vom 29. Oktober: tatsächliche Nutzung der separaten Labor-VM 192.168.1.173 und nachvollziehbare verbleibende v1-Abnahme. Vorläufig angenommen ausschließlich für isolierte Entwicklungsnachweise zu AP04/#14, AP08/#17 und M0c. REQ-DATA-001–003, REQ-RESTORE-001/002, REQ-PERF-001; SEC-003/007–012/016/018/020/021.

Die bisherigen Go-/Browser-/Stateprüfungen auf Rocky10 sind kein nativer Backupnachweis auf der Labor-VM. Deren älterer Bootstrap mit backupdev/SSH und Monitoring wird nicht erneut als neue Sicherungsqualifikation gewertet. Physische AP03-Trennung und Betrieb bleiben offene Produktfreigabegates; sie verhindern keine sichere Prüfung neu erzeugter Testdaten ohne Produktzugang.

Gewählt: versioniertes offizielles restic 0.19.1 mit GPG-geprüftem SHA256SUMS, zusätzlichem GitHub-Assetdigest und festgehaltenem Binärdigest. Ein optionaler Go-Integrationstest erzeugt alle Daten, neue verschlüsselte Repositories und isolierte Restoreziele selbst. Testbinärdatei kann ohne Go-Installation auf dieselbe qualifizierte Linux/amd64-VM übertragen werden. Weder Engine neu schreiben noch sofort einen produktiven Serveradapter als fertig registrieren. Ausschließlich synthetische Positiv-/Negativprüfungen; `backup_ready` bleibt false.

## Sicherheitsbewertung

1. Schutzgüter sind bestehende VM-Daten/Schlüssel, Repositoryintegrität und korrekte Erfolgsnachweise. Testdaten und Zufallspasswörter werden neu erzeugt; kein Homeverzeichnis oder bestehendes Repository wird gesichert.
2. Vertrauensgrenzen: lokaler Go-Test → hashgeprüfte native Engine → ausschließlich neu erzeugtes privates Testverzeichnis. Kein Netzwerkbackend, keine TLS-/Append-only-Freigabe aus einem lokalen Test ableiten. Separater SSH-Hostfingerprint muss vor Übertragung mit dem dokumentierten Fingerprint übereinstimmen.
3. Falsche/manipulierte Binärdatei, falscher Schlüssel, native Teilfehler, schwebende Prozesse/Locks, beschädigte Packs und unbekannte JSON-Ausgabe werden explizit geprüft. Kein automatischer Credential-/Hostkeyfallback. Fehlender SSH-Zugang bleibt eine tatsächliche Sperre der VM-Ausführung.
4. Unprivilegierter Lauf; keine Dienste, Bootparameter, Geräte, Mounts oder Firewalländerungen. Zufallspasswort ausschließlich über eigene geerbte Pipe an restic; nicht in Argumenten, Umgebung, Logs oder Klartextdateien. Childumgebung beschränkt, eigene Prozessgruppe, Frist/Kill/Wait und begrenzte Ausgabe. Nur opt-in mit absolutem geprüften Enginepfad und ausdrücklich gewähltem Testelternverzeichnis.
5. Ein Exitcode/summary allein bestätigt keine Sicherung. Jeder erfolgreiche Lauf braucht einen separat gelesenen eindeutigen vollständigen nativen Snapshot mit passender Identität. Wiederholung und Teiländerung werden separat gemessen. Nur der Test besitzt neue Repositories; kein forget/prune/repair und keine Löschung gesunder Punkte. Ein nach Prozess-Kill eigener stale Lock darf erst nach bestätigtem Wait durch normales natives unlock (kein remove-all) entfernt werden.
6. Restore in neue leere Ziele, Originalquelle währenddessen umbenannt/unzugänglich. SHA256/Größe/Typ/Rechte/mtime, interne Symlinks, Hardlinks und user-xattr werden verglichen; nichts aus Restoreinhalten wird ausgeführt. Korruption ausschließlich in einer neuen Kopie, Originalrepository bleibt erhalten.
7. Ausgabe enthält nur Version/Hash, synthetische Snapshotidentitäten, Aggregate, Laufzeiten und ausdrückliche Prüfresultate. Absolute private Pfade, Passwörter und Rohfehler werden nicht veröffentlicht. Bereinigung nur unter dem vom Test selbst neu angelegten Verzeichnis; öffentliche Berichte werden ausschließlich als neue Datei angelegt.
8. Offen: echte Agent-/mTLS-/rest-server-/Append-only-Anbindung, produktiver Adapter mit Wiederanlauf/Fencing/Leaseverlängerung, LUKS/Swap-/Hosttrennung, Quellplattform-/ACL-/Anwendungsqualifikation, Netzwerkbytes/Quellreads, volle Medien und physische Strom-/Datenträgerausfälle. Kein Produkt- oder v1-Abschluss aus dieser Laborprüfung.

## Nachweis und Quellen

Erst-/Folge-/Teiländerung, separate native Snapshotprüfung, nativer vollständiger Repositorycheck, inhaltlicher/metadatengeprüfter Restore, falscher Schlüssel, nativer Teilfehler, Lockkonflikt/Prozessabbruch und beschädigte Repositorykopie. Normale Tests ohne Opt-in führen keine Engine aus. Bericht benennt tatsächlich ausgeführten Host; Rocky10 und 192.168.1.173 dürfen nicht gleichgesetzt werden.

Primärquellen: [signierte offizielle Binärdateien](https://restic.readthedocs.io/en/stable/020_installation.html#official-binaries), [Backup](https://restic.readthedocs.io/en/stable/040_backup.html), [Scripting-/JSON-/Exitcodevertrag](https://restic.readthedocs.io/en/stable/075_scripting.html), [Restore](https://restic.readthedocs.io/en/stable/050_restore.html), [Release 0.19.1](https://github.com/restic/restic/releases/tag/v0.19.1). Schlüssel-Fingerprint CF8F18F2844575973F79D4E191A6868BD3F7A907; Archiv-SHA256 f415415624dcc452f2a02b8c33641791a8c6d6d3b65bbb3543fcf9a25151585c; Linux/amd64-Binär-SHA256 20d4142678d0d95ec11a4759def1b73fd9190abc9ca19e4b62d067c0b387e639. Keine Format-/Schemamigration vorhandener Benutzerzustände.

Native Locksemantik anhand des versionierten Originals geprüft: backup verwendet einen Append-Lock, check einen exklusiven Lock. Zwei Backups müssen deshalb nativ nicht miteinander kollidieren; der Konflikttest prüft check gegen eine laufende Streaming-Sicherung. Die eigenen exklusiven Quellen-/Repositorylocks des Controllers werden dadurch nicht abgeschwächt.
