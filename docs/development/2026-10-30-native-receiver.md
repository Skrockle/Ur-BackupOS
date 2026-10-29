# Kontrollierter nativer Empfangsprozess

30. Oktober 2026, AP04/#14 mit AP03/#13, auf Rocky10. Kein VM-.173-/Betriebs-/Releasebeleg.

`internal/restreceiver` startet ausschließlich das fixierte rest-server-0.14.0-ubos.1-Profil über einen gehaltenen geprüften Binärdeskriptor. Schutzflags sind fest: privates Datenroot, privater Unix-Socket, Proxyidentität, Private-Repos, Append-only, aktive Uploadprüfung und begrenzte Quote (16 MiB bis 1 PiB). Keine freie Kommandozeile, keine automatisch erzeugten Repositories und keine Secrets/Transportpasswörter. Runtime und Datenroot müssen private kanonische getrennte Verzeichnisse sein; Initialisierung und erneutes Öffnen sind getrennte APIs.

Private unveränderliche Runtimebindung fixiert Engineversion/-digest, Datenroot und Quote. Zusätzliche Runtime- und Datenrootguards verhindern konkurrierende Owner auch über verschiedene Runtimeverzeichnisse. Sie werden an den echten nativen Prozess vererbt. Der gemeinsame `internal/nativeexec` übernimmt jetzt den bereits geprüften Hash-/FD-/Umgebungs-/Prozessgruppenpfad; restic nutzt dieselbe Primitive weiter. Kein zweiter Shell- oder Laborcontroller.

Normaler Stop cancelt den eigenen Prozess, bestätigt Wait und tatsächliche Gruppenquieszenz, bevor die Guards geschlossen werden. Unbestätigter Stop behält die Schutzbindung. Vorhandene native Repositorylocks werden niemals angefasst. Ein alter Socket wird ausschließlich im privat gehaltenen Runtimeverzeichnis, bei passender Dateisorte/Rechten und bestätigter Nichterreichbarkeit entfernt. Ein erreichbarer Socket, eine Symlink-/reguläre Datei oder ein anderer unklarer Fehler wird nicht als stale behandelt.

Echte opt-in-Probe mit aktualisierter rest-server-Binärdatei: FD4 und FD5 des laufenden nativen Kindes identifizieren exakt Runtime- und Datenrootguard; zweiter Owner auf derselben Runtime blockiert; anderer Runtimepfad auf dasselbe Datenroot ebenfalls blockiert. Veränderte Quote wird beim Open abgewiesen. Stop/Wait bestätigt; Wiederöffnung verarbeitet nur den eigenen inaktiven Socket und startet neu. Nach erneutem Stop ist der Datenrootguard wieder erwerbbar. Diese Diagnose benutzt den PID nur zum Lesen tatsächlicher Kinddeskriptoren, nicht als Erlaubnis zum Signalisieren oder Entsperren fremder Prozesse.

Die bestehende komplette mTLS-/Append-only-/Quoten-/Restoreprobe nutzt jetzt diesen gemeinsamen Prozessowner und besteht weiterhin. Tests für falschen Enginepin vor Runtimeanlage sowie aktive/stale/falsche Socketobjekte bestehen ohne native Engine. [Vollständige eigene Race-Matrix](evidence/2026-10-30-native-receiver-race.txt), einschließlich realer nativer Store/Vault/Runner- und Netzproben: native Gruppe 113,030 Sekunden; State 52,193 Sekunden. Vet/Format und Cross-Builds aller Pakete Windows/amd64 und macOS/arm64 bestanden. Diese Cross-Builds sind keine native Receiverfreigabe dort; der Enginepfad bleibt Linux/amd64.

Reproduktion mit den drei Opt-ins aus dem [Gatewaynachweis](2026-10-30-rest-gateway.md):

```bash
go test ./internal/nativelab -run '^TestNative(Receiver|RESTGateway)' -v -count=1 -timeout=3m
```

Alle Daten synthetisch und neu isoliert, kein dauerhafter Hostdienst. Die native Binärdatei stammt aus dem fixierten [geprüften Lieferprofil](../../deploy/backends/README.md). Keine Host-/Mount-/Sleep-/Poweroff-Aktion.

Noch offen: Anschluss dieses opaken geprüften Prozessowners an den bestehenden dauerhaften HTTPS-/Agentidentitätsowner und die gemeinsame Job-/Secret-/Commitsteuerung. Kein frei konfigurierbarer Socketproxy als Ersatz dafür. Ebenso offen bleiben reale Unix-/Host-/Mounttrennung, physische Ausfall-/Plattform-/Dauerbetriebs-/Sicherheitsabnahmen sowie VM 192.168.1.173. `backup_ready` unverändert false; AP03/AP04 nicht schließen. Ein vollständiger abrupt erzwungener Eltern-/Hostverlust ist nicht allein durch FD-/Guard- und normale Stopproben als qualifiziert behauptet.
