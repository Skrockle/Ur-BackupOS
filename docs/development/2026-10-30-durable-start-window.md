# Dauerhafte Startfrist, Schema 10 und Angebotsformat 2

Entwicklung zu #14/#15/#28, REQ-ARCH-002, REQ-JOB-001/003, SEC-008/011/012/019/020/021. [Sicherheitsentscheidung](../architecture/2026-10-30-durable-start-window.md), [Arbeitsvertrag](../superpowers/plans/2026-10-30-durable-start-window.md). Rocky10 192.168.1.119, Linux/amd64, Go 1.27.3. Keine Prüfung auf der separaten Labor-VM 192.168.1.173.

## Verhalten

Die konkret zugelassene Startfrist wird jetzt mit ExecutionID, Claim, Ressourcenlocks und Poolstart atomar gespeichert. `execution_admissions` enthält höchstens einen Datensatz je aktuellem Jobrun (maximal 4096), keine unbeschränkte Versuchshistorie. NULL bezeichnet eine unbekannte historische Admission; 0 eine bekannte unbeschränkte neue Admission; positive Nanosekunden eine konkrete Startfrist. `Claim.StartBeforeKnown` unterscheidet diese Fälle ausdrücklich.

Claimprüfung und Inventur lesen die gespeicherte Frist. Abweichende oder entfernte Claimfristen, fehlende/fremde Admissionzeilen und ungültige Kalenderwerte sperren den Zugriff. Leaseerneuerung erhält die Frist auch über Fensterende hinaus. Eine neue tägliche Poolöffnung darf nicht dieselbe Ausführung erneut zum Start zulassen. Native Reconciliation bleibt inspect-only; erst nach nachgewiesener Abwesenheit kann eine neue Ausführung ihre eigene Admission erhalten. Beim sicheren Rückgang nach queued wird der aktuelle Datensatz im selben Commit entfernt; wiederholtes DeferUnstarted wächst deshalb nicht unbegrenzt. Unbekannte oder bereits gestartete native Artefakte werden dabei nicht gelöscht.

Angebotsformat **2** bindet dieselbe Frist. Das Feld `start_before` ist ausdrücklich erforderlich, auch für bekannte unbeschränkte Admission (Nullzeit als Zeitstring); fehlendes Feld, JSON-null und alte Angebotsversion werden abgewiesen. Persistierte Statusbeobachtungen behalten Format **1**. Der Watchdog erlaubt Leaseerneuerung, jedoch keine Startfriständerung. Der verschlüsselte Secretpayload bindet dieselbe Frist an Agent/Job/Execution/Policy/Quelle/Repository. Der private Launcherplan muss exakt zur Offerfrist passen. Laufende Offers/Heartbeats bleiben nach Fensterende gültig; nur neue Starts sind gesperrt.

Dies verlangt gemeinsame Provisionierung der Entwicklungsversionen von Controller, Agentclient und Launcher. Kein Fallback auf alte Angebote ohne Fristbindung. Die HTTP-Routen ändern sich nicht. Es entsteht kein öffentlicher Secretgrantendpunkt und keine Start-/Commitautorität aus Metadaten, age-Entschlüsselung oder Launcherexit.

## Explizite Migration und Recovery

`state-migrate --dir STATE --backup NEUER-PRIVATER-PFAD` migriert unterstützte Schemata 1–9 ausschließlich nach verifizierter nativer Vorherkopie. Server/Open führt keine automatische Migration durch. Bereits vorhandene ExecutionIDs erhalten eine unbekannte historische Frist, keine erfundene unbeschränkte Freigabe. Beim regulären Open werden alte aktive Claims unverändert gefencet und reconciling. Frische Reconcilingclaims können native Zustände untersuchen; sie dürfen keinen neuen Start auslösen.

Alte Recoveryarchive 4–9 werden ausschließlich in einem neuen isolierten Ziel übernommen, auf Schema 10 gebracht und bleiben recovery_pending. Originalarchive/-datenbanken bleiben erhalten. Schlüssel, Widerrufe, Statusbeobachtungen und native Abschlussreferenzen werden nicht neu erzeugt oder umgedeutet. Unbekannte historische Admission verschwindet erst bei einer bereits anderweitig sicher belegten Rückkehr nach queued; darauf folgt eine neue Ausführungsidentität.

## Prüfungen

