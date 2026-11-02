# Dauerhafte Katalogabsichten und Schema 13

2. November 2026, #17/#14. Vorläufige Entwicklungsentscheidung. REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001/002; SEC-006/008/011/016/020/021. Konkretisiert den [Katalogplan](2026-11-02-native-catalog-browser.md).

## Entscheidung und Datenfluss

Eigenes internes Kind `catalog` mit dauerhafter `catalog_requests`-Absicht, statt einen Restore oder eine wartende allgemeine Secretlesebefugnis zu fingieren. Quelle/Repository/Policy und exakte Pointreferenz aus erfolgreichem Backupjob, opake Zielbindung aus demselben privaten Registryowner. CreateCatalogRequest prüft frischen RestoreNew-Scope, aktuellen Point/Root und Recovery im bestehenden transaktionalen Auditowner. Job/Intent/Audit atomar, identische ID-/Inhaltwiederholung idempotent. Keine Dateiauswahl oder große Katalogdaten in SQLite. Read erfordert erneut RestoreNew; öffentliche Antworten dürfen interne Digest-/Referenzfelder nicht übernehmen.

ClaimScope bekommt eigene exakte Catalogfähigkeiten (Policy/Ziel-ID/Digest), defensive Kopien und vollständige Policyabdeckung. Ohne explizite Fähigkeit kein eingeschränkter Catalogclaim; fehlende Catalogabsicht ist Korruption, kein erlaubter Legacyfall. Gemeinsame Quellen-/Repositorylocks, Admission/Leases/Resolve bleiben erhalten. Keine Restore-Destinationsschreibsperre, weil kein Ziel erzeugt wird. Agent-/Wireangebote werden nicht um Catalog erweitert. Bestehende native Adapter bleiben zunächst Backup/Restore und beanspruchen keine Catalogjobs.

## Migration und Schutzprüfung

Schema 13 erweitert die feste job_runs-Kindmenge und ergänzt Absicht/Auditaktion. Alle Tabellen-/Referenz-/Semantikprüfungen bleiben aktiv. Alte Schemas 1–12 nur mit explizitem Migrate und vorher verifizierter unabhängiger Kopie; Open migriert niemals. Historische Recoveryarchive bleiben isoliert/recovery_pending. Version-12-Definitionen separat erhalten, alte Leser verweigern 13.

Die feste Jobtabelle wird mit ihren fünf abhängigen Tabellen innerhalb derselben Transaktion kopiert und wiederhergestellt. Temporäre Snapshots ausschließlich in SQLite-Memorytempstore, mit begrenzter bestehender Datenbank; niemals in ungeschütztem System-TMP. Alle Fremdschlüssel bleiben eingeschaltet. Nach Snapshot der Kinder werden diese entfernt, der Jobparent neu erstellt und seine Zeilen kopiert; danach dieselben Kinddefinitionen/-zeilen und strenge vollständige Prüfung vor Commit. Kein writable_schema, kein Abschalten von FK oder TLS. Unbeabsichtigte Parent-Renames mit umgeschriebenen Referenzen werden vermieden; [SQLite-Schemaverhalten](https://www.sqlite.org/lang_altertable.html) anhand der Primärdokumentation geprüft. Prozessverlust vor Commit muss die Originaldatenbank unverändert lassen.

Schutzgüter sind Kopien, Absichten, Claims, Sperren, Audit, Identitäten und Vault. Untrusted sind IDs/Netzwerkwerte und beschädigte Zustände. Keine Root-/Secret-/Snapshotautorität aus Requests, keine Secretausgabe oder native Prozesse in diesem Teil. Kein Löschen/Nachtragen historischer Absichten. Auditquota oder veränderte Rechte rollen Job/Intent zurück; widersprüchliche Punkte/Kind/Referenzen sperren Wiederöffnung. Catalog-Erfolg benötigt später eigenen dauerhaften nativen Ergebnisbeleg und ausschließlich aktuellen Store.Resolve; Status allein ist kein Inhalts-/Restorebeleg.

## Nachweise und Grenzen

Positiv-/Rechte-/Revocation-/Recovery-/Replay-/Quotatests, exakte Catalogclaims und Lockkonflikt zu Backup/Restore, erneuerter Claim/Wiederanlauf, Schemakorruption. Native SQLite-Migration 12→13 mit tatsächlichen Restore-/Ledger-/Admissiondaten, externer Vorherkopie, alter Leser und Prozessverlust vor Commit. Historische Recovery-/Migrationsmatrix erhalten. Go/Vet/Race und CI; nur synthetische private Ressourcen. Native Execute-/Inspect-/Ergebnis-/Recovery-/Dateibaum-UIintegration bleibt Folgeschritt; keine öffentliche/native Aktivierung, keine v1-/Plattform-/Labor-VM-Abnahme und keine Host-/Cloud-/Poweraktion.
