# Exklusive Restorezielbox am nativen Adapter

31. Oktober 2026, #17/#14. [Entscheidung, Sicherheitsbewertung und Arbeitsvertrag](../architecture/2026-10-31-restore-target-box.md). REQ-RESTORE-001/002, REQ-ARCH-002, REQ-JOB-001; SEC-006/011/012/016/019/020/021. Begrenzte Entwicklung und echte lokale Integration, keine Restorejob- oder Produktfreigabe.

## Verhalten

Der gemeinsame `restoretarget`-Baustein reserviert Job/Policy/Execution/Versuch, Intentdigest und privaten Zielfingerprint dauerhaft **vor** der ersten Zielmutation. Anschließend wird unter einem gehaltenen opaken Zielparent ausschließlich `mkdir` für einen neuen festen Executionnamen verwendet. Vorhandene Verzeichnisse und Symlinks werden niemals übernommen. Box-/Parentflush und Readybeleg binden die tatsächliche Directoryidentität. Das Journal liegt außerhalb aller Workerwurzeln. Kein Löschen, Überschreiben oder zufälliger Retryname.

Ein Livehandle prüft Root-/Pfadidentität, Zielprofil, unveränderte vollständige Journalbelege und leeren Inhalt. `TakeFresh` liefert genau einmal einen Ziel-FD, auch bei parallelen Aufrufen. Eine wiedergeöffnete Box erhält diesen Status nie, selbst wenn sie leer ist. Vollständige historische Boxen können ausschließlich zur vertrauenswürdigen Inspektion geöffnet werden. Teilinhalte bleiben erhalten. Fehlende Readybelege, Root-/Boxtausch, unsichere Rechte und Flushfehler werden verweigert; nach Fehlern keine automatische Fortsetzung.

`Adapter.PrepareRestoreTarget` verbindet diesen Baustein mit dem gemeinsamen aktuellen Claim/Admission und der frischen nativen Point-/Vaultprüfung. Tatsächliche bekannte Adapterwurzeln werden zusätzlich gegen den Zielparent geprüft, auch wenn eine private Registrierung ihre Schutzliste unvollständig angegeben hat. Journalname und Pfad stammen ausschließlich aus der privaten Adapterruntime und geprüften ExecutionID. Keine Root-/Digest-/Vaultautorität aus Netzwerkeingaben.

Der Anschluss benötigt das ausdrücklich bei Provisionierung gepinnte private `Config.RestoreTargets`. Standard false bleibt bytegleich für ältere Runtimes; aktivierte Bundlebytes passen nicht zu einer älteren/abgeschalteten Definition. Kein automatischer Umbau bestehender Runtimes. Server-LocalJobs reicht dieses Entwicklungsflag nicht durch; die normale ClaimScope bleibt backup. Kein öffentlicher Startendpunkt und kein versteckter Restoreworker.

Jeder vorhandene Targetjournaleintrag sperrt derzeit weitere Anlage und die globale Recoverybarriere. Fehler nach möglicher Anlage markieren den Adapter unsicher. Das verhindert das Ignorieren eines Teilziels, ist aber **noch keine vollständige Restore-Recoveryimplementierung**. Der produktive Prozess-/Abschlussowner muss diese Inventur übernehmen, bevor dieses Entwicklungsprofil aktiviert wird. Ein Ziel-FD ist kein Backendabschluss und ersetzt keine erneute aktuelle Claim-/Guard-/Point-/Secret-/Prozessprüfung.

## Tatsächliche Nachweise

Rocky10 **192.168.1.119**, Go 1.27.3, Linux/amd64, ausschließlich neue private synthetische Fixtures. Keine Produktionsdaten, Hostgeräte, Hostmount-/Energie-/Cloud-/Kostenaktionen. Separate VM **192.168.1.173** weiterhin ohne Zugang und ohne Testnachweis.

