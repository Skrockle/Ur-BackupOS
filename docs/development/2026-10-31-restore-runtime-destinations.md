# Gepinnte private Restoreziele

31. Oktober 2026, #17/#14/#15. [Entscheidung und Schutzvertrag](../architecture/2026-10-31-restore-runtime-destinations.md). REQ-ARCH-002, REQ-RESTORE-001/002; SEC-006/008/011/012/016/020/021. Voraussetzung für die Inventur historischer Restorejournale, keine vollständige Recovery-/Produktfreigabe.

## Verhalten und Integration

Der vorhandene native Adapter verlangt bei `RestoreTargets=true` jetzt eine ausdrücklich provisionierte private Liste `RestoreDestinations` und SourceProcess. Die opaken Werte stammen unverändert aus `restorebinding.Registry`; es gibt keinen JSON-/Pfadkonstruktor und keine öffentliche Zielanlage. Die Konfiguration erhält eine eigene Slice-Kopie. Der Runtimebeleg bindet deterministisch sortierte Ziel-/Policy-/Source-/Repository-IDs und Fingerprints; letztere enthalten den ursprünglichen Rootpfad und dessen gespeicherte Identität.

Vor Init/Open werden alle Ziele und ihre tatsächlichen Roots geprüft: höchstens 32 Einträge, kein leeres/gefälschtes Binding, doppelte Paare, fremder Scope, überlappender Controller-/Source-/Repository-/Profil-/Scratch-/Helperpfad, andere Rootidentität oder Alias unter anderer ID. Ein Root darf ausdrücklich mehreren Policies unter derselben Ziel-ID dienen. Ein weiterer Root unter derselben ID bleibt verboten. Die gemeinsame Prüfung wird von Pointqualifikation, Targetvorbereitung und Root-/Inhaltsinspektion verwendet: Ein gültiges fremdes privates Profil erteilt keine Runtimeautorität.

Die bisherigen nativen Tests provisionieren ihre vorhandenen Ziele jetzt vor Runtimeinitialisierung und nutzen anschließend genau diese Bindings. Kein zweiter Registrycontroller, kein Schema-/Backupformat-/Engine-/Helperwechsel. Standardruntimes ohne Targets serialisieren weiterhin ohne das optionale Manifestfeld. Historische opt-in Runtimes mit abweichendem Manifest werden ausdrücklich verweigert; keine stille Erweiterung oder Umschreibung.

## Nachweise

- Erwartetes anfängliches Compile-RED der neuen Config-/Pin-Vertragstests dokumentiert; kein behaupteter funktionaler Lauf des vorherigen Codes.
- Unitfälle prüfen fehlende/deaktivierte Ziele, fehlenden SourceProcess, leere Bindings, Duplikate, fremde Policy/Source, Controllerüberlappung, Root-/IDalias und Rootersatz. Manifeständerung und fremdes privates Profil werden verweigert. Reihenfolge ändert Pins nicht; ausdrücklich geteilter Root unter derselben ID bleibt möglich.
- Erster nativer Vorlauf auf Rocky10: gemeinsamer Runnerbackup → Controller/Adapter geschlossen → Originalquelle fehlt → gepinnte Runtime wieder geöffnet → wirklicher isolierter Restore → vollständiger Produkt-Inhalts-/Metadatenvergleich von 265 Einträgen. Bestanden in 20,99 s. Früher Ziel-Reopen-Vorlauf 3,75 s; der endgültige Racefall erweitert ihn um einen echten Point und gültige fremde Restoreabsicht.
- Go-Gesamttests, Vet, betroffene Racepakete (`restic`, `restorebinding`, `restoretarget`, `jobs`, `server`) und Windows/amd64-/macOS/arm64-Crossbuilds bestanden. Crossbuilds sind keine Plattformqualifikation.
- Native Race-Prüfung der tatsächlich betroffenen Targetfälle: alle **neun Managed-Restorefälle bestanden in 190,94 s**, einschließlich tatsächlichem Quellenverlust/Neustart, Supervisorverlust, manipulierten Inhalten/Metadaten, unvollständigen Journalen und Claimverlust. Intent-/Target-Recoveryfall bestanden in 22,35 s; historischer unvollständiger Targetpräfix bleibt auch ohne Originalquelle gesperrt.
- Der kombinierte Erstlauf endete dennoch nach **222,789 s mit Fehler**: Im neuen Zieltest verglich die Assertion die Anzahl sämtlicher Auditereignisse über die Anlage einer neuen Restoreabsicht hinweg. Deren legitimes `restore.requested` wurde fälschlich als Secretfreigabe gewertet. Keine Produktänderung als Reaktion: Assertion prüft jetzt die vollständige unveränderte Menge der tatsächlichen `secret.released`-Ereignisse, einschließlich verweigerter Freigabeversuche. Nur der geänderte Fall wurde erneut ausgeführt: **Race PASS, 10,585 s insgesamt / 9,56 s Test**. Die übrigen oben genannten Fälle bleiben die tatsächlich bestandenen Einzelfälle des Erstlaufs; kein erfundener vollständig grüner Gesamtlauf.
- Der endgültige neue Fall verwendet einen echten erfolgreich abgeschlossenen Point sowie eine gültige aktuelle Restoreclaim mit gültiger fremder privater Zielabsicht. Pointqualifikation und Targetvorbereitung verweigern diese ohne zusätzliche Secretfreigabe, Targetdateien, Targetjournal oder Jobcommit. Fehlende/geänderte/duplizierte Konfigurationsziele und ein ausgetauschter Elternroot sperren Wiederöffnung; das exakt zurückgebrachte Original öffnet und inventarisiert sich wieder. Unveränderte übrige native Tests werden nicht als erneut ausgeführt ausgegeben.

