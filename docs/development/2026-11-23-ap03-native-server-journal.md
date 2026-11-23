# AP03: Journalprüfung für den isolierten nativen Serverpfad

23. November 2026, [AP03/#6](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/6), SEC-008 und REQ-OPS-003. Ergänzt den [Pipe-Nachweis](2026-11-21-ap03-native-secret-pipe.md). Kein Produktionscode, keine Änderung von Konfiguration, Logtransport, Rechten oder Aufbewahrung.

Der explizite Opt-in `URBACKUPOS_NATIVE_JOURNAL_UNIT` ergänzt die vorhandenen nativen Serverfixtures. Das Repositorypasswort wird pro Fixture zufällig erzeugt und für die Prüfung nur im Speicher gehalten. Der Test fragt das Journal begrenzt (unter 256 Datensätze, bis 1 MiB, acht Sekunden) mit exakt eigener Benutzerunit, UID und Invocation-ID ab, kontrolliert diese Werte im Rücklauf und fordert pro Testlauf zufällig gebundene Anfangs- und Endmarken. stdout und stderr müssen auf demselben Stream liegen, damit die Endmarke nicht die Ausgaben eines separaten Streams überholt. Fehlende Kontrollen, nicht lesbare oder unerwartete Daten und ein Markerfund machen die Prüfung rot, ohne Rohdaten auszugeben. Die synthetischen Detektorfälle prüfen Klartext, Hex und Standard-Base64 (mit und ohne Padding sowie bei abschließendem Zeilenumbruch im Passwortpuffer) und saubere Eingabe. Sie schlugen mit leerem Detektor wie erwartet fehl und bestanden nach der Implementierung.

## VM-Ergebnis

Auf `ur-backupos-dev`, Rocky Linux 10.2, als UID 1000, ausschließlich in drei neuen transienten Benutzerunits und einer privaten Fixture im Home. SHA-256 von Testbinary, frisch gebautem Launcher und gepinntem restic vor Ausführung auf dem Ziel abgeglichen. Ausgeführt wurden:

| Test | Ergebnis | Journalzeilen bis zur Endmarke |
| --- | --- | ---: |
| `TestNativeServerOwnsLocalSourceJobsAndRestore` | 10,68 und 10,44 s (zweimal in derselben Invocation). Der Server übernahm Runner, Vault und Commit; Status über mTLS, Readiness verweigert, isolierter nativer CLI-Restore mit 264 Manifest-Einträgen. | 3 und 9 (kumuliert) |
| `TestNativeServerOwnsPinnedLiteralRestoreWithoutSource/api` | 30,36 s. Getrennte Sicherung im qualifizierten Runner, danach Vorschau/Anlage/Retry über mTLS und tatsächlicher selektiver Server-Restore bei abwesender Originalquelle; 257 unabhängig verglichene Inhalts-/Metadateneinträge. | 4 |

Die drei positiven Journalprüfungen fanden keinen Klartext-, Base64- oder Hex-Marker in ihren erfassten Datensätzen. Die Negativkontrolle mit vom Journalstream getrenntem stderr wurde erwartungsgemäß verweigert. Die Prüfstrecke ist kein Nachweis, dass sämtliche Kindprozessausgaben oder ausschließlich intern erfasste Daten das Journal erreichen. Es wurden weder Daten/Logs des vorhandenen Dienstes noch andere Units untersucht. Die Fixtures nutzen lokale synthetische Repositories, nicht den Agent-Completion-, RustFS-/S3- oder allgemeinen Supportexportpfad. Der kombinierte AP03-Markerpunkt und die Produktfreigabe bleiben offen.

## Wiederholung

Das Linux/amd64-Testbinary (`go test -c ./internal/nativelab`), den aus demselben Checkout gebauten `urbackupos-source-exec` und die profilgeprüfte restic-Engine privat übertragen und die Prüfsummen auf dem Ziel vergleichen. Pro Test eine eigene neue, unprivilegierte Benutzerunit mit `StandardOutput=journal` und `StandardError=inherit` starten. `URBACKUPOS_NATIVE_JOURNAL_UNIT` entspricht exakt dem Unitnamen `ubos-ap03-native-<alphanumerischer Name>.service`; `INVOCATION_ID` stammt von systemd. Die vorhandenen Engine-/Launcher-/Laborparameter `URBACKUPOS_NATIVE_RESTIC_BIN`, `URBACKUPOS_NATIVE_SOURCE_EXEC_BIN`, `URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256` und `URBACKUPOS_NATIVE_LAB_PARENT` explizit setzen. Teiltest API mit `-test.run '^TestNativeServerOwnsPinnedLiteralRestoreWithoutSource$/^api$'` auswählen. Nur ein tatsächlich ausgegebener Prüfstatus mit Datensatzanzahl und ein bestandener nativer Test zählen gemeinsam als Nachweis.
