# AP03: Eindeutige Zielwahl für die Offline-Supportzusammenfassung

23. November 2026 · Vorläufig entschieden · Hermes · AP03/#6, SEC-008, SEC-019, REQ-OPS-003.

## Kontext und Entscheidung

Der [bestehende Offline-Supportvertrag](2026-11-21-support-summary.md) nennt genau ein privates Stateverzeichnis. Der Standard-Flagparser überschreibt aber eine erste Angabe bei einem zweiten `--dir`. Ein Wrapper oder Operator kann dadurch unbemerkt ein anderes berechtigtes Stateverzeichnis inspizieren. Verworfen: „letzte Angabe gewinnt“ und stilles Zusammenfassen identischer Angaben. Gewählt: genau eine absolute Zielangabe, auch identische Wiederholungen vor jeder Stateöffnung abweisen. Unverändert bleiben die Formen `--dir PATH` und `--dir=PATH` sowie die native Pfad-/Rechteprüfung.

## Sicherheitsbewertung

1. Geschützt bleiben State- und Auditmetadaten: Auch die erlaubten aggregierten Betriebsdaten sollen nur aus dem ausdrücklich gewählten Offline-State stammen.
2. Betroffen ist ausschließlich die Grenze CLI-Argumente → lokaler Inspektionsowner; keine Änderungen an Netzwerk, Browser, Agent, Repository, USB, S3 oder Updatepfad.
3. Inkonsistente Aufrufe (z. B. Wrapper plus manuelle Flags) werden abgewiesen, bevor falscher, fehlender oder gesperrter State geöffnet wird. Abbruch, I/O- und Platzfehler bleiben im bisherigen Inspektions-/Ausgabepfad.
4. Keine neuen Rechte, Ausgaben oder Schlüsselflüsse; die generische Fehlermeldung enthält keinen Zielpfad. Bestehende Eigentümer-, Sperr- und Secretregeln gelten unverändert.
5. Keine Mutation, Migration, Sperrfreigabe oder Änderung an einem Job-/Backupcommit. Ablehnung kann mit genau einer Zielangabe wiederholt werden.
6. Backup-/Restore- und Schlüsselrettungspfade sind unverändert; keine Wiederherstellungsautorität aus Supportdaten.
7. Eindeutigkeit am Parser statt nach Stateöffnung erzwingen. Keine Heuristik über Dateinamen oder Übereinstimmung der Pfade.
8. Zulässige Aggregate können weiterhin betriebliche Informationen enthalten. Allgemeine Hostjournale und Supportexporte müssen separat qualifiziert werden.

## Nachweise und Rückfall

Isolierter privater SQLite-State: beide erlaubten Schreibweisen erfolgreich; doppelte, auch gleichlautende, Angaben liefern den generischen Argumentfehler und keine Zusammenfassung. Native CLI-Probe und lokale Prüfergebnisse werden getrennt vom Produktfreigabestand dokumentiert. Kein Formatwechsel; bei Rückfall das optionale CLI-Profil nicht verwenden, statt die mehrdeutige Auswahl zu tolerieren.

Ausgeführt auf dem Linux-Entwicklungsbackend: Der Regressionstest lieferte vor der Änderung unerwartet Erfolgs-JSON für zwei verschiedene existierende Ziele. Danach bestanden beide Supporttests, Build, Vet, Format-, Dokumentationsprüfung und die vollständige Standard-Go-Suite. Ein echter CLI-Prozess gegen zwei neu initialisierte synthetische States bestätigte beide zulässigen Schreibweisen (Exit 0, JSON-Format 1) und vier Mehrfachvarianten (Exit 1, stdout leer, ausschließlich generischer Fehler auf stderr). Unabhängiger Diff-Review ohne blockierende Befunde. Kein Zugriff auf den VM-Dienstzustand und kein Nachweis über Hostjournale.
