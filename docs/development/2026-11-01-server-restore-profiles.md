# Serverjobowner: private Restoreprofile

1. November 2026, #17/#14. REQ-ARCH-002, REQ-RESTORE-001/002; SEC-006/008/011/016/020.
[Entscheidung und Schutzprüfung](../architecture/2026-11-01-server-restore-profiles.md).

## Verhalten

`local_jobs.restores` ist optional. `destinations` enthält explizite Tripel `registry`, `destination_id`, `policy_id`; `automatic` und `literal_v2` bilden die bereits vorhandenen manifestgebundenen nativen Fähigkeiten ab. Alle Registryprofile und die Runtime müssen vorher passend provisioniert sein. Der Server initialisiert, migriert oder repariert nichts. Standard ohne Block bleibt Backup-only. Historische anders gepinnte Runtimes werden nicht hochgestuft.

Profile werden ausschließlich mit `restorebinding.Open`/`Lookup` geladen; Quelle/Repository/Policy müssen zur lokalen Konfiguration passen. Kein Root/Digest aus HTTP. TLS, Witness, Receiver, State, Vault, Engine, Helper, Scratch, Runtime und andere Profile bleiben außerhalb der Restoreeltern. Registrybundles liegen zudem außerhalb aller Workerwurzeln. Ein fehlerhafter späterer Eintrag publiziert keine Teilfähigkeit.

Bei explizitem Restoreblock darf ausschließlich der ursprüngliche Source-Leaf fehlen: kanonischer vertrauenswürdiger Elternpfad, tatsächliches Nichtvorhandensein durch Lstat und unveränderter nativer Source-/Runtimepin. Dangling Links, Aliaseltern und fehlende andere Roots bleiben Fehler. Backup verlangt weiter das ursprüngliche gehaltene Quellprofil; keine Ersatzquelle.

## Tatsächliche Nachweise auf Rocky10

- Regression zunächst rot: fehlende Originalquelle blockierte Server-Restorestart; danach grün. Backup-only weiterhin verweigert, dangling Symlink und fehlendes Repository verweigert.
- Konfiguration: Standard, Whole-Root, explizites Literalprofil, manuell; leere/duplizierte/fehlende/falsche Profile, falsche Quellbindung, TLS-Schlüssel im Restoreparent, Roottausch und spätes Teilversagen. Keine Zielanlage und keine publizierte Teilfähigkeit.
- Native Opt-in-Probe `TestNativeServerOwnsPinnedLiteralRestoreWithoutSource`: erst tatsächlicher gemeinsamer Runnerbackup, dauerhafte Restoreabsicht über bestehenden Storeowner, Owner/Store geschlossen, Originalquelle umbenannt. Server öffnet exakt provisioniertes Literalprofil, übernimmt queued Restore selbst, liefert Status über echtes mTLS. 257 selektierte Einträge unabhängig auf Inhalt und Metadaten verglichen; ein Versuch, dauerhafter Commit, gemeinsamer Owner/Store gejoint. Erneuter tatsächlicher Serverstart einschließlich Recoverybarriere liefert denselben erfolgreichen Auftrag über mTLS. `/readyz` bleibt 503.
- Native erster Lauf ohne Race: 27,871 s (noch nur Konstruktor-Wiederöffnung). Endgültiger erweiterter Lauf mit Race und tatsächlicher Server-Recovery: PASS 37,001 s, Test 35,97 s. Nur synthetische private Ressourcen; keine Host-/Cloud-/Poweraktion.
- `go test ./...`, `go vet ./...`, `git diff --check` bestanden. Server-Race separat bestanden; endgültiger Wiederholungslauf nach Registry-Workerabschirmung ebenfalls geprüft.

Verwendete native Pins unverändert aus dem [vorherigen integrierten Literalnachweis](2026-11-01-managed-literal-restore.md): restic 0.19.1, rest-server 0.14.0, privater Literal-v2-Helper; im endgültigen Lauf qualifizierte Race-Helperdatei SHA256 `eafc49714d88208cd636870d58d54dde442fca160ca2db669d5a7370bc51f18d`. Keine signierten Produktartefakte daraus ableiten.

## Weiter offen

Öffentlicher Restore-Anlage-/Vorschau-/Dateiauswahlablauf und Browserbedienung werden hier nicht aktiviert. Die Testabsicht wurde vorher durch den gemeinsamen internen Storeowner angelegt. Unabhängige Sicherheits-/Betriebsabnahme, weitere Rechte-/ACL-/Plattformprofile, volle Ziele/Ausfälle und separate Labor-VM 192.168.1.173 bleiben offen. Keine v1-Abnahme, kein geschlossener AP08.