- RED/GREEN: bestehende Claimprüfung verlor eine endliche Startfrist; neuer Regressionstest schlug vor Implementierung funktional fehl und besteht danach.
- Frische Claimprüfung, Inventory und Leaseerneuerung erhalten die Frist. Derselbe Job wird über einen ganzen späteren Pooltag mit erlaubten kurzen Renewals am Leben gehalten; das neue Fenster erzeugt keine neue Startberechtigung. Manipulierte Frist/Knowledgeflag, fehlende/fremde Zeile und ungültiger Zeitwert werden abgewiesen; Locks bleiben erhalten.
- Echte fehlgeschlagene SQLite-Admissioninsertion rollt Claim, Attempt, Poollast_start und Locks zurück. Zwanzig sichere Verschiebungen erhalten die begrenzte aktuelle Zuordnung, ohne Historywachstum.
- Schema-9-Migration ohne implizites Open, native Vorherkopie, Prozessverlust vor Commit, unveränderte Originalbytes und Fortsetzung geprüft. Alte aktive Ausführung erhält nur unbekannte inspect-only-Admission; neue Admission erst nach sicherer Abwesenheit. Verschlüsselte Vaultbytes, Widerruf und persistierte Format-1-Statusbeobachtung bleiben erhalten. Vorhandene Migrations-/Crashmatrix und isolierte Recoveryarchive 4–9 geprüft.
- Wiredecoder verweigert alte Version, fehlende/null-Frist und unzulässigen Kalender. Watchdog stoppt bei Fristwechsel. Secretgrant verweigert geänderte/entfernte Frist und fehlende Admission; verschlüsselter Grant mit endlicher Frist lässt sich nur im passenden Kontext öffnen. Laufendes Offer bleibt nach Fensterende sichtbar. Launcher verweigert eine Planfrist, die von der gebundenen Offerfrist abweicht.
- Native gezielte Probe bestanden (24,067 Sekunden): tatsächlich abgeschlossenes Backup um eine exakte Schema-9-Metadatenfixture ergänzt, explizit auf 10 migriert, natives Journalinventar abgeglichen, Originalquelle umbenannt und manifestgeprüft isoliert restauriert. Zweite Probe verbindet einen dauerhaften endlichen Poolclaim, frischen **synthetischen** Lastbeleg, Storeangebot, Vaultgrant, Agentenempfänger, Passwortpipe und echten Source-Launcher mit Backup/Restore. Controllerclaim bleibt geschützt running; es wird kein Abschluss erfunden. Vorhandene native Fensterendeprobe ebenfalls bestanden.

Go-Gesamttests, Vet, Gesamtrace und Crossbuilds Windows/amd64 sowie macOS/arm64 bestanden. Vollständige native Race-Störmatrix bestanden (234,087 Sekunden), einschließlich echter Migration eines nativen Backupabschlusses, isoliertem Restore, mTLS-/Append-only-/Vault-/Ownerpfaden, verlorenen Prozessen/Verbindungen, Landlock und Deskriptorprüfung. Crossbuilds und synthetische Lastbelege sind keine tatsächliche Plattform-/Last-/Stromfreigabe.

Entwicklungslauncher aus 1ef40cd+dirty, kein signiertes Releaseartefakt:

| Profil | SHA256 |
| --- | --- |
| source-exec-admission-dev, CGO=0 | `f030cf10ec8167d0db6db7c6b55eefb94f184ec176df2479558134c6e3f9b3d4` |
| source-exec-admission-race | `c93022fd52a4cf48fc82c2841a5f03d4b2ec8ab31cb98c7b75ffe3bd617bb07b` |

Gepinnte externe Engines unverändert gemäß [Buildprofilen](../../deploy/backends/README.md). Protokolle unter `work/qualification-logs/2026-10-30-durable-window-{focused,go,race,native,full-native}.txt`, zur Veröffentlichung vor Commit geprüft. Keine Produktionsdaten, Hostgeräte, Cloudziele, Energie-/Kostenänderungen oder Migration vorhandener Nutzerdaten.

## Offene Integration und Freigaben

Der Block bindet die gemeinsame dauerhafte Admission an vorhandene Metadaten-, Secret- und Launcherbausteine. Die native Kette ist eine isolierte Ownerintegration mit synthetischem Lastbeleg, kein laufender Remoteagentendienst. Konkreter Agent-/Sourceowner unter dem gemeinsamen Runner, Registry-/Mount-/Repository-/Helperadmission, native Abschluss-/Quieszenzbelege und kontrollierte Provisionierung bleiben offen. Kein Jobabschluss aus Agentmeldung oder Launcherexit.

Separate Labor-VM, reale Hostlast/PSI, Plattform-/NAS-/Hardware-/Energie-/unabhängige Sicherheits-/Betriebsabnahmen und erfolgreicher aktueller CI-Gate fehlen weiterhin. AP04/AP05/AP18 und v1 bleiben offen. Keine Produktaktivierung durch Schema 10.

## Versionierte Protokolle

[Go-Gesamttests](evidence/2026-10-30-durable-window-go.txt), [fokussierter Modellstand](evidence/2026-10-30-durable-window-focused.txt), [Gesamtrace](evidence/2026-10-30-durable-window-race.txt), [native gezielte Probe](evidence/2026-10-30-durable-window-native.txt) und [vollständige native Racematrix](evidence/2026-10-30-durable-window-full-native.txt) enthalten geprüfte synthetische Ausgaben. Der fokussierte Modellstand entstand vor den letzten zusätzlichen Migrationsregressionen; der spätere Go-/Race-Gesamtlauf enthält auch diese.

English compatibility note: Upgrade controller, agent client and source launcher together. Offers require version 2 and an explicit start_before value; missing/null deadlines and version-1 offers fail closed. Durable status observations retain version 1. Upgrade schemas 1–9 explicitly with a verified before-copy; historical unknown admission only permits reconciliation, never a new launch. These are Rocky10 development results, not remote-agent or release qualification.
