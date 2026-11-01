# Dauerhafter Restoreabschluss und historische Zielprüfung

31. Oktober 2026, #17/#14/#15. [Entscheidung/Sicherheitsvertrag](../architecture/2026-10-31-restore-completion-recovery.md). REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-006/008/011/012/016/020/021. Interner erster Linux/amd64-Whole-Root-Pfad, keine Produktfreigabe.

## Geändertes Verhalten

`CompleteRestore` teilt den vorhandenen Inhalts-/Metadatenowner und gibt erst nach tatsächlichem erneutem Datenvergleich sowie dauerhaft geschriebenem und erneut streng gelesenem Abschlussbundle ein internes `state.Outcome` mit `Committed`, bestätigter Prozessruhe und eigener Abschlussreferenz zurück. Die Referenz identifiziert den Restoreabschluss, keinen neuen Backuppunkt. Start-, Prozess-, Root-, Check- und Verifikationsbelege, Snapshot-ID/Cipherdigest und tatsächliche Zielidentität sind miteinander gebunden. Der native Snapshotzeitpunkt wird authentifiziert übernommen; der unabhängige CLIvergleich prüft ihn zusätzlich. Er ist keine Anwendungskonsistenz-/RPOgarantie und keine vollständige RTOmessung.

Ein vorhandener vollständiger Verifizierbeleg wird nicht als wiederverwendbare Befugnis behandelt: Erwarteter Katalog und wirkliche Daten/Metadaten werden unter aktuellem Claim/Vault erneut geprüft. Die ursprünglichen vollständigen Verifizierfakten bleiben unveränderlich; ihre Dauer/CheckedAt bezeichnen diese ursprüngliche Verifikationsphase. Nach dem Datenstrom wird die vollständige native Point-/Repositoryinventur erneut qualifiziert; nach dem Abschlussbundle werden Target-FDzustand, benannte Box, Parent und Claim erneut geprüft. Unvollständige Präfixe werden nicht fortgesetzt oder überschrieben.

Der Adaptercommitter ändert den Store nicht selbst. Erst das vorhandene gemeinsame `Store.Resolve` mit aktuellem gültigem Claim setzt Erfolg und gibt die gemeinsamen Ressourcenlocks atomar frei. Vorher bleiben Job und Sperren bestehen. Alte, falsche oder ungebundene Livehandles/Claims erhalten weder Erfolg noch weitere Secretausgabe.

## Wiederanlauf und gemeinsamer Anschluss

Nach neuer Übernahme der Runtime-/Sourceguards wird weiterhin die vollständige Backupinventur geprüft. Historische Restoreboxen kommen ausschließlich aus unveränderlichen privaten Runtimezielpins plus dauerhafter Storeabsicht. Start-/Planbindung einschließlich ursprünglicher Admission, erfolgreiche Prozessruhe, Root-/Inhaltsbelegkette, unveränderter Backuppunkt und tatsächlicher Zielroot müssen zusammenpassen. Aufruf-/Journaldaten minten keine Zielpfade. `restoretarget.Open` liefert dabei niemals Freshstatus.

Die gehaltenen privaten Elternroots werden ebenfalls begrenzt auf verwaltete `restore-*`-Namen inventarisiert: verwaiste, ungültige oder fremd zugeordnete Boxen sperren die globale Recoverybarriere. Unvollständige/widersprüchliche Journale und fehlende Ziel-/Pointidentität bleiben gesperrt und erhalten alle Daten.

Eine vollständige Verifikation ohne begonnenen Abschluss ist ein lesend rekonstruierbarer Kandidat; ein vollständiger Abschluss ist ein gebundener historischer Beleg. Beide werden unter neuer gültiger Reconciliationclaim tatsächlich erneut gegen native Inhalte geprüft, bevor der gemeinsame Store Erfolg übernehmen darf. Recovery allein setzt keinen Job erfolgreich. Für bereits erfolgreich abgeschlossene historische Jobs bleibt der Beleg ein Ergebnis zur damaligen Prüfung, keine Behauptung permanenter Inhaltsfrische restaurierter Nutzdaten.

Abgeschlossene inventarisierte Präfixe dürfen eine weitere neue Zielbox passieren. Der Ownercache prüft die vollständige Belegkette erneut und vergleicht die tatsächliche Boxidentität auch mit dem ursprünglichen Abschluss. Ein neuer Readybeleg für eine Ersatzbox genügt nicht. Keine automatische Targetlöschung oder Wiederverwendung.

Die bestehenden internen Adaptermethoden `Execute`/`Inspect` verbinden jetzt Restoreprozess, Rootmetadaten, Datenverifikation und Abschluss mit denselben Job-/Vault-/Prozessownern. Die automatischen Runnerarten bleiben ausdrücklich auf Backup begrenzt: Ganze Root `.` ist das erste qualifizierte Auswahlprofil; selektive/ungeeignete Zielabsichten brauchen zunächst passende gemeinsame Scope-/Claimadmission. Keine unqualifizierte Restorewerbung, die wartende unsupported Jobs konsumiert; öffentliche UI/API und Produktserver bleiben unverändert aus.

## Tatsächliche Prüfungen