- Frische leere Box, idempotentes Close, Wiederöffnung ohne Freshstatus, anderer Versuch, Teilinhaltserhalt und Ablehnung vorhandener leerer Ziele geprüft.
- Box-/Parenttausch, Symlink, überlappendes Journal, manipulierte/ungültige Kennungen/Scopes/Digests und fehlender Readyabschluss geprüft.
- Acht parallele Aufrufe liefern genau einen Freshdescriptor. Funktionaler RED/GREEN-Regressionsnachweis: Ein nach Prepare fehlender Readyabschluss durfte zunächst noch einen Descriptor liefern; die frische Journalprüfung verweigert dies jetzt.
- Injizierter Verzeichnisflushfehler und tatsächlicher separater Go-Testprozessverlust nach mkdir/vor Targetflush behalten Reservation und Box ohne Ready. Wiederöffnung und Retry werden verweigert. Dies ist kein physischer Stromausfallnachweis.
- Runtimeopt-in-/Downgradeabwehr und tatsächlicher Adapterpfadschutz trotz unvollständiger Registrierungs-Schutzliste geprüft.
- Echter SourceProcess/Runner/Vault-Abschluss, Controllerneustart, Pointprüfung ohne Originalquelle und unabhängiger Restore mit **264 identischen Manifesteinträgen**. Anschließend tatsächlicher aktueller Adapterclaim → erneute Vault-/Pointprüfung → exklusive journalgebundene Box → genau ein Live-FD. Kein Restoreprozess gestartet und kein Restorecommit erfunden. Nach nachweislich nicht gestartetem Prozess wird der Testclaim zurückgegeben; beim erneuten Öffnen verhindert das Targetjournal dennoch Recovery. Box bleibt erhalten. Gezielter abschließender nativer Racelauf **23,577 Sekunden**, bestanden.

Go-Gesamttests, Vet, Windows/amd64-/macOS/arm64-Crossbuilds und betroffene Pakete unter Race bestanden. Die vollständige native Racematrix bestand in **355,505 Sekunden** einschließlich Server/Vault/Gateway/Source/Namespace/Restore/Wiederanlauf und neuer Zielboxkette. Anschließend wurde die Prüfung auf bereits vorhandene Targetjournale zusätzlich innerhalb der exklusiven Adapterreservierung wiederholt, damit eine überholte Beobachtung vor der Pointprüfung keinen zweiten Pendingtarget zulässt (funktionaler RED/GREEN-Nachweis). Nach dieser eng begrenzten Korrektur bestanden erneut Paket-Race, gezielte echte native Zielboxkette, Go/Vet und Crossbuilds. Die große Matrix gehört zum Stand vor dieser letzten Reservierungsprüfung; unveränderte übrige native Pfade wurden nicht nochmals vollständig wiederholt. Keine neuen Fremdmodule und keine State-/Backupformatänderung. Das neue private Runtimefeld ist unveränderlich gebunden.

## Offene v1-Arbeit

Produktiver gepinnter Restorelauncher mit privater Namespaceansicht und Watchdog, genaue Start-/Secret-/Guardfreigabe, vollständige Target-/Prozessinventur, unabhängiger dauerhafter Inhalts-/Metadatenabschluss und UI/API fehlen weiterhin. Auch ein Restore-only-Recoveryprofil ohne Quellprofil fehlt: Die bereits laufende native Pointprüfung funktioniert ohne Originalquelle, aber Wiederöffnung des heutigen Backup-/SourceProcess-Runtime verlangt weiterhin seine Quelle. Für den spezifischen Targetjournal-Recoverytest wird ausschließlich die synthetische Quelle deshalb wieder an ihren bisherigen Pfad zurückgelegt; kein Ersatz für den fehlenden source-unabhängigen Wiederanlaufnachweis.

Fremde Eigentümer/ACLs, Plattform-/NAS-/Medien-/Hardware-/Wake-/Watt-/Recoverymatrix, unabhängiger Sicherheits-/Betriebsreview und die bekannten Source-Landlockgrenzen bleiben offen. #17/#14 und v1 werden nicht als abgeschlossen markiert. Aktuelle CI wird nach dem Push gesondert geprüft; bisherige Läufe wurden vor Ausführung durch Konto-/Ausgabenlimit gesperrt.

## Bereinigte Evidenz

[Go-Gesamttests](evidence/2026-10-31-restore-target-go.txt), [Paket-Race einschließlich Crash-/Journal-/Reservierungsregressionen](evidence/2026-10-31-restore-target-race.txt), [abschließende gezielte native Racekette](evidence/2026-10-31-restore-target-native-race.txt), [vollständige native Racematrix vor letzter Reservierungsprüfung](evidence/2026-10-31-restore-target-full-native-race.txt).
