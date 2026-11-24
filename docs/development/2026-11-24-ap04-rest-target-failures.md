# AP04: Natives REST-Backup bei vollem oder unerreichbarem Ziel

24. November 2026, Gitea #7. Entwicklungsnachweis für den Linux/amd64-REST-Pfad (`REQ-DATA-001`, `REQ-JOB-001`, `SEC-007`, `SEC-009`, `SEC-012`, `SEC-020`). Keine Betriebs- oder Produktfreigabe.

## Befund und Änderung

Das Lieferprofil führte seit November den reproduzierten rest-server-Digest, der Laufzeitowner erwartete noch den alten. Der neue Abgleichtest scheitert mit altem Code genau an den unterschiedlichen Hashes und besteht mit synchronisiertem Einzelpin. Das geprüfte Binary kann den privaten Empfangsdienst starten. Keine Zweitfreigabe, keine Änderung an der Toolversion, kein Formatwechsel und keine Migration bestehender Bindungen. Siehe [Entscheidung](../architecture/2026-11-24-rest-receiver-pin.md) und [Buildprofile](../../deploy/backends/profiles.json).

## Ausgeführte VM-Probe

`TestNativeRESTGatewayUsesMTLSAndAppendOnlyIsolation` lief als unprivilegierter Nutzer dreimal auf `ur-backupos-dev` und einmal auf der Entwicklungssandbox, mit verifizierten Buildprofil-Digests für restic 0.19.1 und rest-server 0.14.0-ubos.1. Jeder Lauf erzeugt ein eigenes privates Repository, einen eigenen Unix-Socket und ein synthetisches TLS-Profil auf Loopback. Es wurde kein gemeinsam genutztes Speichermedium gefüllt und kein bestehender Dienst unterbrochen.

| Probe | Beobachtetes Ergebnis |
| --- | --- |
| Kontrollbackup und isolierter mTLS-Restore nach Umbenennen der Originalquelle | Ein Snapshot; vollständiges Manifest mit 264 Einträgen identisch, einschließlich Inhalts-Hashes, Typ, Modus, mtime, user-xattr und Linkstruktur. |
| Restore mit falschem Repositoryschlüssel bei gültigem mTLS | restic Exit 12, kein Zielverzeichnis. |
| Backup mit 24 MiB synthetischen Zufallsdaten bei 20 MiB Empfängerquote | HTTP 507, restic Exit 1, keine Snapshot-Zusammenfassung, kein zusätzlicher Snapshot; Originalsnapshot bytegleich, Locks leer. |
| Backup nach bestätigtem Stop des eigenen Empfangsprozesses | Gateway meldet HTTP 502; nativer Retry wird an der Acht-Sekunden-Frist abgebrochen, keine Snapshot-Zusammenfassung, kein zusätzlicher Snapshot; Originalsnapshot bytegleich. |
| Verbleibender Bestand nach beiden Fehlern | Lokales `check --read-data` und isolierter Restore ohne Originalquelle, dieselben 264 Manifesteinträge. |

## Reproduktion

```bash
export URBACKUPOS_NATIVE_RESTIC_BIN=/absoluter/privater/pfad/restic-ubos.1
export URBACKUPOS_NATIVE_REST_SERVER_BIN=/absoluter/privater/pfad/rest-server-ubos.1
export URBACKUPOS_NATIVE_LAB_PARENT=/absoluter/privater/laborparent

go test ./internal/restreceiver -run '^TestReceiverPinMatchesBuildProfile$' -count=1
go test ./internal/nativelab -run '^TestNativeRESTGatewayUsesMTLSAndAppendOnlyIsolation$' -count=3 -v -timeout=4m
```

Ein voller REST-Quotenbereich und ein nicht erreichbarer privater HTTP-Backendprozess sind geprüft; kein physisch volles Dateisystem, keine S3-Störung und kein Netzwerkausfall zwischen getrennten Hosts. Die Probe beobachtet den nativen Snapshot und dessen Restaurierbarkeit, keinen Controller-Jobstatus. Quellreads und Netzbytes wurden hier nicht gemessen.
