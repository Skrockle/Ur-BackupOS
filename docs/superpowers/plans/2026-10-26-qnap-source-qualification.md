# QNAP-Quellen: Entwicklungs- und Qualifikationsplan

Stand: 26. Oktober 2026. Status: geplant, keine Implementierungs-/NAS-Abnahme. Grundlage: [QNAP-Entscheidung](../../architecture/2026-10-26-qnap-sources.md), A19/T18, REQ-QNAP-001–003 und die dort zugeordneten SEC-Regeln.

## Ziel, Integration und Grenzen

Eine eigene QPKG-App integriert den gemeinsamen Go-Agenten mit nativem restic für QTS und QuTS hero. Gemeinsam genutzt werden Clientqualifikation, zukünftige persistente Jobsteuerung und UI, der Monitoringvertrag und native Repository-/Archivadapter. Heute vorhandene Modellpakete ersetzen die noch zu entwickelnden Agent-/Controllerdienste nicht. Kein separater NAS-Anwendungskern; zuerst Freigabedaten, weitere Recoveryprofile gesondert.

## Arbeitsschritte und Abnahme

- [ ] **M0-QNAP: Inventar und Machbarkeit.** Für ein ausdrücklich gewähltes Labor-NAS Modell, CPU, Firmware, Freigabetyp, Snapshotfähigkeit, ACL-Modell, verfügbare Rechte und Paketbedingungen aufnehmen. QTS/QuTS hero in getrennten Matrixzeilen führen. QDK-/API-Versionen anhand offizieller Quellen prüfen; keine erfundenen Snapshot-CLI-Befehle. Ergebnis in `docs/development/qnap-qualification.md`: konkrete Versionen, Minimalrechte, Paketvertrauensanker und offene Blocker. Keine Produktionsfreigabe aus Cross-Builds.
- [ ] **Gemeinsamer Quellvertrag.** Vor Codeänderungen konkrete Dateien/Schnittstellen im vorhandenen gemeinsamen Modul festlegen: Quellidentität, Freigabeauswahl, Snapshotidentität/Konsistenzzeit, Rechte-/Metadatenprofil und serverseitige Qualifikation. `internal/clients`, `internal/archives` und `internal/monitoring` wiederverwenden. Ungültige/unfreigegebene Quelle, fehlender Snapshot und Metadatenlücken zuerst durch negative Tests belegen; anschließend implementieren.
- [ ] **QPKG-Paketintegration.** Dünne Plattformdateien unter `deploy/qnap/` und Go-Plattformadapter ergänzen, wenn das Inventar die Schnittstellen belegt. Prüfen: gültiges/falsches Paket, falsche Architektur/Firmware, Start vor Volumeverfügbarkeit, minimales Dienstkonto, geschützte Secrets, Neustart, Updateabbruch und kompatibler Rückfall. Sicherheitsprüfungen bleiben aktiv. Deinstallation beendet eigene Dienste, entfernt keine Backuprepositories.
- [ ] **M1: vollständiger Dateipfad.** Agent liest synthetische Freigabedaten, restic reduziert und verschlüsselt lokal, Repository bestätigt Abschluss, gemeinsamer Controller persistiert Ergebnis. Erst-/Folgesicherung und Teiländerung messen: NAS-Lesebytes, Netzwerkbytes, zusätzliche Belegung und Ressourcen. Kein leerer/teilweise unlesbarer Ersatzpfad als Erfolg. Link-/NAS-/Workerverlust vor und nach Backendabschluss testen.
- [ ] **M2-QNAP: Snapshot und Metadaten.** Snapshotidentität für gesamten Job festhalten und gegen Verschwinden/Wechsel prüfen. Snapshotretention und Berechtigungen je Firmware nachweisen; ohne qualifizierten Snapshot nur explizites Liveprofil. ACLs/SIDs, Eigentümer, xattrs, Zeitstempel, Unicode/Großkleinschreibung, Links, große und viele kleine Dateien im Restore vergleichen. Fehlende erforderliche Metadaten sperren das Profil. App-/DB-Konsistenz separat testen.
- [ ] **M2-QNAP: unabhängiger Restore.** Neues isoliertes Ziel und qualifiziertes Ersatz-NAS mit dokumentierter Identitätszuordnung verwenden. Je USB-/S3-Ziel ohne ursprüngliches NAS, Primärrepository und ursprüngliche SQLite-Datenbank restaurieren. Falsche Schlüssel, volle Ziele und Abbruch müssen korrekt scheitern; gesunde Kopien erhalten. Erst danach Kombination als freigegeben ausweisen.

## Abbruch und Wiederanlauf

Bei fehlendem NAS/Volume/Snapshot oder unbekanntem Backendstatus blockiert der betroffene Auftrag und wird abgeglichen. Keine automatischen Änderungen an globaler NAS-Retention, kein Neuinitialisieren des Repositorys. Snapshotfreigabe nur für identifizierte eigene Objekte nach sicherem Jobende. Tests nutzen ausgewählte isolierte Ressourcen und synthetische Daten; ein tatsächliches NAS ist bisher nicht ausgewählt oder getestet.

## Nachweis dieser Änderung

Konzept, Anforderungen und Roadmap ergänzen den verbindlichen Quelltyp und die eigene App. Aktuell ausschließlich Dokumentprüfung; keine QNAP-Installation, Appsignatur-, Backup-, Metadaten- oder Restoreabnahme.
