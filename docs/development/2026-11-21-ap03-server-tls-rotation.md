# AP03: Wechsel des Server-TLS-Schlüsselpaars im isolierten VM-Test

21. November 2026, [AP03/#6](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/6), SEC-004, SEC-008. Ergänzt die [VM-Infrastrukturqualifikation](2026-11-16-ap03-vm-infra-qualification.md), die bereits den Wechsel der **Agentenidentität** nachweist. Dieser Test prüft separat das Zertifikat der **Serverseite**.

`TestServerTLSKeyPairRotationPreservesStateAndClientTrust` in `internal/server/server_test.go` startet den Go-Server mit eigenem synthetischem State an einem dynamischen Loopback-Port. Der ursprüngliche Leaf wird bei einem CA-geprüften mTLS-Handshake bestätigt. Nach sauberem Shutdown verweigert der Server den Start mit neuem Zertifikat und altem Schlüssel. Mit dem passenden neuen Schlüssel präsentiert er beim nächsten Start exakt den neuen Leaf, erlaubt das bisherige Clientzertifikat und zeigt weiterhin den vorhandenen State. Ein Client ohne Zertifikat erhält vor und nach dem Wechsel den TLS-Alert `certificate_required`; ein Timeout oder Verbindungsabbruch zählt nicht als Nachweis. Kein Insecure-Fallback, keine Änderung an produktiver Logik.

- Entwicklungsumgebung: zehn Wiederholungen bestanden; `go test ./...`, `go vet ./...`, `make fmt-check` und `git diff --check` bestanden.
- `ur-backupos-dev` (Linux/amd64, unprivilegiert UID 1000): fünf Wiederholungen bestanden. Separates Testverzeichnis im Benutzer-Home, nur synthetische Daten. SHA-256 des übertragenen und abgeglichenen Testbinaries: `e9af1d7eb14cf7466664809a13897f20d8b17b04ecd7f2282293425f7745b63a`. Der bestehende AP03-Dienst blieb aktiv. Kein Zugriff auf dessen State oder Schlüssel, kein Neustart des Dienstes.

**Grenze:** Das Ergebnis bestätigt Start, Fehlerverhalten und Wiederanlauf desselben Test-States beim Leaf-/Schlüsselwechsel unter unveränderter CA. Es ist kein Nachweis für Hot Reload, CA-Wechsel, aktualisierte Betriebszertifikate oder Produktfreigabe. Die allgemeinen Supportexporte sind nicht Teil dieses Nachweises.
