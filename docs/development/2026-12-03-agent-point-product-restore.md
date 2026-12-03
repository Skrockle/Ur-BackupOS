# AP05: Produkt-Restore eines Agentenpunkts (restore-only Bindung)

Datum: 3. Dezember 2026. Gitea #8. Entscheidung: [restore-only Bindung](../architecture/2026-12-03-agent-point-product-restore.md) (vorlaeufig). Voraussetzung: gepinnte Engine restic 0.19.1 (0196ad08...), gepinnter Source-Launcher, Labor-VM 192.168.1.173.

## Ziel und Umfang

Der Produkt-Restore (`/api/v1/restores/preview` + `/api/v1/restores`, lokaler Jobowner) soll einen Punkt wiederherstellen, den der Netzwerkagent erzeugt und der unabhaengige serverseitige Completion-Owner committet hat. Die Agentenquelle existiert auf der Appliance nicht. Die Aenderung ist auf den Claim-Scope des lokalen Runners und die Punkt-Evidenz der restore-only Bindung begrenzt; kein Rollout, keine UI-Anbindung, keine Quarantaene-Aenderung, keine Abnahmeaenderung.

## Umsetzung

- `native.Binding.RestoreOnly` (Manifest, `omitempty`): restore-only verlangt lokales Repository, aktives `RestoreTargets`/`RestoreJobs`, keinen Quellprofil; `SourcePath` ist nur der native Restore-Praefix (`<snapshot>:<pfad>`). Quellpfad-Existenz, Quellprofil, Pfadueberlappung, Workerwurzel und Zielwurzel-Isolation behandeln den Clientpfad nicht als Appliance-Pfad.
- `state.ClaimScope.RestoreOnly`: die Policy bleibt fuer `restore` claimbar und ist fuer jede andere Art (backup, archive, prune, catalog, unbekannt) gesperrt. `Validate` weist unbekannte/doppelte IDs und eine Katalogfaehigkeit fuer restore-only zurueck.
- Adapter: `binding()` lehnt Backup-Inspect/Execute fuer restore-only ab (zweite Grenze neben dem Scope); `Recover` ignoriert restore-only Richtlinien bei Lock-/Journal-/Digest-Abgleich, uebernimmt aber laufende Fremdausfuehrungen nicht als Konflikt; `nativeInventory` verlangt fuer restore-only Punkte gueltige Tags und Rohdigest statt eines lokalen Operationsjournals; `nativePointDigest` bindet Instance, Policy, Job, Execution, Hostname und Pfad an die Jobzeile (`state=succeeded`, Referenz = Snapshot-ID).
- Historische Re-Verifikation (`restoreEvidence`, `rejectionEvidence`) liest bei restore-only den Punkt unter dem eigenen aktuellen Claim erneut aus dem Repository; der lokale Journalpfad bleibt unveraendert.

## RED (vor der Implementierung beobachtet)

- `internal/restic` `TestRestoreOnlyBindingDoesNotClaimBackup`: `local runner claimed the restore-only policy: agent-daily` — der lokale Runner claimte den queued Backup-Job der Agentenrichtlinie.
- `internal/server` `TestRestoreOnlyBindingIsNoLocalWorkerRoot`: `restore-only binding demanded a local source: local job protection unavailable` — der Clientpfad wurde als lokale Workerwurzel verlangt.
- `internal/server` `TestRestoreOnlyBindingOpensRestoreProfileWithoutLocalSource`: `restore-only binding rejected by the restore profile: private server restore profiles unavailable` — das private Restoreprofil liess sich ohne lokale Quelle nicht oeffnen.

## GREEN (ausgefuehrt)

- `go test ./internal/restic ./internal/jobs ./internal/state ./internal/server` gruen, inklusive `TestRestoreOnlyScopeRefusesEveryNonRestoreKind` (alle Nicht-Restore-Arten gesperrt, Validierung fail-closed), `TestRestoreOnlyBindingContractFailsClosed` (ohne Restoreprofil, Katalog, Netzwerkrepository, Quellprofil, fehlendes Repository abgelehnt), `TestRestoreOnlyBindingRejectsCatalogCapability`.
- Volle Suite ohne Opt-ins `go test ./...` gruen; `gofmt -l .` leer; `go vet ./...` gruen; `make fmt-check` gruen; `python3 scripts/doc-audit.py` -> `doc-audit: OK (251 Markdown-Dateien geprueft)`.
- Regressionslauf des bestehenden Produkt-Restores auf der Labor-VM: `TestNativeServerOwnsPinnedLiteralRestoreWithoutSource` (api/browser-form/browser-catalog) PASS, 93,55 s, Log `~/ap05-agent-restore.nxA0PdS4/native-managed.log`.