- Anfängliches Compile-RED der neuen Abschlussvertragstests vor Implementierung; keine angeblich bereits bestandene funktionale Altversion.
- Neuer funktionaler RED im Abschlusscache: Ein gültiger Readybeleg wurde in einer frischen synthetischen Box mit geändertem tatsächlichem Root neu gebunden. Die erste Implementierung akzeptierte das trotz altem Abschlussroot. Der Regressionstest scheiterte tatsächlich; der Owner vergleicht jetzt auch die wirkliche Boxidentität mit dem Abschluss. Danach gesamte Restic-Unitprüfung bestanden. Kein realer Nutzerroot betroffen.
- Codec-/Bundlefälle: jedes der zehn Pflichtfelder fehlt bzw. ist null, veränderte Start-/Verifikations-/Zielbindung, ungültiger Quellzeitpunkt/Snapshot-ID und Überschreiben verweigert. Kein unbekannter Nullwert als expliziter Abschluss.
- Erster tatsächlicher kompletter Vorlauf 45,944 s: Runnerbackup → Store/Adapter schließen → Originalquelle fehlt → neue Runtime → echter Restore und Produktvergleich → Abschluss → aktuelle unabhängige Inspectprüfung → gemeinsamer Storeerfolg → erneuter Neustart/Inventur → zweiter Restore über gemeinsamen Execute/Inspect in andere Box.
- Neun neue native Entwicklungsfälle zusammen terminal bestanden in **255,098 s**: aktueller Abschluss; Neustart nach Abschluss vor Storecommit; Neustart nach Verifikation vor Abschluss; veränderte Inhalte nach Verifikation; unvollständiges Abschlusspräfix; alter verlorener Claim; verwaiste Box; widersprüchlicher Abschlussbeleg; nach dauerhaftem Abschluss verändertes Ziel beim Wiederanlauf. Positivfälle enden über neue aktuelle Claims im gemeinsamen Store erfolgreich; Negativfälle behalten Daten/Locks und melden keinen Erfolg. Der endgültige Matrixlauf ergänzt die unabhängig gelesene native Quellzeit und prüft die spätere vollständige Inventur nochmals.
- Go-Gesamttests und Vet bestanden; Race für `restic`, `restorebinding`, `restoretarget`, `state`, `jobs`, `server` bestanden. Windows/amd64 und macOS/arm64 gebaut; keine native Plattformfreigabe daraus.
- Abschlusscodec-Fuzzing mit zwei begrenzten Workern terminal bestanden: **2.573 Ausführungen in 11,007 s**, vier feste Startkorpora, zusätzliche interessante Fälle. Kein Beweis allgemeiner Parserfehlerfreiheit.
- Vollständige native Race-Matrix für den endgültigen Verhaltensstand terminal bestanden: **949,973 s**, einschließlich aller bisherigen Source-/Runner-/Server-/Gateway-/Vault-/Agent-/Restoreproben. Die 18 Managed-Restorefälle bestanden zusammen in **488,75 s**; aktueller Abschluss mit unabhängigem nativen Quellzeitvergleich und zweitem isoliertem Restore 55,56 s. Wegen der zusätzlichen echten Wiederanläufe und wiederholten Datenvergleiche explizites begrenztes Gesamttestbudget **20 Minuten**; Einzelclaims/-watchdogs wurden dadurch nicht verlängert. Nach diesem Lauf keine Änderung des Produktverhaltens; nur Kommentare und Nachweisdokumentation.

```bash
# Nur mit allen dokumentierten expliziten nativen Pins/Opt-ins und privatem Labparent:
go test -race ./internal/nativelab -count=1 -timeout=20m -v
```

Die Engine-/Supervisor-/Workerdigests bleiben unverändert; keine Helferbinärdatei neu gebaut oder während Nutzung ersetzt. Keine neue Fremdabhängigkeit, Sprache oder Stateschema-/Backupformatänderung. Alle Proben ausschließlich mit frischen privaten synthetischen Daten auf Rocky10, nicht auf 192.168.1.173; keine Produktionsdaten, Hostgeräte, Cloud-, Sleep-/Poweroff- oder Kostenänderung.

## Noch erforderlich

Gemeinsame Scope-/Claimadmission und automatischer Runneranschluss für die unterstützten Restoreauswahlen, vollständige selektive Wiederherstellung und öffentliche Vorschau/UI/API. Prozess-/Root-/Verifikationsabbrüche mit unvollständigen Präfixen bleiben bewusst unbekannt und gesperrt; deren vollständiger auditierter Betriebsabgleich/Targetretirement ist noch kein fertiger Operatorablauf. RTO über tatsächlichen Prozessstart bis nutzbaren Abschluss, Medien-/Platzmangel-/Stromausfall-/Dauertests und Mount-/Device-/ACL-/Fremdowner-/Plattformqualifikation bleiben offen. Unabhängige Sicherheits-/Betriebsabnahme, separate VM und sämtliche übrigen v1-Gates bleiben erforderlich. #17/#14/#15 und v1 nicht abgeschlossen.

## Bereinigte Prüfprotokolle

- [anfängliches Compile-RED](evidence/2026-10-31-restore-completion-red.txt).
- [funktionaler Ready-Rebinding-Regressionstest vor Korrektur](evidence/2026-10-31-restore-completion-ready-red.txt).
- [Restic-Unitprüfung bestanden](evidence/2026-10-31-restore-completion-unit.txt).
- [Go-Gesamttests bestanden](evidence/2026-10-31-restore-completion-go.txt).
- [betroffene Racepakete bestanden](evidence/2026-10-31-restore-completion-race.txt).
- [Abschlusscodec-Fuzzing bestanden](evidence/2026-10-31-restore-completion-fuzz.txt).
- [vollständige native Race-Matrix bestanden](evidence/2026-10-31-restore-completion-full-native-race.txt).

Nachweisabschluss am 1. November 2026; datierte Protokollnamen beziehen sich auf den begonnenen Entwicklungsblock.
