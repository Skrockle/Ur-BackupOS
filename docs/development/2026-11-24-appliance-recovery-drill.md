# AP20: Online-Verwaltungsstand, Recovery-Sperre und nativ restaurierter Punkt

24. November 2026, Gitea #23 (REQ-SELF-001/002; SEC-008/010/016/019/020). Reiner Entwicklungsnachweis für das [private Wiederaufbauprofil](../architecture/2026-11-24-appliance-recovery-drill.md).

Der gemeinsame lokale Runner sichert synthetische Daten mit dem gepinnten restic und bestätigt einen echten Job. Ein zweiter Job hat vor dem Export einen gültigen exklusiven Claim, ohne gestartet zu werden. Der vorhandene Vault-Export erzeugt eine konsistente SQLite-Onlinekopie und versiegelt diese zusammen mit der Vaultidentität für einen getrennten Recoveryempfänger. Anschließend werden nur die eigenen Testpfade für Originalquelle, Verwaltung, ursprüngliche Schlüssel und Exportstage umbenannt und ihre Abwesenheit geprüft.

- Ein falscher unabhängiger Recoveryschlüssel erzeugt weder Ziel-State noch Ziel-Vault. Der richtige Schlüssel restauriert beide unter neuen Pfaden; `recovery_pending` bleibt aktiv.
- Der gespeicherte bestätigte Job behält dieselbe Ausführungs- und exakte Snapshot-ID. Der frühere offene Versuch bleibt ohne Ergebnis im Abgleich, sein alter Claim wird verweigert. Neue Claims und sowohl Claim- als auch lokale Owner-Secretfreigaben werden verweigert; kein Aufruf des Secretverbrauchers.
- Native Repositoryliste enthält genau denselben Punkt. Der isolierte restic-Restore nutzt dessen aus dem **restaurierten State** gelesene Referenz. Originaldaten sind unter der früheren Quelladresse nicht verfügbar; 264 Manifestobjekte stimmen in Inhalt und Metadaten überein.

Ein Sandboxlauf und drei Linux-Läufe auf `ur-backupos-dev` unter UID 1000 vollständig bestanden; SHA-256-Readback von Testbinary und gepinntem restic vor den übertragenen VM-Läufen. Normale Go-Gesamtsuite bestanden. Der separate Repository-Testschlüssel kam aus der synthetischen Fixture und ging über die vorhandene Pipe an restic; weder Export einer Produkt-Repositoryidentität noch Entsperren des wiederhergestellten Verwaltungsvaults behaupten.

```bash
URBACKUPOS_NATIVE_RESTIC_BIN=/absoluter/privater/pfad/restic-ubos.1 \
URBACKUPOS_NATIVE_LAB_PARENT=/absoluter/privater/laborparent \
go test ./internal/nativelab -run '^TestNativeRecoveredStateKeepsPointButNotOldExecutionRights$' -v -count=1 -timeout=90s
```

Kein Ersatzhost- oder LUKS-Header-Nachweis, keine externen Recovery-/Update-Rootkeys, kein Controllerwiederanlauf in Produktion, kein S3-/USB-Profil. Der Test eröffnet keinen neuen Freigabe- oder Restorepfad.
