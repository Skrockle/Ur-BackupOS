# Schema 12: atomarer Ledger für endgültige Restoreablehnung

1. November 2026, #17/#14/#15. [Architektur/Sicherheitsvertrag](../architecture/2026-11-01-rejection-evidence-ledger.md), [geplanter nächster Nativeanschluss](../architecture/2026-11-01-native-selection-preflight.md). REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002, REQ-OPS-003; SEC-008/011/012/016/018/020/021.

## Verhalten und Migration

Ein endgültig abgelehnter Restore bleibt fehlgeschlagen mit leerer Erfolgsreferenz. Sein tatsächlicher Belegdigest wird nun separat in `restore_rejections` an Job und Execution gebunden. `Outcome.RejectionDigest` ist beim internen `RejectedBeforeStart` verpflichtend, bei allen anderen Outcomes verboten. Derselbe aktuelle `Store.Resolve` speichert Digest/Status und löst Locks in einer Transaktion. Fehler rollen alles zurück. `RestoreRejectionDigest` liefert nur die historische Integritätsbindung eines tatsächlich fehlgeschlagenen Restorejobs; keine Claim-, Vault-, Start- oder Unlockbefugnis.

Schema **12** verlangt ausdrückliche Migration aus 1–11 mit vorher überprüfter separater Kopie. `Open` migriert niemals. Schema 11 und seine Definitionen bleiben als eigener alter Reader-/Migrationsvertrag erhalten. Neue Tabelle bei Migration leer; alte Fehlversuche bekommen keine erfundenen Belege. Recoveryarchive 4–11 werden ausschließlich im neuen isolierten Ziel migriert und bleiben durch Recoverypending gesperrt. Alte Reader lehnen Schema 12 ab; keine automatische Rückstufung oder Änderung vorhandener Nutzerzustände.

Ein abgelaufener Operationskontext darf keine angeblich endgültige Ablehnung abschließen: der Runner persistiert Unknown ohne RejectionDigest und behält Claims/Locks zur erneuten Qualifikation. Ein neuer synthetischer Regressionstest zeigte zuvor `invalid permanent restore rejection` statt der nötigen dauerhaften Reconciliation; das ist korrigiert.

## Tatsächliche Nachweise

- Funktionaler Digest-RED: Ablehnung ohne Digest wurde vor Implementierung akzeptiert; Test scheiterte tatsächlich. Jetzt verweigert, Claim/Locks unverändert. Fehlender/ungültiger/fremder Digest, andere Outcomearten und bekannte Commits geprüft.
- Ledger und exakter Digest über Close/Open erhalten; fremde Execution bekommt keine Bindung. Widersprüchliche Execution/Jobart/Status verhindern Öffnung. Erzwungener SQLfehler nach Ledgerinsert und geplantem Unlock hinterlässt weder Ledger noch verlorene Locks.
- Explizite 11→12-Migration, verifizierte Schema-11-Kopie, Kein-Commit-Prozessverlust mit bytegleich erhaltenem Original, unzulässige In-place-Kopie und tatsächlicher alter Reader nach geschlossenem neuen Store geprüft. Bestehende ältere Migrationsketten und isolierte Recoveryarchive **4–11** bestanden.
- Timeout-RED im Runner vor Korrektur beobachtet; danach Unknown mit Reconciling und gehaltenen Ressourcen statt terminaler Ledgerbindung. Bestehender temporärer Nichtstart und endgültiger synthetischer Ablehnungsablauf weiter geprüft.
- Go-Gesamttests und Vet bestanden. State/Jobs vollständig unter Race **92,048 s / 12,616 s** bestanden; zusätzliche Katalog-/Auswahl-/Dump-/Profiltests unter Race **1,208 s**. Windows/amd64 und macOS/arm64 gebaut.
- Auf Rocky10 echte Schema-12-Runnerbackup-/Whole-Root-Restore-/Neustart-Reconciliationfälle plus separat gepinnte Format-2-Helperprobe unter Race terminal **69,055 s PASS**. Ganze Root bleibt der produktiv intern automatisch qualifizierte Pfad; die ausgewählten fünf Einträge stammen weiterhin aus der eigenständigen Helperprobe ohne Controllercommit. [Nativer tatsächlicher Beleg](evidence/2026-11-01-ledger-native-final.txt), [State-/Jobs-Race](evidence/2026-11-01-rejection-ledger-race.txt), [REDs und weitere Prüfungen](evidence/2026-11-01-rejection-ledger-checks.txt).

## Vorbereitung und Grenzen

Die Verifikation lädt ihren authentifizierten Katalog jetzt durch `loadRestoreCatalog`, denselben Baustein für den folgenden Vorlauf; frischer Claim und Zielbindung werden bei jedem nativen Leseschritt geprüft, unsichere Ruhe fencet. Der volle Whole-Root-Katalog/Fingerprint bleibt unverändert. Neues privates `RestoreLiteralV2` ist manifestgebunden vorbereitet, benötigt vorhandene Target-/SourceProcess-/Zielpins und kann bestehende Runtimes nicht still hochstufen. Defaultfeld bleibt aus dem alten JSON entfernt. Dieser Profilschalter aktiviert derzeit weder selektive Claims noch einen Preflight-/Ablehnungsowner.

Noch kein produktiver Adapter schreibt native Ablehnungsjournale oder erzeugt den Ledgerstatus. Native Journal-/Auswahlvorprüfung vor Target/Start, tatsächliche Nichtstartabwesenheit, historische Ledger-/Journalbindung und Manipulations-/Abbruchtests sind der nächste Block; danach selektive Runtime-/Claim-/komplette Abschlussintegration. Kein nativer Ablehnungsnachweis aus den SQLtests und kein selektiver Controllercommit aus der Helperprobe. Weitere UI-/Plattform-/Betriebs-/Hardware-/Energie- und unabhängige Abnahmen bleiben offen. Kein Nachweis für 192.168.1.173, keine Paket-/v1-Abnahme.
