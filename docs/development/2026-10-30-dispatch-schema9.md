# Schema 9: persistente Agentenbindung und Beobachtungssequenz

AP05/#15 mit AP03/#13, 30. Oktober 2026. Entwicklungsstand; noch keine öffentliche Dispatch-/Secret-/Jobabschlussroute.

Die gemeinsame SQLite-Datenbank enthält jetzt `agent_dispatches`: Execution-ID, Job, Policy, Agentidentität, Controllerepoche und letzte kanonische begrenzte Beobachtung samt Sequenz und SHA256-Digest. Maximal 4096 Dispatches, kein automatisches Löschen. Keine Secrets oder Claimtoken in diesem Datensatz. Alte Schemata 1–8 benötigen ausdrückliche Migration mit geprüfter unabhängiger Vorherkopie. Vault-Recoveryarchive der Versionen 4–8 werden ausschließlich im neuen isolierten Ziel auf Schema 9 gehoben und bleiben Recovery-gesperrt.

Getestet: Open verweigert Schema 8, Migrate erhält Jobmetadaten und erzeugt keine erfundenen Dispatches; Vorherkopie bleibt als Schema 8 lesbar. Prozessabbruch nach DDL vor Commit lässt die neue Tabelle nicht bestehen und erhält den alten Zustand; Migration anschließend fortsetzbar. Bestehende historische Migrations-/Recoverytests berücksichtigen die neue Tabelle explizit.

Der interne `BindAgentDispatch` bindet ausschließlich aktuelle laufende geschützte Backupclaims an eine aktive eingeschriebene passende Agentenidentität. Wiederholung derselben Bindung ist idempotent, andere Bindung scheitert. Pending/revoked, falsche Policy, abgelaufene Claims und fehlende Rechte werden nicht zu Ausführungsfreigaben.

`RecordAgentStatus` prüft Identität/Scope/Claim und Dispatch in derselben Transaktion. Identische Sequenz mit identischem kanonischem Inhalt ist folgenlos; alte/widersprüchliche Sequenzen, sinkende Zähler und Rückkehr aus terminaler Beobachtung werden verworfen. Neue Sequenzen dürfen vorhandene beschädigte Belege nicht still überschreiben: bisheriger Digest, kanonischer Inhalt, Job-/Executionbindung und Sequenz werden erneut geprüft. Dieser Fall wurde zuerst durch einen fehlschlagenden Regressionstest reproduziert.

Die Beobachtung bleibt untrusted. Keine Änderung von Lease, Locks, Jobstatus oder Backendreferenz. Sequenzüberleben bei Neustart, alte Epochen, parallele identische Wiederholungen und beschädigte persistierte Digests sind geprüft. Neue Secretfreigabe und nativer Abschluss benötigen weiterhin eigene unabhängige Belege.

Allgemeine Race-Gesamtprüfung und Vet bestanden; nach zusätzlicher Integritätskorrektur betroffene Race-Regressionen erneut geprüft. Die echte native Schema-9-Backup-/Restorematrix mit beiden gepinnten Engines hat unter Race bestanden (125,082 Sekunden). [Prüfresultate](evidence/2026-10-30-dispatch9-checks.txt). Vet, Format und Cross-Builds Windows/amd64 sowie macOS/arm64 bestanden; diese Builds ersetzen keine native Plattformabnahme. CI-/Commitstand wird im Arbeitspaket ergänzt. Keine Produkt-/VM-/Plattformfreigabe daraus.

## Nachfolgender Stand: dauerhafte Admission

[Schema 10 und Angebotsformat 2](2026-10-30-durable-start-window.md) ergänzen die dauerhafte konkrete Startfrist, explizite Migration aus 1–9 und isolierte alte Recoveryarchive. Angebote, Watchdog, verschlüsselter Secretpayload und privater Launcherplan binden denselben Wert. Format-1-Statusbeobachtungen bleiben erhalten. Die zuvor beschriebene flüchtige Claimfrist ist damit im gemeinsamen Store behoben; konkrete Remoteausführung und Betriebsfreigabe bleiben offen. Die oben genannten Commit-/Teststände bleiben historische Nachweise.
