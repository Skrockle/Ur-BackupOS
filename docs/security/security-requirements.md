# Sicherheitsanforderungen für Architektur und Implementierung

Stand: 25. Oktober 2026. Verbindliche Entwicklungs- und Abnahmeregeln für Ur-BackupOS. Grundlage sind das [technische Gesamtkonzept](../superpowers/specs/2026-10-25-ur-backupos-technical-concept.md) und der [Anforderungskatalog](../requirements/software-requirements.md). Die Regeln konkretisieren den gewünschten Schutz; sie sind keine Bestätigung, dass er bereits implementiert ist.

## Schutzauftrag und Vertrauensgrenzen

Schutzgüter sind Nutzdaten und Metadaten, gültige Wiederherstellungspunkte, Ketten/Basissicherungen, Schlüssel und Identitäten, der Verwaltungszustand sowie getrennte USB-/S3-Kopien. Vertraulichkeit, Integrität, Verfügbarkeit und praktische Restaurierbarkeit müssen gemeinsam betrachtet werden. RAID, Verschlüsselung, Append-only und externe Archive lösen unterschiedliche Probleme.

Zu bewerten sind mindestens: verlorene oder gestohlene Medien; kompromittierter Quellclient; falsch berechtigter Operator; manipulierte Manifeste, Dateipfade und Toolausgaben; kompromittierte Updates; fehlerhafte Bedienung; Netz-/Stromausfall; Platzmangel; beschädigte Daten und veraltete Kataloge. Appliance-Root ist im Standardprofil eine besonders mächtige Vertrauensposition: Die Appliance besitzt Repositoryschlüssel. Gegen eine vollständige Rootkompromittierung schützen LUKS oder lokale Append-only-Regeln allein nicht. Getrennte Offline-/Cloudschutzdomänen und ihre Restorepfade müssen deshalb eigenständig geprüft werden.

Die Grenzen zwischen Browser, Controller, Agent, privilegiertem Helper, nativen Backends, USB, S3 und Updatequelle sind explizit zu halten. Eine gemeinsame Sprache hebt diese Grenzen nicht auf.

## Architektur als Sicherheitsentscheidung

| ID | Verbindliche Regel | Mindestnachweis |
| --- | --- | --- |
| SEC-001 | Jede neue/geänderte Architekturentscheidung bewertet Angreifer, Schutzgüter, Datenflüsse, Vertrauensgrenzen, Minimalrechte, Schlüsselzugriff, Abbruch und Restore anhand der [Entscheidungsvorlage](../architecture/decision-template.md). | Dokumentierter Vergleich und Sicherheitsprüfung vor Umsetzung; offene wesentliche Risiken begrenzen die Entscheidung und Freigabe. Bestehende Entscheidungen bei Berührung nachprüfen. |
| SEC-002 | Keine stillschweigende Abschwächung zugunsten von Durchsatz, Einfachheit oder geringerer Last. Unklare Zielidentität, Schlüssel, Konsistenz, Commitgrenze oder Sperren führen zu Blockierung/Abgleich. | Negativtests pro betroffenem Pfad; weder Klartextfallback noch erzwungenes Löschen/Entsperren im Fehlerzweig. Sichere lokale Aufräumaktionen wie notwendiges Thaw bleiben erlaubt. |
| SEC-003 | Keine eigene Krypto-/Dedup-/Backupformatengine; native versionierte Verfahren integrieren. Kryptografische Verifikation und Signaturprüfung nicht umgehen. | Adapter-/Formatgrenzen dokumentieren; manipulierte/ungültig signierte Artefakte und falsche Schlüssel werden abgelehnt. |

## Identitäten, Rechte und Geheimnisse

