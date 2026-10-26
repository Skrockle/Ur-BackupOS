# AP01 / #11: SQLite-Zustand und konsistente Onlinekopie

Stand: 26. Oktober 2026. Status: für begrenzte Entwicklung festgelegt, Produkt-/XFS-/Stromausfallfreigabe offen. Verantwortlich: Projektentwicklung. Anforderungen: REQ-ARCH-002/003, REQ-JOB-001 teilweise, REQ-SELF-001 teilweise; SEC-006/008/011/012/013/020/021.

## Kontext, Optionen und Entscheidung

Der Server besitzt bisher keinen dauerhaften Fachzustand. Gewählt ist `modernc.org/sqlite v1.61.0`, ein CGo-freier Go-Treiber über die native SQLite-Implementierung (SQLite 3.54.1 laut Treiber). Werkzeugbasis Go 1.27.3 bleibt. Versionsmetadaten, Quellcode und BSD-Lizenz wurden geprüft; `modernc.org/libc` bleibt auf der zum Treiber gehörenden Version. Gegenüber einer eigenen Dateidatenbank bleibt Transaktion/Konsistenz bei SQLite; gegenüber CGo braucht diese Integration keine zweite native Buildkette. Neue Modulabhängigkeiten werden mit go.sum, Advisoryscan und gemeinsamen Tests geprüft.

`internal/state` hält zuerst begrenzte typisierte Identitäts-/Referenzdaten für Quellen, Ziele, Policies und wartende Jobs. Keine Passwörter, Nutzdateien, Chunkkataloge oder freien Shell-/SQLtexte. Jobübergänge, Leases, Erfolg und Backendabgleich gehören zu AP02. Der erste Schemaübergang ist ausschließlich leere neue Datenbank → Version 1 in einer Transaktion; unbekannte Anwendung, manipuliertes Schema und andere Versionen werden ohne Schemaänderung abgewiesen. Weitere Migrationen erhalten eigene geprüfte Vorwärts-/Rückfallverträge.

Initialisierung ist explizit und erstellt nur ein neues privates Verzeichnis. Öffnen initialisiert fehlende/fremde Datenbanken niemals automatisch. Ein nativer exklusiver Prozesslock erlaubt nur einen Controller pro Zustandsverzeichnis. Datenbank und Nebenfiles sind private reguläre Dateien; Verzeichnisse und kanonische Pfade werden geprüft. Linux/macOS werden zunächst unterstützt; Windows-Zustandsbetrieb bleibt bis zur ACL-/Lockqualifikation gesperrt, der bisherige read-only Server kann weiterhin ohne State starten.

SQLite verwendet WAL, synchronous=FULL, foreign_keys=ON, kurze begrenzte Transaktionen, Busy-Frist und maximal eine Verbindung. Die Pragmas gelten pro Verbindung. Integritäts-/Fremdschlüsselprüfung und Schema-/Anwendungsidentität gehören zur Öffnungsprüfung. max_page_count und Objektlimits begrenzen den Anfangsbestand; echte Reserve-/WAL-Überwachung folgt in AP02/AP14/AP17.

Onlinekopie: exklusives neues Ausgabeverzeichnis → SQLite Backup API mit begrenzten Schritten und Kontextfrist → Abschluss → Integritäts-/Schema-/Fremdschlüsselprüfung → Datei flushen → eigener Abschlussname → Verzeichnis flushen. Nur selbst erzeugte Stagingdateien aufräumen. Vorhandene Ziele werden nie ersetzt. Abbruch oder Flushfehler ergibt keinen Erfolg; ggf. bleibt ein eindeutig unbestätigter eigener Ausgabeordner erhalten. Kopie enthält keine Geheimnisse; verschlüsseltes vollständiges Recoverybundle und Planung alle 15 Minuten gehören zu AP20/AP02/AP19.

## Sicherheitsbewertung

