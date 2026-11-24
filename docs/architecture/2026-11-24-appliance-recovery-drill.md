# AP20: Isolierter Wiederaufbauversuch mit bestehendem Recoverybundle

24. November 2026, Hermes; vorläufig entschieden. Gitea #23; REQ-SELF-001/002, SEC-008/010/016/019/020. Ergänzt [Vault-Recovery](../development/2026-10-27-vault.md), ändert diesen Vertrag nicht.

Prüfen, dass im selben Versuch ein nativer Endpunkt mit gesichertem Verwaltungsstand und alter offener Ausführung übereinstimmt, ohne Rechte/Leases zurückzugewinnen. Bestehenden Store/Runner sowie gepinnte restic-Engine verwenden. Variante „nur Modellrestore“ beweist keine restaurierbaren Daten; direkte Aktivierung der wiederhergestellten Verwaltung ist ohne externen Widerrufsabgleich unzulässig. Der Test verbindet bestehende Pfade, führt kein alternatives Restore-/Secretprotokoll ein.

1. Schutzgüter: SQLite, Vaultidentität, Repository und unabhängige Kopien. Ausschließlich synthetische Testressourcen. Kein Schlüsselwert in Argumenten/Logs/Dateiausgaben; repositoryseitiger Testschlüssel bleibt im Speicher und erreicht restic ausschließlich über die bekannte Pipe.
2. Grenzen: laufender eigener Store publiziert das vorhandene age-Recoverybundle mit nativer Onlinekopie. Originalquelle, State- und Vaultpfad danach nicht mehr unter ihren ursprünglichen Namen erreichbar. Neu verwendete Ziele müssen fehlen; keine produktive Pfadauflösung.
3. Fehler: falsche externe Recoveryidentität darf keine Zielordner anlegen. Erfolgsjob und früherer aktiver Claim müssen unabhängig erhalten bzw. gehemmt sein; ein abweichender Snapshot darf nicht als Beleg zählen.
4. Rechte: Zustand bleibt `recovery_pending`. Keine Claimübernahme, Owner-/Job-Vaultfreigabe oder Netzaktivierung. Das bekannte getrennte synthetische Repositorypasswort für die unabhängige restic-Probe belegt **keine** Produkt-Schlüsselrettung aus dem gesperrten Verwaltungsvault.
5. Datenerhalt: keine Änderung vorhandener Medien, kein Lockoverride, Prune oder Host-/VM-Eingriff. Native Proben arbeiten nur in neuen privaten Verzeichnissen; Test umbenennt nur eigene Fixtures.
6. Restore: Inhalt, Typen, Zeiten, Mode, Links und unterstützte xattrs isoliert vergleichen. Gekoppelte Ergebnisprüfung verwendet den tatsächlich aus dem wiederhergestellten State gelesenen Backendpunkt.
7. Keine neue Schnittstelle oder Migration, kein Ersatzhost simuliert durch bloßen Verzeichnisnamen, keine externe Schlüsselausgabe oder Wiederzulassung.
8. Restrisiken: nur synthetischer lokaler restic-Pfad; kein externes Medienverfahren, LUKS-Header, Recoveryadmin, Update-Root, S3 oder Ersatzhost. Keine Produktfreigabe.

Qualifikation: vollständige Go-Suite plus bewusst opt-in nativer Lauf auf Labor-VM, Positiv- und Negativfälle; tatsächliche Ausführung separat dokumentieren.