| ID | Verbindliche Regel | Mindestnachweis |
| --- | --- | --- |
| SEC-004 | Authentifiziertes TLS für UI/API, Agenten, Backends und S3; eigene widerrufbare mTLS-Agentenidentitäten, kurz gültige einmalige Registrierungstokens. | Falsche Gegenstelle, ungültiges/widerrufenes Zertifikat und Tokenwiederverwendung scheitern; keine automatische unsichere Ersatzverbindung. |
| SEC-005 | Rollen Administrator, Backupoperator und Prüfer durchgängig serverseitig prüfen. Objekt-/Host-/Repositoryzuordnung bei jedem Zugriff erzwingen. Sitzungen und zustandsändernde Browseraufrufe schützen. | Zugriffsmatrix einschließlich fremder Objekt-IDs, direkter API-Aufrufe, ungültiger Sitzung und CSRF testen. Ein versteckter UI-Knopf ist keine Rechteprüfung. |
| SEC-006 | Netzwerkdienst ohne allgemeine Rootrechte; lokaler Helper akzeptiert nur typisierte, erlaubte Operationen für erlaubte Objekte. Keine freien Shelltexte oder uneingeschränkten Host-/Docker-/libvirt-Sockets. | Unzulässige Operationen, Argumentinjektion, Pfadwechsel und fremde Objekte abweisen; notwendige Rechte und Mounts je Operation dokumentieren. |
| SEC-007 | Pro Quellhost eigenes restic-Repository mit eigener Identität und Schlüssel. Clients erhalten Append-only-Rechte, keine allgemeinen Prune-/Löschrechte. PBS-Domänen und Rechte separat qualifizieren. | Kompromittierter Testclient kann weder fremde Repositories lesen noch alte Punkte löschen; Quoten begrenzen Speicherverbrauch. Rechteprofile der Engines getrennt prüfen. |
| SEC-008 | Schlüssel und Secrets nur in geschützten Speicher-/Übergabepfaden. Keine Klartextsecrets in Quellcode, Tests, Prompts, URLs, Prozessargumenten oder Diagnosen. Fehler und Supportexporte bereinigen. | Tests mit synthetischen Markersecrets prüfen Logs/Exporte/Artefakte; Zugriffsrechte und Backup-/Recoveryumfang des Secret-Vaults prüfen. Externe Werkzeuge auf Secretübergabe untersuchen. |
| SEC-009 | LUKS2 für Daten- und Dienstebereich, TLS für Transport und native Inhaltsverschlüsselung für restic/PBS sowie USB/S3. Keine unverschlüsselten Arbeitsdateien oder unverschlüsselter Swap im Produktpfad. | Ohne/falschen Schlüssel keine Klartextwiederherstellung; mit korrektem Schlüssel inhaltlicher Restore. Aktiven Verschlüsselungsstatus je Backend nachweisen. Keine Geheimhaltung gegenüber Appliance-Root behaupten. |
| SEC-010 | Separates geschütztes Recoverybundle mit tatsächlichen Repository-/PBS-Schlüsselkontexten, LUKS-Headern und nötigen Konfigurationen/Werkzeugversionen. Kein Schlüsselbootstrap ausschließlich aus der gesperrten Verwaltung. | Ersatzhost mit extern aufbewahrtem Recoveryzugang kann gesperrte Medien/Archive wiederherstellen. Schlüsselverlust, Rotation, Widerruf und Zugriff alter Backups testen; benötigte alte Schlüssel nicht voreilig vernichten. |

## Daten, Zustände und Wiederherstellung

| ID | Verbindliche Regel | Mindestnachweis |
| --- | --- | --- |
| SEC-011 | Agentenberichte, HTTP-/JSON-Eingaben, Dateinamen, Backupartefakte und Fremdtoolausgaben sind untrusted. Typ, Größe, Tiefe, Anzahl, Version und Pfad-/Objektgrenzen prüfen. Ressourcen begrenzen. | Doppelte/mehrdeutige kritische Felder, Traversal, Symlinkausbruch, Optionsinjektion, ungültige Version und übergroße Eingabe ohne Seiteneffekt ablehnen; Parsergrenzen und Fuzz-/Grenzfälle passend zum Parser testen. |
| SEC-012 | Erfolg erst nach dauerhaft bestätigtem nativem Backendabschluss und erfasstem Ergebnis. Jobidentitäten, Zustandsübergänge, Leases und benötigte Pins sind persistent. Unbekannter Ausgang wird abgeglichen. | Abbruch vor/nach Commit, doppelte Zustellung und Controller-/Agentneustart erzeugen keine falschen Erfolge, unkontrollierten Doppelaufträge oder verfrühten Freigaben. |
| SEC-013 | Retention berücksichtigt vollständige Abhängigkeitshüllen, Schutzfristen und ausstehende Kopien. Native Locks zusätzlich beachten; Lösch-/GC-Rechte getrennt. Veralteter Controllerzustand erteilt keine Löschfreigabe. | Basen/Logs/Inkremente bleiben bei benötigtem Kind erhalten; Zyklen/Lücken blockieren. Parallelität mit Restore/Kopie/Backup und Wiederanlauf aus alter SQLite-Kopie testen. Platzmangel hebt Schutzfristen nicht auf. |
| SEC-014 | Jeder Archivpfad benötigt eigene Zielidentität, Aufbewahrung und Integritäts-/Restoreprüfung. USB-Mount und S3-Zielzuordnung vor jedem Schreiben prüfen. | USB A/B und S3 jeweils ohne Primärrepository und ursprüngliche SQLite-Datenbank restaurieren. Falsches/fehlendes USB-Mount führt nie zu Schreiben ins Systemlaufwerk. |
| SEC-015 | Keine Objektalter-Lifecycle-Löschung im aktiven deduplizierten S3-Repository. Versionierung/Append-only nicht als allgemeine Unveränderbarkeit bezeichnen. Object Lock nur im separat qualifizierten Generationsmodus. | Lösch-/Rechteangriffe, alte referenzierte Chunks, Schutz von Indizes/Konfiguration, Delete Marker und Restore anhand fixierter Versionen testen; unvollständige Versiegelung bleibt unversiegelt. |
| SEC-016 | Restore standardmäßig in neue isolierte Ziele. Backups niemals als vertrauenswürdigen auszuführenden Code behandeln. Keine produktiven Netzwerkidentitäten, Hooks oder Autostarts im Testrestore. | Überschreiben erfordert eigene konkrete Vorschau und Berechtigung. Manipulierte Pfade/Symlinks/Konfigurationen verlassen die Zielgrenze nicht; Originalbackup und gesunde Zweitkopie bleiben erhalten. |
| SEC-017 | Freeze-/Konsistenzaktionen benötigen lokale Fristen und Watchdog, standardmäßig maximal 30 Sekunden Freeze. Konsistenzfehler/Loglücken bleiben sichtbar. | Verbindungs-/Controllerverlust löst lokale sichere Freigabe aus. Fehlende WAL-/Binlog-/Inkrementteile führen zu blockiertem Zielzeitpunkt oder neuer Basis, nicht zu erfundenem PITR-Erfolg. |

