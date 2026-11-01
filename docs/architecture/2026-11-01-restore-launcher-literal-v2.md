# Explizites privates Restoreplanformat 2 für literale Auswahl

## Kontext und Status

1. November 2026, Codex, #17/#14/#15. Vorläufig entschieden, unabhängige Abnahme offen. REQ-ARCH-002, REQ-RESTORE-001/002; SEC-001/003/006/008/011/012/016/020. Ergänzt den [bestehenden Restorelauncher](2026-10-31-restore-launcher.md), [Auswahlkatalog](2026-11-01-restore-selection-catalog.md) und [Inhaltsowner](2026-11-01-restore-selection-streams.md).

## Optionen und Entscheidung

Format 1 bleibt ausdrücklich ganze Root; seine historische Bedeutung darf nicht still erweitert werden. Gewählt: privates Planformat 2 mit denselben Pflichtbindungen und gemeinsamer kanonischer literaler Auswahl (1–32 relative POSIX-Namen, minimale sortierte Union). Ganze Root bleibt ohne Includepattern, jede andere Auswahl wird als absolut verankertes escaped Literalpattern an den festen nativen Restorebefehl angehängt. Keine Ausschlüsse, freie Optionen, Shell oder Änderung von Repository/Target/Secret-FD/Overwrite-Guard. Format 1 verweigert weiterhin Teil-Auswahl, unbekannte Versionen scheitern.

Supervisor, Feed und Worker verwenden denselben Decoder und unveränderte FDrollen, ursprüngliche Startfrist, native Digestpins, private User-/Mount-/Netzwerkansicht, Landlock und `processwatch`. Kein zusätzlicher Controller oder Leasealgorithmus. Neue Helper werden unter eigenem Dateinamen mit eigenem SHA256 gebaut; vorhandene qualifizierte Binärdateien nicht überschreiben. Controller/Runtime/Claim-/Recoveryowner bleiben bis zum nachfolgenden vollständigen selektiven Anschluss bei Format 1 und Whole-Root.

## Sicherheitsbewertung

Schutzgüter sind Quell-/Backupdateien, isoliertes Ziel, Secrets, Start-/Prozesswahrheit und Belege. Untrusted Auswahl ist keine Dateiexistenzbestätigung oder Startautorität. Alle Versions-/Größen-/Zeit-/Objekt-/Digest-/Pfadprüfungen bleiben vor Übergabe an die Engine verpflichtend; Auswahl muss bereits kanonisch sein. Gemeinsame `LiteralPattern`-Escapes plus führendes `/` verhindern Glob-/Negations-/Optionswirkung. Alle Werte bleiben einzelne Prozessargumente; keine Shell. Backupinhalte/Hooks werden nicht ausgeführt.

Der nackte Helper bestätigt nur Prozessfakten. Native Nichttreffer können Exit 0 liefern; vor automatischer Produktaktivierung muss der gemeinsame Controller Namen/Typen/Verzeichnisvorfahren aus dem authentifizierten Katalog **vor** Ziel-/Startadmission prüfen und anschließend vollständige Auswahl-Inhalts-/Metadaten-/Abschluss-/Recoveryprüfung ausführen. Dieser Block aktiviert keine automatische selektive Ausführung und erzeugt keine Jobcommitbefugnis. Fehler behalten bestehende Claims/Locks/Ziele nach den bisherigen Owners; kein Formatfallback oder Wiederholungsstart.

Rechte, Schlüsselbesitz, Netzwerk, Mounts, Descriptoren, native Schreibgrenzen und Hostschutz bleiben unverändert. Gleiche numerische unprivilegierte UID/GID ist weiterhin das erste Linux/amd64-Profil. Andere Metadaten-/Plattform-/Dauer-/Ausfallnachweise und unabhängige Prüfung bleiben Betriebsgrenzen. Alte Helper verweigern Format 2; nur ausdrücklich frisch gepinnte und tatsächlich geprüfte Builds für die isolierte Probe verwenden. Ein neuer Digest allein belegt keine Fähigkeit.

## Nachweise und Rückfall

Decoder-/Argumentfälle: Format-1-Teil-Auswahl verweigert, Format 2 kanonisch akzeptiert, nicht minimale/unsortierte/duplizierte/ungültige Auswahl und unbekannte Version abgelehnt; feste Nativeargumente und literal escaped Includevarianten prüfen. Native opt-in-Probe nur mit zusätzlichem `URBACKUPOS_NATIVE_RESTORE_LITERAL_V2=1`: neuer gepinnter Helper, Original nach Backup weg, ausgewählte Dateien/Ordner mit Glob-/Negationsnamen, Teil-Hardlink und Symlink, keine Geschwister, unabhängiges Manifest, ruhiger privater Prozessbeleg und unverändertes Repository. Bestehenden Format-1-Launcher mit demselben neuen Helper erneut prüfen. Keine Produkt-/v1-Freigabe aus diesen Helperproben.

Kein Schema-/Backupformat-/API-/Manifestwechsel. Historische Format-1-Pläne und Belege unverändert lesbar; vorhandene Runtimepins werden nicht automatisch ersetzt. Rückfall: bestehende Format-1-Helperdateien und Runtimepins bleiben vorhanden, keine Datenkonvertierung. Nur neue private synthetische Rocky10-Ressourcen, kein VM-192.168.1.173-Nachweis, keine Host-/Cloud-/Power-/Kostenaktion.
