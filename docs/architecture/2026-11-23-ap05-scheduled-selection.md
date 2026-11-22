# AP05: Atomare Speicherung von Zeitplan und Dateiauswahl

## Kontext und Status

23. November 2026; Bearbeitung Hermes; Reviewer offen; Status **vorläufig entschieden**. Issue #8, REQ-CLIENT-001, REQ-CLIENT-002, SEC-011. `CreateConfiguration` akzeptiert Zeitplan und Auswahl zusammen, beendet aber die Transaktion nach dem Einfügen des Zeitplans; die Auswahl wird nicht gespeichert. Das ist keine Entscheidung zur Ausführungsbindung.

## Optionen und Entscheidung

Status quo verwirft die Auswahl stillschweigend. Alternative: Kombination ablehnen, würde eine gültige Konfiguration unnötig verweigern. Gewählt: beide optionalen Datensätze in derselben bereits bestehenden geschützten Transaktion schreiben und bei einem Fehler alles zurückrollen. Keine Änderung an Protokoll, Schema, Rechten, Engine oder Restoreformat. Der zusätzliche Datenbankaufruf hat geringe Kosten; Wiederherstellbarkeit wird dadurch nicht nachgewiesen.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter sind Auswahlmetadaten und Vollständigkeit; Secrets, Identitäten und unabhängige Kopien werden nicht geändert.
2. Der vorhandene authentisierte Store-Owner bleibt die Grenze; Quelle, Agent, Browser, Fremdbackend, USB, S3 und Updatequelle erhalten keine neuen Rechte.
3. Manipulierte Eingaben werden weiterhin vor der Transaktion validiert; SQL-Fehler, Platzmangel und Abbruch müssen den gesamten Vorgang zurückrollen. Kompromittierter Server oder Operator bleibt außerhalb des Schutzes dieser Änderung; fehlende Ziele und veraltete Ausführung sind getrennte Probleme.
4. Keine neuen Rechte oder Secretpfade; Schlüsselbesitz und Rettungswege bleiben unverändert.
5. Policy, Zeitplan, Auswahl und Audit sollen gemeinsam committen; Fehler dürfen keine partielle Konfiguration hinterlassen. Keine Löschung oder Änderung vorhandener Backups.
6. Bestehende Restores und unabhängige Kopien bleiben unverändert; deren Funktionsfähigkeit wird hier nicht belegt.
7. Die bestehende Validierung und Vault-Transaktion bleiben maßgeblich. Das Ablehnen gültiger Kombinationen ist weniger funktional, löst aber ebenso wenig die weitergehende Auswahlbindung.
8. Ein gespeicherter Datensatz beweist nicht, dass Agent und restic die Auswahl ausführen. Dispatch-, Grant-, Profil- und Recoverybindung sowie historische fehlende Auswahlen bleiben offen; keine Betriebsfreigabe.

## Nachweis und Freigabe

RED-Test für gemeinsame Speicherung, GREEN-Test nach Korrektur; Fehlerprobe muss atomaren Rollback belegen. Baseline, vollständige Tests und CI getrennt dokumentieren. Bestehende fehlerhaft angelegte Policies werden nicht automatisch ergänzt; Migration und sichere Auswahlbindung sind separat zu entscheiden. Keine Änderung von Backupformat oder Schema. Bis zu weiteren Nachweisen bleibt AP05 offen.
