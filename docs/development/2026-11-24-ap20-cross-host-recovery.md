# AP20: Isolierter Wiederaufbau auf einem zweiten Linux-System

24. November 2026, Gitea #23. Der Export lief in einer privaten Sandbox-Fixture, `urbackupos-server vault-restore` auf `ur-backupos-dev` als UID 1000. Kein Zugriff auf einen bestehenden Dienst, kein Ausfalltest an der installierten Appliance. Drei frische Paare von Quelle und Ziel; Buildhashes der drei eingesetzten Binärdateien vor der VM-Ausführung geprüft.

## Ablauf und Nachweis

1. Der Ersatz erzeugt mit `urbackupos-server secret-key-init --out <neue-private-directory>` zwei Identitäten. Nur die gewünschte `recipient.txt` geht zur Exportseite; keine Recovery-Identität wird dorthin kopiert.
2. `TestNativeAP20CrossHostExport` startet den nativen Runner mit Vault, sichert synthetische Dateien und bestätigt den gespeicherten 64-stelligen nativen Punkt. Der Runner wird geordnet gestoppt. Unter einem separat gehaltenen aktiven Claim erstellt die bestehende Online-Exportfunktion das verschlüsselte Recoverybundle für den Ziel-Empfänger. Der alte Claim ist nach dem Export auf der Exportseite noch aktiv. Das private Backend wird offline als Laborarchiv bereitgestellt.
3. Zum Ziel gelangen das verschlüsselte Bundle, das geschlossene native Repository und das nur synthetische Kontrollmanifest. Eine unabhängig gehaltene Repositorykennung wird als separate private Testeingabe zugeführt. Kein Original-Quellbaum, keine produktive Konfiguration, kein unverschlüsseltes SQLite-Backup, kein originales Vault-Identitätsfile und kein aktives Claim-Token werden übertragen.
4. Das gebaute Produkt-CLI verweigert die fremde Recoveryidentität ohne Zustands- oder Ausgabeordner. Die passende Identität restauriert denselben Backendpunkt und dieselbe frühere Ausführungs-ID im Abgleich. Neue Claims und die Herausgabe eines Vault-Secrets bleiben gesperrt. Das echte `support-summary` liefert ausschließlich die erwarteten acht typisierten Felder und lässt die restaurierte SQLite-Datei bytegleich.
5. restic listet den genau übereinstimmenden nativen Punkt und restauriert ihn unabhängig mit `--verify`. Die ursprüngliche Quelle ist am Ziel nicht erreichbar; je 264 Inhalts- und Metadateneinträge stimmen überein. Die Verwaltung bleibt weiterhin im Recovery-Modus.

## Reproduktion im ausdrücklich isolierten Labor

- Beide Binaries (`go build -o ... ./cmd/urbackupos-server`, `go test -c -o ... ./internal/nativelab`) und das gepinnte restic an beiden Enden überprüfen. Private neue `0700`-Verzeichnisse auf derselben Export-Partition verwenden. Nur synthetische Daten; kontrollierte Kopie über einen authentifizierten Transport.
- Export: `URBACKUPOS_AP20_EXPORT` zeigt auf den Ordner, der nur die `recipient.txt` enthält. `URBACKUPOS_NATIVE_LAB_PARENT` und `URBACKUPOS_NATIVE_RESTIC_BIN` setzen. Testbinary mit `-test.run '^TestNativeAP20CrossHostExport$' -test.v -test.timeout=80s` starten.
- Import: `URBACKUPOS_AP20_IMPORT` zeigt auf den privaten Zielordner mit `bundle`, `repository`, `control.json`, separatem `repository-password`, `recipient/identity.txt` und `foreign/identity.txt` sowie `urbackupos-server`. Native Laborvariablen am Ziel neu setzen. Testbinary mit `-test.run '^TestNativeAP20CrossHostRestore$' -test.v -test.timeout=80s` starten.

Ein zweites System ist keine zweite administrative Sicherheitsdomäne. Der Versuch belegt die Offline-Wiederherstellung ohne Originalsystem aus einem separat exportierten lokalen Repository, nicht den Zugriff auf einen am alten Standort verbliebenen S3- oder USB-Datenträger. Kein Import produktiver Repositoryschlüssel, kein LUKS-Header-, allgemeiner Auditexport- oder Update-Rootkey-Nachweis, keine Wiederfreigabe des Controllers, keine vollständige AP20-Abnahme.