## Nativer Lauf (Labor-VM 192.168.1.173, unprivilegiert als UID 1000)

- Verzeichnis (neu, 0700, nur eigenes Fixture): `/home/admin/ap05-agent-restore.nxA0PdS4`; Laborwurzel `lab-parent`, `lab-parent-managed`.
- `TestNativeAgentPointProductRestore`: PASS, 24,89 s, Log `~/ap05-agent-restore.nxA0PdS4/native.log`. Ablauf: vollstaendige Agentenkette (mTLS-Watch, gebundener Grant, gepinnter Launcher-Backup, terminales `ended`, unabhaengiger Completion-Owner verifiziert und committet den Punkt), Originalquelle ueber `os.OpenRoot`/`RemoveAll` entfernt, Serverstart mit restore-only LocalJobs-Bindung, `/api/v1/restores/preview` (200, keine Zielanlage) und zweimal `/api/v1/restores` (202, idempotent), Job `succeeded` in einem Versuch, 6-Eintrag-Abgleich von Inhalt, Modus, mtime, Benutzer-xattr, Hardlink-Identitaet, Symlinktext und externem Ziel; Marker-frei (63 Dateien, 303493 Bytes). Ein gleichzeitig queued Backup-Job derselben Agentenrichtlinie blieb `queued`/Versuch 0.
- Binaries (SHA-256): Testbinary `nativelab-agent-point.test` `f3769636aa6bea5e348b09d34dc70d113289511ae6556fa8e57a680198759611`; Source-Launcher `urbackupos-source-exec` `89857073654e56d5c8f0a3fcc1cff8489cfe3a5a56f0d4def441edda1f6cf58c` (aus diesem Worktree gebaut, `CGO_ENABLED=0`, `-trimpath -buildvcs=true`); Engine `restic-ubos.1` `0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e` (aktiver Pin `nativeexec.ResticLinuxAMD64Digest`).

## Grenzen und Befunde

- Kein Rollout, keine oeffentliche UI/API-Freigabe, keine Aenderung an Quarantaene oder v1-Abnahme. Der Agentenpunkt bleibt Quarantaene; der Nachweis gilt fuer das private Entwicklungsprofil und den lokalen restic-Pfad.
- **Befund POSIX-ACL:** Eine Datei mit benanntem ACL-Benutzer laesst sich im Produkt-Restore nicht wiederherstellen. `restoreview` mappt genau eine UID/GID in den privaten User-Namespace; ein ACL-Eintrag mit anderer UID wird vom Kernel mit `EINVAL` abgelehnt (`"xattr.LSet /target/hard-link system.posix_acl_access: invalid argument"`). Nachgestellt auf der VM: `setfattr` aehnlich via Python `os.setxattr("f","system.posix_acl_access", ...)` in der Host-NS erfolgreich, in `unshare -Ur` `[Errno 22] Invalid argument`. Der lokale Restore-Owner fenced in diesem Fall (Exit 1, kein falscher Erfolg); die Testfixture des neuen Nachweises traegt deshalb keinen benannten ACL-Eintrag, sondern Inhalt, Modus, mtime, xattr, Hardlink und Symlinks. Der direkte CLI-Restore (aeltere AP05-Probe) kann ACLs wiederherstellen, weil er nicht in der Restore-NS laeuft. Das ist eine offene Produktluecke fuer ACL-Metadaten, keine Folge dieser Aenderung; eine Aenderung der Namespace-Mappings ist sicherheitsrelevant und hier nicht angefasst.
- Der Punktbeleg der restore-only Bindung stuetzt sich auf die vom Completion-Owner committete Jobzeile plus native Tags/Rohdigest; ein kompromittierter Agent, der Tags faelscht und den Completion-Owner taeuscht, bleibt ausserhalb dieses Vertrags. Keine unabhaengige Inhalts-/Sollprovenienz (siehe Quarantaene).
- Nicht geprueft: Restart mitten im Agentenpunkt-Restore mit restore-only Bindung, S3/REST-Repositories (fail-closed abgelehnt), Katalog fuer Agentenpunkte (abgelehnt), Windows/macOS, Mehrzielprofile.

## Offene Fragen ohne gute Empfehlung

- Soll die Restore-NS mehrere UIDs mappen (ACL-Restore) oder bleibt ACL-Restore eine dokumentierte Grenze des privaten Profils? Beides hat Sicherheits- und Portabilitaetsfolgen; ohne Messung der namensbasierten ACL-Faelle keine Empfehlung.
- Wie soll die Evidenzkette fuer Agentenpunkte um eine unabhaengige Sollauswahl erweitert werden (Quarantaene-Aufhebung)? Haengt an #8/AP05 und ist hier nicht entschieden.