1. **Schutzgüter:** Dauerhafte Verwaltungsreferenzen und künftige Jobgrundlage. Keine produktiven Daten oder Schlüssel in Entwicklungstests.
2. **Grenzen:** Privates Verzeichnis des unprivilegierten Controllers, SQLite-Fremdengine, lokaler Dateisystem-/Lockadapter. Kein freier Datenbankzugriff aus Netzwerkhandlers oder Monitoring. Öffentliche Statusantworten enthalten höchstens Metadatensummen, keine Objektinhalte.
3. **Fehler/Angreifer:** Fehlende/fremde/neuere Datenbank, beschädigtes Schema, Pfad-/URIinjektion, Symlinks, zweite Instanz, Kontextabbruch, volles/read-only Ziel und verlorener Schreibabschluss. SQL-Werte parametrisieren; Objekttypen, IDs, Beziehungen und Mengen begrenzen.
4. **Rechte/Secrets:** Neue Verzeichnisse 0700, Dateien 0600, kein automatisches chmod fremder Bestände. Elternpfad einmal kanonisieren; sämtliche Vorfahren müssen Root oder dem Dienstbenutzer gehören und für andere nicht schreibbar sein. Vertrauenswürdig besessene Sticky-Verzeichnisse wie `/tmp` sind zulässig. Vor Erstellung prüfen. Keine Netzwerkdateisystemfreigabe. Vom selben Benutzer oder Root gleichzeitig manipulierte Verzeichnispfade sind keine durch DAC abwehrbare Vertrauensdomäne; privater Dienstaccount und lokaler XFS-Deploymentnachweis erforderlich.
5. **Datenerhalt:** Initialisierung und Öffnen getrennt; keine automatische Reparatur/Neuinitialisierung. Änderungen atomar, Referenzen durch Fremdschlüssel gesichert. Kein Export von APIs zum fälschlichen Erfolgsmarkieren; Jobs zunächst nur `queued`. Schemafehler erhalten den Bestand.
6. **Restore:** Onlinekopie ist eine eigenständige geprüfte SQLite-Datei. Öffnen als isolierte neue Zustandsinstanz nach bewusstem Wiederherstellen; keine Übernahme alter Leases als Löschfreigabe. AP02/AP20 müssen Backendabgleich vor aktiven Aufträgen implementieren.
7. **Gegenmaßnahmen:** Eigener Prozesslock, feste DSN-Pragmas und Anwendungsschema, Kontextfristen, Offlinekopie erst nach nativer Backupbestätigung, Flush und Prüfergebnis. Keine WAL-Dateikopie oder selbst implementiertes Backupformat.
8. **Restrisiken:** Reale XFS-/Stromausfalltests, verschlüsseltes Bundle, Schreibreserve/WAL-Überwachung und unabhängiger Sicherheitsreview offen. Lokale synthetische SQLite-Tests sind eine Integrationsstufe, keine volle REQ-SELF-001-/Produktfreigabe.

## Quellen und Rückfall

Context7 und zusätzlich Quellcode der gepinnten Treiberversion: `Backup.Step` gibt **true für verbleibende Seiten**, false bei DONE zurück. Eine widersprüchliche Kurzbeschreibung in der Dokumentabfrage wurde gegen `backup.go` aufgelöst. `Finish`/Zielverbindung und native Fehlerrückgaben sind zu prüfen. Keine neue Sicherungsepoche/automatische Jobausführung in AP01; Vorgängerbinaries dürfen Datenbanken anderer Schemaversionen nur abweisen.

- [SQLite Online Backup API](https://www.sqlite.org/backup.html)
- [SQLite Backup-Abschluss](https://www.sqlite.org/c3ref/backup_finish.html)
- [SQLite WAL](https://www.sqlite.org/wal.html) und [Pragmas](https://www.sqlite.org/pragma.html)
- [Go-Treiber](https://pkg.go.dev/modernc.org/sqlite@v1.61.0), [Quellversion](https://gitlab.com/cznic/sqlite/-/tree/v1.61.0)
