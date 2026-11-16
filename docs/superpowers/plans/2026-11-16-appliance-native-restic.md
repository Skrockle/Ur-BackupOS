# Nativer restic-Vorlauf auf Test-Appliance (Gitea #7)

## Ziel und Grenzen

REQ-DATA-001/002/003, REQ-RESTORE-001/002, REQ-OPS-004; SEC-003/007/008/009/010/011/012/016/018/020/021. Den bereits vorhandenen optionalen nativen Backup-/Restoretest auf der getrennten Test-Appliance 192.168.1.173 ausführen und das tatsächliche Ergebnis hostgebunden dokumentieren. Dies ist ein Vorlauf zum offenen AP04, keine v1-Abnahme, keine S3-/Append-only- oder Acht-Platten-Qualifikation.

## Sicherheitsprüfung und Ausführung

SSH-Hostfingerprint gegen den bereits dokumentierten Fingerprint prüfen; nur den ausdrücklich autorisierten Adminzugang verwenden. Native Testbinärdatei und den exakt reproduzierten Enginepin in ein neues privates, benutzereigenes temporäres Verzeichnis kopieren. Der Test prüft Engine-Digest, erzeugt ausschließlich synthetische Daten, sein eigenes Repository und isolierte Restoreziele. Keine Dienste, Mounts, Blockgeräte, vorhandenen Repositories oder echte Daten verändern. Testdaten liegen auf dem Home-Dateisystem, nicht auf den acht separaten Datenplatten.

## Nachweise und Wiederanlauf

Gepinnter Quell- und Enginehash, Testsuite-Commit, tatsächlicher Host, native Positiv-/Negativresultate und Grenzen werden protokolliert. Die Testfixture entfernt ausschließlich eigene temporäre Ressourcen; das eigene Übertragungsverzeichnis wird nach Berichtssicherung entfernt. Bei Fehler keine vorhandenen Ressourcen aufräumen oder Zustand als erfolgreich deklarieren. Absturz kann eigene temporäre Daten zurücklassen und muss separat überprüft werden.
