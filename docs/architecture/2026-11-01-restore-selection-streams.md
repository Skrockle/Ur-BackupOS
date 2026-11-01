# Begrenzte native Inhaltsströme einer Restoreauswahl

## Kontext und Status

1. November 2026, Codex, #17/#14/#15. Vorläufig entschieden, unabhängige Sicherheits-/Betriebsabnahme offen. REQ-ARCH-002, REQ-RESTORE-001/002; SEC-001/003/006/008/011/012/016/020. Ergänzt den [authentifizierten Auswahlkatalog](2026-11-01-restore-selection-catalog.md). Native Probe am fixierten restic 0.19.1-ubos.1 bestätigt: Verzeichnisdump liefert TAR seiner Nachkommen mit vollem relativem Namenspräfix; reguläre Datei liefert Rohdaten auch bei `--archive tar`.

## Optionen und Entscheidung

Den gesamten Punkt für jede kleine Auswahl zu streamen kostet unnötig Zeit/Energie. Ein Prozess pro Datei skaliert bei großen Verzeichnissen schlecht. Gewählt: höchstens ein sequenzieller nativer Dump pro minimal gewähltem Verzeichnis oder regulärer Datei, damit höchstens 32 Prozesse. Gewählte Symlinks und notwendige Eltern benötigen keinen Inhaltsstrom; ihre exakten nativen Metadaten und tatsächlichen Zielinodes bleiben über den bestehenden Inventur-/FDowner verpflichtend.

Verzeichnis-TAR mit bestehendem begrenztem strengem TARverifier gegen genau seine Nachkommen prüfen; das gewählte Verzeichnis selbst fehlt im nativen TAR. Datei-Rohdaten exakt gegen die native erwartete Größe und tatsächliche Zieldatei vergleichen, zusätzlich EOF verlangen. Keine Typheuristik aus empfangenen Bytes oder Rohdaten-/TARfallback. Typ und Auswahl kommen ausschließlich aus dem authentifizierten Nodekatalog. Jeder erwartete Dateidigest genau einmal; Gesamtfingerprint bleibt derselbe Pfad→Dateidigest-Hash wie bisher. Ganze Root verwendet denselben einen TARaufruf und behält bestehende Abschlussfingerprints.

Der Engine-Streamowner erlaubt weiterhin ausschließlich `dump --archive tar <vollständige Snapshot-ID>:<kanonische Root> <kanonischer absoluter Literalpfad>`; `/` bleibt ganze Root. Kein Glob, Shelltext, `latest`, zusätzliche Option, Traversal, Kontrollzeichen oder beliebiger nativer Befehl. Streamaufbau verwendet weiterhin gehaltene gepinnte Engine, bestehende Passwortpipe, private Prozessgruppe, Kontext, `consumeNativeStream` und bestätigte Ruhe. Caller behält Storeclaim-/Point-/Vault-/Zielprüfungen vor/nach der Phase.

## Sicherheitsbewertung

Schutzgüter: Nutzdaten, Metadaten, Secret und wahrer Abschluss. Untrusted sind native Bytes, Dateinamen, gespeicherte Auswahl und Punktdaten. Neue interne Grenze ist die strikt literale Dumpauswahl; sie ist keine Benutzer-/Claim-/Startbefugnis. Nur zuvor validierter authentifizierter Katalog und kanonische Auswahl dürfen den Inhaltsplan liefern. Fehlender/zusätzlicher/duplizierter/abgeschnittener Inhalt, falscher Typ, konsumierter Teilstrom, Claim-/Kontextverlust und unbekannte Prozessruhe verweigern Erfolg. Beide Pipeowner und der tatsächliche Prozess werden wie bisher gejoint, keine Wiederholung oder Lockfreigabe bei Fehler.

Keine zusätzlichen Rechte, Secrets, Netzwerkziele, Mounts, Helperzugriffe oder Dateischreibpfade. Pfadwerte nur als einzelne Argumente hinter festem Befehl, Snapshot-Root bleibt controllergebunden. Keine Backuphooks oder Symlinkverfolgung; vollständige Targetinventur prüft auch Einträge ohne Inhaltsstrom. Globale Recovery-/Commitowner und frische abschließende Punkt-/Zielprüfung bleiben unverändert. Originalquelle wird nicht benötigt und liefert keine erwarteten Daten.

Unbekannte Metadaten bleiben auch außerhalb der Auswahl gemäß bisheriger Vollinventur verweigert. Privilegierte Metadaten, andere Plattformen, vollständige selektive Launcher-/Start-/Recoveryqualifikation und unabhängige Abnahme bleiben offene Betriebsgrenzen. Streambaustein und Whole-Root-Anschluss allein aktivieren keine selektive automatische Ausführung. Öffentliche API/UI und Format-1-Helper bleiben unverändert beschränkt.

## Nachweis und Rückfall

Unitfälle für gemischte Datei-/Verzeichnisauswahl, Verzeichnis ohne Kinder, Symlink-only, erforderliche Eltern, konstante Prozesszahl, falsche Rohdatenlänge, Zusatzbytes, unvollständigen Konsum, fremde/duplizierte TARnamen, native Fehler, Kontextabbruch und bytegleichen Whole-Root-Fingerprint. Produktiven Whole-Root-/Reconciliationpfad erneut unter nativer Raceprüfung ausführen; isolierte native Engineprobe bleibt separat.

Kein Schema-/Manifest-/Helper-/Backupformatwechsel. Bestehende historische Belege müssen unverändert lesbar bleiben. Rückfall auf bisherigen Whole-Root-Stream ohne Datenkonvertierung möglich. Keine Hostgeräte, Produktionsdaten, Cloud-/Power-/Kostenaktion; kein VM-192.168.1.173- oder v1-Nachweis.
