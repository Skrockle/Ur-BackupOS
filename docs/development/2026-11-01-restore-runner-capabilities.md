# Gemeinsamer Runner mit begrenzten Restorefähigkeiten

1. November 2026, #17/#14/#15. [Entscheidung/Sicherheitsvertrag](../architecture/2026-11-01-restore-claim-capabilities.md). REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-006/008/011/012/016/020/021. Erstes internes Linux/amd64-Whole-Root-Profil; keine Produktfreigabe.

## Geändertes Verhalten

Der gemeinsame `ClaimScope` kann ausdrücklich Policy, opake Ziel-ID/Digest und Auswahlprofil `whole-root` deklarieren. Die bestehende Claimtransaktion liest passende dauerhafte Restoreabsichten vor Versuchserhöhung und Lockvergabe. Nur genau gebundene Ziele mit Auswahl `.` werden übernommen. Selektive, fremde oder historische Absichten ohne vorhandene Requestmetadaten bleiben wartend mit Versuch 0 und ohne neue Sperren. Ein vorhandener beschädigter Request wird als Fehler behandelt, nicht als gewöhnliche Nichtübereinstimmung ignoriert.

Die interne Liste enthält höchstens 256 Fähigkeiten; doppelte/ungültige Paare, unbekannte Profile/Policies, ungültige Digests und nicht abgedeckte als restorefähig beworbene Policies werden verweigert. Bestehende vertrauenswürdige Scopes ohne Liste behalten ihre bisherige Semantik. Fähigkeiten sind keine Benutzerrechte, Start-, Secret- oder Abschlussbefugnis; alle bisherigen frischen Prüfungen bleiben Pflicht.

Der Runner friert den vollständigen Scope per gemeinsamer Kopie ein. Der Router verbindet weiterhin disjunkte Policies und identische Arten. Eingeschränkte Restorefähigkeiten werden pro Policy erhalten und unabhängig zurückgegeben; Mischung mit historisch unbeschränkter Restoreadmission wird verweigert. Dadurch wird eine Einschränkung nicht versehentlich durch die Vereinigung zum unbeschränkten kartesischen Scope.

Der native Runtimeowner aktiviert automatische Restorejobs nur mit privatem manifestgebundenem `RestoreJobs` zusätzlich zu SourceProcess, Targetopt-in und passenden Zielpins für jede beworbene Policy. Standardruntimes/Produktserver bleiben unverändert aus. Fehlende Auswahl-/Zielunterstützung wird nicht durch wiederholtes Claim/Fehlschlagen kaschiert. Restoreausführung und Reconciliation verwenden denselben Runner/Store/Vault und die vorhandenen Prozess-/Root-/Inhalts-/Abschlussowner, keine eigene Restorewarteschlange.

## Tatsächliche Nachweise

