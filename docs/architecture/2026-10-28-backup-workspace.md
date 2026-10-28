# Bedienbare Konfiguration und Backup-Arbeitsbereich

28. Oktober 2026, AP09/#19. Nutzer verwirft den bisherigen Stand ausdrücklich hinsichtlich Gestaltung und Funktionsumfang. Entscheidung für isolierte Entwicklungsintegration angenommen; keine Betriebsfreigabe. REQ-UI-001–005, REQ-ARCH-002/003, SEC-001/004–006/008/011/012/019/021/023.

## Entscheidung und Referenzen

Die erste Übersicht bündelte interne Nachweise und Unbekanntwerte statt der eigentlichen Arbeitsobjekte. Offizielle Veeam-UI-Screenshots (Technical Onboarding 2026, Seiten 17 und 19) und TrueNAS-Dashboarddokumentation zeigen Objektbereiche, Arbeitslisten, Zustände und navigierbare Details. Wir übernehmen die Informationshierarchie, keine fremde Implementierung oder Erfolgsgrafik. Referenzen: https://www.veeam.com/es/amer-es-vbr-technical-onboarding-customers_slides.pdf und https://www.truenas.com/docs/scale/26/printview/.

Quellen, Sicherungsziele und Backuppläne erhalten echte persistente Anlegeformulare, Inventare und Detailseiten. Pläne verbinden registrierte Quelle und Ziel mit optionalem täglichem Zeitplan. Es werden nur Metadaten registriert: kein Agent installiert, keine Geräte formatiert, keine Cloudverbindung hergestellt, kein Backend initialisiert und kein Backup gestartet. Fehlende operative Voraussetzungen stehen beim betroffenen Objekt. Kein klickbarer Scheinrestore und keine erfundene Kapazität. Erstellung führt nach dauerhaftem Commit zur Objektseite.

## Schutzprüfung vor Implementierung

1. Schutzgüter: Konfiguration, öffentliche Objektkennungen, Identitäten und Audit; keine Pfade, Credentials oder Secretwerte in diesen Formularen.
2. Vertrauensgrenzen: Browser → bestehende mTLS/Session/CSRF → gemeinsame Go-Policy → SQLite-Transaktion → unabhängiger Witness. Anlegen ausschließlich Administrator; Operator/Prüfer sehen nur ihre zugewiesenen Quellen/Ziele und vollständig autorisierten Pläne/Aufträge. Direkte Objektaufrufe prüfen dieselben Grenzen.
3. Angriffe: fremde IDs, Rollenfälschung, doppelte/unbekannte Formfelder, ungültige Typen/Zeitzonen/Zeitwerte, IDs mit HTML, alte Session nach Widerruf, Replay und Auditquota. Grenzen bleiben 4KiB/Formular, 64 Zeichen/ID, feste Typen, maximal 4096 Objekte und 64 Zeitpläne. Keine aus Eingaben gebildeten SQL- oder Shelltexte.
4. Die neue gemeinsame Aktion `configuration.manage` ist global ausschließlich Administratoren erlaubt. Der aktuelle verwaltete Caller wird innerhalb derselben SQLite-Schreibtransaktion erneut authentifiziert. Bootstrap kommt nur aus privater Serverkonfiguration. Recovery pending sperrt alle Änderungen, auch beim direkten Store-Aufruf.
5. Konfiguration plus Audit werden gemeinsam bestätigt. Drei neue feste Aktionen `configuration.source-created`, `configuration.target-created`, `configuration.plan-created` im vorhandenen begrenzten Ledger. Keine Auditfreiheit bei vollen Puffern. Ein Plan plus optionalem Schedule wird atomar angelegt; ungültiges Ziel/Datum oder Auditfehler rollen beide zurück. Gleiche ID wird nicht überschrieben; Wiederholungen sind sichere Konflikte mit lesendem Prüfweg.
6. Schema 7 erweitert nur die feste Aktionsliste. Schema 6 wird eingefroren wie 4/5; ausdrückliche Migration 1–6→7 erst nach nativer geprüfter Vorherkopie. Ältere Recoveryarchive 4/5/6 werden nur in der neuen isolierten Zielkopie auf 7 übernommen, Quarantäne bleibt aktiv. Zuerst aktualisierten Witness bereitstellen: alter Witness verweigert unbekannte Aktionen ohne lokale Präfixlöschung.
7. Dauerhaftigkeit ist SQLite-WAL/FULL plus atomarer Ledger, noch keine externe Quittung. Keine Änderung der Backend-, Restore-, Lease-/Lock- oder Energieausführungsfreigaben. Vor Sleep würde die neue Konfiguration den bestehenden Quittungs-/Selbstsicherungsnachweis erneut erfordern.
8. Abbruch vor Commit hinterlässt weder halben Plan noch Erfolg. Antwortverlust nach Commit verlangt Objektprüfung anhand der stabilen ID, kein automatisches Überschreiben. Rückfall der Oberfläche möglich; Binaries mit Schema 6 dürfen einen fortgeschriebenen Schema-7-Zustand nicht öffnen. Nur neue unqualifizierte Testdaten; keine Migration der vorhandenen Entwicklungs-/Betriebszustände im Rahmen dieser Arbeit.

## Umsetzung und Abnahme

Gemeinsame Metadatenvalidatoren/Insert- und Schedule-Helper erweitern, kein kopierter Scheduler. Neue Go-Storeoperation mit Savepoint-/Audit- und Recoveryprüfung. Negativtests zuerst, Schema-/Crash-/Recovery-/Witnesskompatibilität. Danach gemeinsamer Browserrouter, native Formulare mit Feldfehlern, Inventar-/Detailowner und neue Übersicht. Dark/Light/System, Deutsch/Englisch und gemeinsame Templates bleiben verbindlich. Navigationsgruppen nach Arbeitsobjekten, kompakte Statusanzeige, eindeutig beschriftete echte Aktionen. Native Selects akzeptieren bewusst die betriebssystemeigene Popupdarstellung; keine selbstgebaute Listbox.

Browser prüft Anlegen Quelle → Ziel → Plan → Detail und reloadbeständige Persistenz, Fehlerkorrektur ohne Datenverlust, Dublette, Scope/CSRF/Widerruf, Suche und schmale Ansichten in beiden Sprachen/Themes. Produktiver Datei-/Backend-/Restorepfad bleibt #14/#17 und wird nicht als fertig behauptet.
