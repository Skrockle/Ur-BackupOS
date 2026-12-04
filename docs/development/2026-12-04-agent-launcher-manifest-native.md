# AP05: Launcher-Manifest im Agentenlauf, nativer Nachweis (Schritt 2b)

4. Dezember 2026, Projektentwicklung (Claude, Auftrag Justus), [#52](https://github.com/Skrockle/Ur-BackupOS/issues/52). Umsetzung von Schritt 2b aus der [Manifestentscheidung](../architecture/2026-12-04-agent-launcher-manifest.md); REQ-CLIENT-001/002, REQ-JOB-001, REQ-DATA-001; SEC-006/008/011/012/017/018.

## Umgebung

- Cloud-Entwicklungscontainer (Linux 6.18, Landlock verfügbar), **nicht** die Labor-VM 192.168.1.173. Kein VM-Nachweis im Sinne von AGENTS.md.
- `restic-ubos.1` aus der Herstellerquelle 0.19.1 (Quelldigest `bb9b1a19…` gegen `profiles.json`) mit Go 1.27.3 und dem fixierten Modulprofil gebaut; Binärdigest `0196ad08…` entspricht exakt dem Pin `nativeexec.ResticLinuxAMD64Digest`.
- Launcher `urbackupos-source-exec` und `nativelab.test` aus dem Arbeitsstand dieses Branches. Ausführung als unprivilegierter Benutzer (UID 1500) mit privatem Laborparent (0700), ausdrücklichem Opt-in über `URBACKUPOS_NATIVE_*`.

## Neue native Tests (alle PASS)

| Test | Belegt |
| --- | --- |
| `TestNativeSourceLauncherManifestRecordsSelectionBeforeData` | Manifestmodus mit Symlink und literalem Ausschluss: genau ein Snapshot mit vier Execution-Tags plus `ubos-role:manifest`, einziger Knoten ist die Manifestdatei, Inhalt besteht `sourcemanifest.Read`, Header aus dem Plan, Einträge gleich `BuildSelection`; Laufzeitdatei danach entfernt; der anschließende Datenlauf stimmt exakt mit dem Manifest überein; `check --read-data`. |
| `TestNativeSourceLauncherManifestExposesUnreadableFile` | Manifest listet die unlesbare Datei (nur Metadaten nötig). Die Engine erzeugt trotz Exit 3 einen Teilsnapshot ohne die Datei; der Abgleich gegen das Manifest scheitert. Das ist der RED-Fall, den Schritt 3 fencen muss. |
| `TestNativeSourceLauncherManifestDetectsChangedSource` | Datei zwischen Manifest und Datenlauf hinzugefügt: Abgleich scheitert (fail-closed für Live-Quellen). |
| `TestNativeSourceLauncherManifestRefusesUnattributedPlan` | Ohne Instanz oder native Repository-ID: Exit 126, kein Snapshot, keine Datei. |
| `TestNativeSourceLauncherManifestRefusesMissingSelection` | Fehlender gewählter Pfad: kein Snapshot. |
| `TestNativeSourceLauncherManifestRefusesExistingFile` | Vorhandene Datei unter dem festen Namen: Ablehnung, kein Snapshot, fremde Datei unverändert. |
| `TestNativeAgentRunWritesManifestBeforeData` | Echte Agentenkette (mTLS-Watch, age-Grant, Dispatch, gepinnter Launcher) mit Opt-in: ein Grant, zwei Starts, Manifestsnapshot zeitlich vor dem Datensnapshot, exakte Übereinstimmung, keine Locks, Claim bleibt `running` (kein Commit). |

Regression im selben Lauf: alle bestehenden `TestNativeSourceLauncher*`, `TestNativeOwnedReceipt*`, `TestNativeAgentRun*`, `TestNativeAgentCompletion*`, `TestNativeAgentGrant*` und `TestNativeAgentStart*` PASS (`TestNativeAgentRunMidRunVictim` übersprungen, braucht eigene Opt-in-Umgebung).

## Grenzen

- Der Projektionsvergleich in den Tests liest die Engine-Bäume über `cat blob`; der Completion-Owner nutzt seinen authentifizierten Katalog (`VerifyManifest`) erst in Schritt 3.
- Kein Serveranschluss, keine Admission, kein Produkt-Restore, keine Retentionkopplung, keine Änderung an der Quarantäne. Das Agenten-Opt-in bleibt bis Schritt 3 ohne Produktkonfiguration.
- VM-Lauf auf 192.168.1.173 steht aus und gehört zu Schritt 3.

## Schritt 3a: Serverabgleich (nativ, gleicher Container)

Zusätzlich PASS mit demselben Aufbau: `TestNativeAgentCompletionVerifiesSnapshotAndResolvesJob` (Manifest und Datenpunkt vollständig: Evidenz, Resolve; zweiter Manifestsnapshot derselben Execution: `VerifyCompletion` verweigert; stille Läufe und alte Locks fencen weiter), `TestNativeAgentCompletionRejectsIncompleteSelection` (Teilpunkt ohne `expected.txt`: `VerifyCompletion` liefert `ErrIdentity`, kein Beleg zum Resolve), `TestNativeAgentRunTiesWatchGrantLauncherAndServerCompletion`, `TestNativeAgentPointProductRestore` (Produkt-Restore bei vorhandenem Manifestsnapshot im Repository), `TestNativeAgentRunRestartsAfterAgentDeathMidRun` jeweils mit Manifest-Opt-in. Unit: `internal/state` (Resolve ohne oder mit fehlerhafter Evidenz bleibt gefencet), `internal/restic` (Manifestpunkt-Zuordnung), `internal/backuptags`.

Befund: restic liefert `dump --archive tar` für eine einzelne ausgewählte Datei den rohen Inhalt, kein Tar; der Leser nimmt deshalb den Rohstrom (streng, begrenzt auf 1 GiB). Weiterhin kein VM-Nachweis, keine Aufhebung der Quarantäne.

## Labor-VM-Lauf (4. Dezember 2026, 18:48 bis 18:51 UTC)

- Umgebung: VM 192.168.1.173 (ur-backupos-dev) als `admin`, UID 1000, CapEff/CapPrm/CapAmb = 0, SELinux Enforcing, kein sudo. Code frisch von GitHub, `main` = `c521d1bc7f9710de932cce3a002076bc01c5f7b4` (PR #83; PR #82 ist Vorfahr); Gitea-Checkout nicht benutzt. Build auf hermes@192.168.1.68 mit go1.27.4 linux/amd64, `CGO_ENABLED=0`, `vcs.modified=false`.
- Ergebnis: **13 von 13 PASS**, 0 FAIL, 0 SKIP, 172 s: `TestNativeAgentCompletionVerifiesSnapshotAndResolvesJob`, `TestNativeAgentCompletionRejectsIncompleteSelection`, `TestNativeAgentRunWritesManifestBeforeData`, `TestNativeAgentPointProductRestore`, `TestNativeAgentRunRestartsAfterAgentDeathMidRun`, `TestNativeAgentRunTiesWatchGrantLauncherAndServerCompletion`, `TestNativeAgentRunMissingSourceRightsFencesCompletion` und die sechs `TestNativeSourceLauncherManifest*`.
- SHA-256 auf der VM zurückgelesen: `restic-ubos.1` `0196ad08…` (gleich Pin), `urbackupos-source-exec` `bb21098a…`, `nativelab.test` `a6cb4316…`.
- Grenzen: Der optionale Host-Journal-Scan (`URBACKUPOS_NATIVE_HOST_JOURNAL=1`) war nicht aktiv; der Marker-Scan der State-Dateien lief. Nur synthetische Daten; die Testverzeichnisse liegen privat (0700) unter `/home/admin` und auf hermes. Kein Produktbetrieb, keine Aufhebung der Quarantäne.

## Nach Aufhebung der Quarantäne: Produktserver mit Completion-Profil (4. Dezember 2026)

`agent_completion_server_test.go` betreibt einen Serverprozess mit Managed Identities, Agent-Dispatch (inklusive Grant-Auslieferung) und `agent_completion`-Profil als einzigen Besitzer der Controllerseite. Der Agent nutzt den Produktions-mTLS-Client (PKI-Identität) und den gepinnten Launcher mit Manifest-Opt-in. Der Test claimt, bindet, vergibt Grants, verifiziert und resolvet nichts von Hand und liest nur das Ergebnis über die Admin-API und nach dem Stopp aus dem State.

- `TestNativeAgentCompletionServerProcessCommitsManifestRun`: Der Server dispatcht von selbst, liefert das Passwort, verifiziert Daten- und Manifestpunkt und committet. Die Referenz ist der einzige Datenpunkt, das Repository enthält genau einen Daten- und einen Manifestpunkt, keine Locks, `check --read-data` ok, Marker-Scan der State-Dateien sauber.
- `TestNativeAgentCompletionServerProcessRefusesRunWithoutManifest`: Ohne Opt-in entsteht ein gültiger Datenpunkt, der Server committet nicht; der Claim bleibt `running` ohne Referenz.

Nativer Lauf im Cloud-Container (nicht Labor-VM): beide PASS. Der Commit-Test ruft zusätzlich den Host-Journal-Scan auf.

VM-Lauf (4. Dezember 2026, 19:15 UTC, VM 192.168.1.173, `admin` UID 1000, ohne Capabilities, SELinux Enforcing, Build auf hermes mit go1.27.4, Commit `0a12e4c9`, Stand vor dem Journal-Scan): beide Tests PASS, dazu 16 von 16 PASS in der Regression (`TestNativeAgentCompletion*`, `TestNativeAgentRun*`, `TestNativeAgentPointProductRestore`, sechs `TestNativeSourceLauncherManifest*`, ein Skip für den Hilfsprozess). `restic-ubos.1` `0196ad08…` gleich Pin, `urbackupos-source-exec` `c0740cd4…`, `nativelab.test` `ca02cb00…`. Der Host-Journal-Scan lief auf der VM nur im Zusatzlauf der bestehenden Agentenkette (PASS, Unit-Journal sauber), nicht für den neuen Servertest; dieser ruft ihn jetzt selbst auf und braucht dafür noch einen VM-Lauf in einer Unit `ubos-ap03-native-*.service`.