## Betrieb, Lieferkette und Nachweise

| ID | Verbindliche Regel | Mindestnachweis |
| --- | --- | --- |
| SEC-018 | Signierte Releases mit festgelegten Paket-/Imageversionen, Digests und API-/Schemaspannen; keine unkoordinierten Updater oder spontanen Containerupgrades. Abhängigkeiten und Lizenz-/Sicherheitsinformationen führen. | Manipuliertes Release ablehnen; Migrations-/Updateabbruch und kompatiblen Rückfall mit realem Restore testen. Schema-/Repositorymigration nie als harmlosen Binarytausch behandeln. |
| SEC-019 | Sicherheitsrelevante Aktionen protokollieren: Identität, Zeitpunkt, Objekt, Operation, Entscheidung und Ergebnis ohne Secrets. Auditdaten getrennt vor normalen Operator-/Clientänderungen schützen. | Verweigerte und erfolgreiche Registrierung, Rechte-/Policy-/Schlüsseländerung, Lösch-/Restore-/Updateoperation nachvollziehbar. Rotation/Export testen; lokale Logs nicht als gegen Root unveränderbar ausgeben. |
| SEC-020 | Fehler-, Last- und Ausfallpfade sind Teil der Freigabe: Quoten, Reserve, begrenzte Worker/Spools/Retryketten, Netzwerk-Rückfall, lesende Integritätsprüfungen. | Volles/langsames Ziel, USB-Abzug, S3-Störung, zwei Datenplattenausfälle, Strom-/Linkverlust und kaputte Artefakte in isolierter Umgebung passend zur Komponente testen. Keine physische Dauerhaftigkeit aus Unit-Tests ableiten. |
| SEC-021 | Entwicklungs- und Integrationstests erhalten isolierte synthetische Daten und explizite Testziele. Keine destruktiven Standardwerte oder produktiven Secrets. | Tests ohne Opt-in haben keinen schreibenden Zugriff auf Hostgeräte/Cloudziele. Bereinigung ist auf eindeutig vom Test angelegte Ressourcen begrenzt; Freigabeprotokoll benennt tatsächlich getestete Umgebung. |
| SEC-022 | Monitoring ist eine eigene read-only Vertrauensdomäne: mTLS, separate Scraperidentität, Managementbind/Firewall, minimale Collector-/Datenfreigabe, keine Secrets oder unbeschränkten Labels. Scrapes verändern keine Backupzustände und lösen keine externen Scans/Probes aus. | Fehlende/falsche Identität, Serien-/Abfragelast, veraltete/fehlende Werte und Zertifikatswechsel prüfen. Keine Backup-/Schlüssel-/Löschrechte aus Monitoringzugang; Node Exporter ohne Repository-/Vaultzugriff. Monitoringausfall lässt Backup/Restore weiterlaufen. |

## Freigaberegel

Eine betroffene Funktion wird bei offenem Risiko von Datenverlust, unberechtigtem Zugriff, Schlüsseloffenlegung oder unbelegter Wiederherstellbarkeit nicht als produktionsfähig freigegeben. Eine Architektur kann für eine isolierte Machbarkeitsprüfung vorläufig festgelegt werden; Grenzen und offene Nachweise stehen ausdrücklich dabei. Fehlende Umgebung bedeutet „nicht geprüft“, niemals „bestanden“.

Sicherheitsänderungen erhalten passende Negativ-/Angriffs- und Abbruchtests. Vor der ersten Produktfreigabe und nach wesentlichen Änderungen an Identität, Helper, Parsern, Schlüsseln, Löschung, Archiv- oder Updatepfaden ist eine unabhängige Sicherheitsprüfung erforderlich. Tatsächliche Schwachstellen werden belegt, Schutzmaßnahmen verifiziert und Restrisiken dokumentiert; ein allgemeines KI-Review oder eine pauschale Aussage „sicher“ genügt nicht.
