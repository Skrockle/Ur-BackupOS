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
