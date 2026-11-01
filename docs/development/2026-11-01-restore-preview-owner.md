# Restorevorschau: gemeinsame Rechte- und Punktableitung

1. November 2026, #17. [Teilplan und Sicherheitsprüfung](../architecture/2026-11-01-restore-preview-owner.md).

`PreviewRestoreSelection` nimmt ausschließlich Pointjob-ID, literale Pfade und ein opakes privates Binding. Der vorhandene transaktionale Vaultowner authentifiziert den aktuellen Caller; dieselbe Punkt-/Scope-/Rootprüfung wird nun auch von der endgültigen `CreateRestoreRequest`-Transaktion verwendet. Die Vorschau liefert Point-/Policy-/Source-/Repository-/Ziel-IDs und kanonische Pfade. Snapshotreferenz, Root und Digest fehlen absichtlich. Erfolgreicher Datenbankstatus bestätigt weder native Punktgesundheit noch Existenz der angefragten Pfade.

`CreateRestoreSelection` leitet die internen Werte frisch ab und delegiert an `CreateRestoreRequest`; dessen aktuelle Transaktion bleibt alleiniger Queue-/Intent-/Auditowner. Alte Vorschauen sind keine Grants. Identische Retries behalten denselben Auftrag. Keine Schemaänderung oder automatische Migration, keine Zielanlage und keine Secretausgabe durch die Vorschau. Recovery verweigert vor Auditmutation.

## Prüfungen

Neue Stateprüfungen: kanonische Auswahl, reine Metadaten ohne interne Bindungsdaten, unveränderte Job-/Intent-/Lockzahl, leerer Zielparent, explizite idempotente Anlage, fremde Quellen/Repositories und Rollen, Traversal, unbekannter/unfertiger Punkt, Nullbinding, tatsächlicher Zielroottausch, Identitätswiderruf zwischen Vorschau und Anlage, nach Vorschau geänderter ungesunder Punkt sowie Recovery ohne Auditmutation. Bestehende direkte Restoreanlage-/Replay-/Rechtetests unverändert bestanden.

Die vorhandene echte Serverrestoreprobe verwendet jetzt Vorschau und Auswahlanlage dieses Owners statt direkt übergebener Policy/Referenz/Digests. Native Raceprobe auf Rocky10: PASS 35,413 s (Test 34,38 s), 257 Einträge unabhängig verglichen, mTLS-Status, Originalquelle nicht verfügbar, tatsächlicher Serverneustart mit Recovery und sauberem Ownerjoin. Gepinnte Racehelper-/Enginekonfiguration wie im [Serverprofilnachweis](2026-11-01-server-restore-profiles.md). Nur synthetische private Ressourcen, keine Host-/Cloud-/Poweränderung.

Gesamte Go-Tests und Vet bestanden; Vollständiger State-Race PASS 84,299 s; nach zusätzlichem Pointänderungs-Negativtest gezielte finale Raceprüfung PASS 1,493 s. Öffentliche HTTP-/Browserrouten und native Dateibaumvorschau sind noch nicht Bestandteil dieses Stateanschlusses. Keine Releaseabnahme und keine Behauptung für die separate VM oder weitere Plattform-/ACL-/Ausfallprofile.
