# Private Restoreprofile am Serverjobowner

1. November 2026, #17/#14. Vorläufige Entwicklungsentscheidung; keine Produktfreigabe.
REQ-ARCH-002, REQ-RESTORE-001/002; SEC-006/008/011/016/020.

## Ziel und Entscheidung

Der vorhandene Serverjobowner soll ausdrücklich provisionierte Restore-Runtimes öffnen können. Ein optionales `local_jobs.restores` benennt höchstens 32 private Registry-/Ziel-/Policypaare und die vorhandenen automatischen sowie literalen Fähigkeiten. Ohne diesen Block bleiben die bisherigen nativen Configwerte unverändert. Kein Init, keine Migration und keine öffentliche Aktivierung. Alternative wäre ein eigener Restorecontroller; dieser würde Admission und Recovery duplizieren und wird verworfen.

## Sicherheitsprüfung und Datenfluss

Nur lokale vertrauenswürdige Konfiguration benennt Registrydateien. `restorebinding.Open` und `Lookup` erzeugen opake Bindings; Netzwerkdaten dürfen weder Root noch Digest liefern. Alle Registries werden gegen Server-TLS-/Witness-/Receiverpfade sowie State, Vault, Engine, Helper, Runtime, Scratch und Source-/Repository-/Profilpfade geprüft. Auch die anderen Registrybundles sind geschützt. Ein falscher Scope oder doppeltes Paar verweigert den gesamten Start. Native `Open` bleibt Owner für Manifestpins, gegenseitige Zielüberlappung, vollständige Policyabdeckung und globale Recovery. Lesbare private Konfiguration ist keine Secret-/Start-/Commitautorität.

Schutzgüter sind gesunde Kopien, Zielgrenzen, Schlüssel und Controllerzustand. Manipulierte Profile, Roottausch, fehlende Dateien, veraltete Runtimes und Teilkonfigurationen führen zu Startfehlern ohne Reparatur oder Zielanlage. Bindings werden kopiert; Laufzeitprüfungen bleiben Pflicht. Keine zusätzlichen Rechte, Secrets, externen Abhängigkeiten, API-/Schemaspannen oder Backupformate. Der Server erlaubt bei explizitem Restoreblock ausschließlich einen fehlenden Source-Leaf unter kanonischem, vertrauenswürdigem Elternpfad. Lstat verweigert auch dangling Symlinks; fehlende Repository-/Runtime-/Profilpfade bleiben gesperrt. Native Open prüft weiter den unveränderten Runtime-/Quellprofilpin; jeder Backupstart verlangt dieselbe ursprüngliche Rootidentität. Es gibt keine Ersatzquelle oder Neuprovisionierung. Registrybundles werden außerdem aus allen Workerwurzeln ausgeschlossen. Cloud, Hostgeräte, Power und Updates sind unberührt.

## Ausführung und Nachweise

Serverkonfiguration auf die bestehenden nativen Configfelder abbilden. Isolierte Tests prüfen Standardverhalten, explizite Fähigkeiten, falschen Scope, fehlende/duplizierte Profile, Roottausch und Überlappung mit Serververtrauen. Go-Tests/Vet und Race getrennt dokumentieren. Tatsächlicher TLS-/Browser-/API-End-to-End-Restore ist ein nachfolgender Integrationsnachweis, keine Aussage dieser Konfigurationsprüfung.

## Wiederanlauf und Rückfall

Runtimebelege müssen bereits exakt passen; kein stilles Hochstufen alter Profile. Bei Fehler bleiben Journale, Ziele und Locks erhalten. Weglassen des Blocks öffnet keine zuvor anders gepinnte Runtime. Produktfreigabe, unabhängige Sicherheitsprüfung, Plattform-/ACL-/Mountqualifikation sowie volle Medien und Ausfälle bleiben offen.
