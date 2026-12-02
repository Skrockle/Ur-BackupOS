# AP05: VM-Abgleich der Linux-Dienstausgabe

1. Dezember 2026, #8. [Entscheidung](../architecture/2026-12-01-agent-service-native-output.md). Rocky/Linux amd64 `ur-backupos-dev`, UID 1000, ausschliesslich private synthetische Fixtures. Gepinnte restic-Engine; Testbinary und Source-Launcher beim Transfer per SHA-256 abgeglichen. Der AP03-Dauerdienst blieb aktiv.

- RED: Der echte mTLS-/Grant-/Launcher-Verbund in einem Testprozess mit regulaerer privater Ausgabedatei wurde vor dem Engine-Start am Launcher-Gate fuer FD 1 abgewiesen. `io-red.log`.
- GREEN: Derselbe Neuaufbau bestand nach interner Ableitung beider Ausgabepipes (8,66 s), einschliesslich exaktem Snapshot, Agentenstatus und inhalts-/metadatengeprueftem CLI-Restore. Kein natives JSON und keine Launcher-Rohdiagnose im Testlog. `io-green.log`.
- Separate transiente systemd-User-Unit mit `StandardOutput=journal` und `StandardError=inherit`, ohne Shell-Pipe: Der gleiche native Agentenlauf bestand (8,72 s). Readback per Invocation-ID `4f890c510c8245e786b691d9cdba5f4c` bestaetigte den exakten Testlauf und keine Engine-Rohzeile. `io-journal.QK65rGll/readback.log`. Das war eine Testeinheit, keine Agenteninstallation.
- Am vorherigen unveraenderten `main` (`4d19462`) bestand der Prozess-Lebenszyklus des separat gebauten Agenten inklusive verweigerter unsicherer Konfigurationsrechte, Stop, Neustart und begrenzter mTLS-Wiederverbindung (4,30 s, gemessene Pause 1,003 s, `lifecycle.log`). Auch die dortigen nativen Watchdog- und Quellenlauncher-Stoppkontrollen bestanden (8,99 s bzw. 33,46 s im jeweils gezielten Lauf).
- Der verwaltete Restore inklusive Wiederanlauf und atomarem Jobabschluss wurde auf der gleichen VM fuer einen Punkt des **lokalen Source-Runnerowners** bestaetigt (27,55 s, `native.log`). Das ist kein Produkt-Restore eines vom Netzwerkagenten erzeugten Punkts.

Artefakte unter `/home/admin/ap05-acceptance.US5QjNa2/`. Reproduzierbarer Regressionseinstieg mit den nativen Opt-ins: `go test -count=1 -v -run '^TestNativeAgentRunDoesNotInheritServiceLog$' ./internal/nativelab`.

Keine Aktivierung der Agenten-Completion. Weiterhin erforderlich: unveraenderliche, separat bereitgestellte Sollsicht, unabhaengiger terminierter Prozessbeleg desselben Agentenlaufs und dessen dauerhafte, nach Neustart pruefbare Aufnahme in den gemeinsamen Commit-/Restorepfad. Die normale Quelle und der laufende Dienst wurden nicht geaendert. Eine isolierte EROFS-Faehigkeitsprobe wurde vor Ausfuehrung vom Werkzeug blockiert; dieser Versuch ist kein Laufzeitnachweis.