- Anfängliches Compile-RED der Capability-/Runtimevertragstests vor Implementierung.
- Funktionale Router-REDs: Die erste Vereinigung verlor die eingeschränkten Fähigkeiten; die Mischung mit einem unbeschränkten Restorechild wurde ebenfalls akzeptiert. Beide Tests scheiterten tatsächlich und bestehen nach der Korrektur.
- Gemeinsame State-/Jobs-/Resticpakete bestanden. Scopefälle mit selektiver Absicht, gleichem Ziel-IDnamen aber fremdem privaten Root/Fingerprint, historischem Job ohne Request und passendem Whole-Root-Job: ausschließlich der passende Job wird geclaimt/aufgelöst, die drei ungeeigneten bleiben unberührt. Alte unbeschränkte interne Scopes funktionieren weiterhin. Kopien bewahren die laufende Autorität vor Calleränderungen.
- Nativer Vorlauf auf Rocky10 terminal bestanden in **51,528 s**: zwei Fälle mit tatsächlichem gemeinsamen Runnerbackup, geschlossenem Controller/Adapter, fehlender Originalquelle und danach automatischem Restore bzw. neuem Reconciliationclaim nach dauerhaftem Abschluss vor Storecommit. Beide enden über Produkt-Daten-/Metadatenprüfung und gemeinsamen atomaren Storeerfolg. Unabhängige Manifestvergleiche passen; die drei ungeeigneten Absichten vor dem passenden Job bleiben Versuch 0 ohne Ausführung, fremdes Ziel leer, Locks anschließend freigegeben. Ein Runner pro Controllerlebenszyklus, kein zweiter Restorecontroller.
- Go-Gesamttests, Vet, Race für State/Jobs/Restic/Server und Windows/amd64-/macOS/arm64-Crossbuilds bestanden. Die vollständige native Race-Gesamtmatrix endete terminal erfolgreich in **1.030,796 s**. Die beiden neuen automatischen Runnerfälle bestanden darin gemeinsam in **61,83 s** (30,53 / 31,30 s), einschließlich aller übrigen bisherigen nativen Source-/Server-/Gateway-/Vault-/Restore-/Watchdogfälle. Zusätzlicher State-Negativfall prüft beschädigte vorhandene Auswahlmetadaten: Fehler statt gewöhnlichem Skip, Transaktion hinterlässt Queue/Versuch/Token/Locks unverändert. Die Routervalidierung erfolgt vor der begrenzten Scopekopie; die nachträglich verschobene Validierungsreihenfolge und neue Negativprobe sind zusätzlich unter Race geprüft. Der gezielte native Race-Nachlauf für den unveränderten gültigen Routerpfad und beide automatischen Runnerfälle bestand anschließend terminal in **77,627 s** (Router 16,11 s, Runnerfälle 60,48 s). Danach keine Produktcodeänderung. Engine-/Helperpins unverändert, keine Stateschema-/Backupformatänderung und keine produktive Fremdabhängigkeit.

## Freigabegrenzen und nächste Arbeit

Die erste automatisch übernehmbare Auswahl ist die ganze Root. Selektive Wiederherstellung bleibt v1-Anforderung; öffentliche Vorschau, UI/API, unterstützte Auswahlprofile und nachvollziehbare Betriebsabläufe für unvollständige/gesperrte Targets sind weiterhin erforderlich. Interner Scope ist keine Aussage dynamischer Quell-/Hostverfügbarkeit und keine Abkürzung der tatsächlichen nativen Qualifikation. Kernel-/Namespace-/Mount-/Device-/ACL-/Fremdowner-/Medien-/Platzmangel-/Dauer-/Energie-/Plattformprüfungen und unabhängige Abnahmen bleiben offen.

Nur frische private synthetische Testdaten auf Rocky10, keine VM-192.168.1.173-Qualifikation. Keine Produktionsdaten, Hostgeräte, Cloud-/Sleep-/Poweroff-/Kostenänderung. #17/#14/#15 und v1 bleiben offen.

## Bereinigte Prüfprotokolle

- [anfängliches Capability-Compile-RED](evidence/2026-11-01-restore-capabilities-red.txt).
- [funktionale Router-REDs](evidence/2026-11-01-restore-router-red.txt).
- [anfängliches Runtimeopt-in-Compile-RED](evidence/2026-11-01-restore-job-optin-red.txt).
- [zusätzliche State-/Korruptionsfälle bestanden](evidence/2026-11-01-restore-capabilities-final-unit.txt).
- [finale Scope-/Router-Negativfälle unter Race bestanden](evidence/2026-11-01-restore-capabilities-final-race.txt).
- [Go-Gesamttests bestanden](evidence/2026-11-01-restore-runner-go-final.txt).
- [betroffene Paket-Raceprüfung bestanden](evidence/2026-11-01-restore-runner-race.txt).
- [vollständige native Race-Matrix bestanden](evidence/2026-11-01-restore-runner-full-native-race.txt).
- [gezielter finaler nativer Race-Nachlauf bestanden](evidence/2026-11-01-restore-runner-native-final.txt).