Nur frische private synthetische Testdaten auf Rocky10. Keine Produktionsdaten, Hostgeräte, Cloud-/Power-/Kostenänderung. Vorhandene qualifizierte Engine-/Launcherdigests unverändert, kein Helperneubau erforderlich.

## Offener Abschluss

Die neue Liste ermöglicht dem folgenden Recoveryowner, alte Journale gegen feste private Autorität zuzuordnen. Sie löst den vollständigen Ergebnis-/Recoveryabschluss noch nicht: jeder historische Targetpräfix sperrt weiterhin die globale Recoverybarriere. Keine Zielwiederverwendung, kein Resume/Unlock/Commit aus einem passenden Fingerprint. Dauerhafter Restoreabschluss, erneute Ergebnis-/Targetprüfung beim Wiederanlauf, gemeinsamer Runneranschluss und öffentliche UI/API bleiben offen. VM 192.168.1.173 ungeprüft, Serverdefault aus, #17/#14/#15 und v1 offen. Geräte-/Mount-/ACL-/Fremdowner-/Plattform-/Medien-/Energie-/Dauerqualifikation sowie unabhängige Sicherheits-/Betriebsabnahmen bleiben unverändert erforderlich.

## Bereinigte Prüfprotokolle

- [erwartetes anfängliches Compile-RED](evidence/2026-10-31-restore-destinations-red.txt).
- [Go-Gesamttests bestanden](evidence/2026-10-31-restore-destinations-go.txt).
- [betroffene Racepakete bestanden](evidence/2026-10-31-restore-destinations-race.txt).
- [zusätzliche Pin-/Upgrade-/Downgradeprüfung unter Race bestanden](evidence/2026-10-31-restore-destinations-unit.txt).
- [nativer Erstlauf mit oben erklärter Audit-Assertion; Einzelfallergebnisse unverändert](evidence/2026-10-31-restore-destinations-native-initial.txt).
- [endgültiger geänderter nativer Zielfall unter Race bestanden](evidence/2026-10-31-restore-destinations-native-recheck.txt).

Fortsetzung: [Abschluss-/Recoveryowner](2026-10-31-restore-completion-recovery.md). Vollständig gebundene historische Ergebnisse können jetzt qualifiziert inventarisiert werden; unvollständige/widersprüchliche Präfixe und verwaiste Boxen behalten die globale Sperre. Zielpins allein bleiben weiterhin keine Abschlussbefugnis.
