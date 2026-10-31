# Dauerhafter Restoreprozess am gemeinsamen nativen Adapter

31. Oktober 2026, #17/#14. Ergänzt [Restoreabsicht](2026-10-31-durable-restore-intents.md), [Zielbox](2026-10-31-restore-target-box.md) und [Produktlauncher](2026-10-31-restore-launcher.md). Entwicklungsentscheidung, keine Produktfreigabe. REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-006/010/011/012/016/019/020/021.

## Entscheidung und Arbeitsvertrag

Der bestehende restic-Adapter verbindet jetzt seine aktuelle Claim-/Vault-/Point-/Zielboxkette mit dem tatsächlichen gepinnten Restoreprogramm. Source und Restore teilen die private IO-/Wait-/Receiptpipeline, nicht nur den Supervisorwatchdog. Keine zweite Leaseerneuerung oder Jobsteuerung: tatsächliche Caller behalten die bestehende Runnererneuerung; der Prozessfeed prüft die aktuelle gemeinsame Claimbindung. Standard/Serverprofil und normale Claimscope bleiben bis zum unabhängigen Abschlussowner unverändert gesperrt für Restore.

Vor Zielanlage: ausdrückliches privates Runtimeopt-in, vorhandener gepinnter Prozessowner, aktuelle unveränderte Restoreabsicht und unterstützte Auswahl prüfen. Zielbox ausschließlich neu über den bestehenden Owner vorbereiten. Vor Secret-/Prozessstart denselben erfolgreichen Pointjob und tatsächliches natives Inventar unter aktuellen Locks erneut prüfen; bloße frühere Beobachtung genügt nicht. Danach neuen Fresh-FD genau einmal übernehmen, privaten Startbeleg dauerhaft publizieren und unmittelbar vor Planemission die frische Claimbindung prüfen.

Startjournal bindet Instanz, Job/Execution/Versuch, unveränderlichen Intent-/Ziel-/Planfingerprint und tatsächliche Boxidentität. Der Planfingerprint schließt erneuerbare Leasezeit aus, bindet aber die ursprüngliche unveränderliche Startfrist und alle übrigen Profil-/Punkt-/Ziel-/Scopefelder. Prozessjournal entsteht erst nach tatsächlichem Wait/privatem Supervisorbeleg; es bindet den Startdigest und konservative Prozessfakten/Fehlerklasse. Start oder Ergebnis unvollständig: vorhandenes Ziel erhalten und Adapter fencen. Fremde/mutierte/unvollständige/nicht kanonisch gebundene Belege verweigern. Kein Erfolgsjournal aus stdout oder einem Agentbericht.

Das Ergebnis ist ausdrücklich **nur Prozessbeobachtung**, kein `state.Committed`. Exit 0 und privater Beleg erlauben keinen Jobabschluss. Unabhängiger Inhalts-/Pflichtmetadatenabgleich und dauerhafter Ergebnisowner folgen auf derselben Kette; danach tatsächlicher Runneranschluss und Target-/Prozessrecovery. Bis dahin bleiben Targetjournale in der globalen Recoverybarriere gesperrt. Keine automatische Wiederverwendung eines gestarteten oder unklaren Ziels, keine Rückgabe als frisch, keine Bereinigung.

## Sicherheitsprüfung

Schutzgüter: bestehende Punkte/Originale, neue oder partielle Zielbox, Secrets, Claims/Locks, private Journale. Neue Eingaben bleiben opake private Zielbindung und tatsächlicher gemeinsamer Claim. Kein freier Zielpfad, Secretreferenz oder Kommando aus HTTP. Ungeprüfte Auswahl vor Mutation verweigern. Scoped Vaultfreigabe ausschließlich durch gemeinsamen Store; Passwortpipe und getrenntes Scratch außerhalb Journals. Parent-/Workerbelege bleiben außerhalb der Enginerechte.

Fehlerfälle: stale/reconciling/revoked claim, Fristablauf, Root-/Profil-/Cipherwechsel, falsche Policy, Audit-/Journal-/Zielvollstand, Pipelineabbruch und verlorener Supervisorbeleg. Secrets nicht erneut für eine bereits reservierte Execution freigeben; alle Callback-/Feed-/Waitbesitzer vor Adapter/Storeclose joinen. Unbekannte Ruhe oder nicht dauerhaft bestätigter Beleg führt zu Fencing. Prozessmetadaten enthalten nur IDs/Digests und feste Fehlerklassen, keine Backendausgaben oder Schlüsselwerte.

## Ausführung und Nachweise

Zuerst strikte Journal-/Status-/Digest-/Pflichtfeld-/Wiederöffnungs-/Korruptionsfälle. Bestehende Sourcepipeline auf gemeinsamen IOowner überführen und vollständig regressieren. Echte Nativekette: Runnerbackup → erfolgreicher Punkt → Restoreabsicht/privates Zielprofil → aktueller Restoreclaim/Vault → exklusive Box → gepinnter Namespaceprozess → privater dauerhafter Prozessbeleg → unabhängiger Testmanifestvergleich ohne Originalquelle. Wiederholung/stale claim/unsupported Auswahl/fehlender Beleg/Journalvollstand dürfen keinen neuen Start oder erfundenen Jobcommit produzieren. Go/Vet/Race/Crossbuild und tatsächliche native Matrix getrennt von Produkt-/Plattformfreigabe.

Keine Schema-/Backupformatänderung und kein öffentlicher Endpunkt. Nur neue private synthetische Fixtures auf Rocky10; separate VM bleibt ungeprüft. Keine Produktionsdaten/Geräte/Hostmount-/Energie-/Cloud-/Kostenaktionen. Vollständiger Abschluss/Recovery, Auswahl, source-unabhängiger Runtimewiederanlauf, Plattform-/ACL-/Hardware-/Betriebsgates und unabhängiger Review bleiben vor v1 erforderlich.
